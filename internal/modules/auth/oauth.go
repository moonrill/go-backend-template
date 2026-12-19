package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"golang.org/x/oauth2"
)

type ExternalUser struct{ Provider, Subject, Email, Name string }

func (s *Service) provider(name string) (oauth2.Config, error) {
	p := s.opt.Google
	endpoint := oauth2.Endpoint{AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token", AuthStyle: oauth2.AuthStyleInParams}
	scopes := []string{"openid", "email", "profile"}
	switch name {
	case "github":
		p = s.opt.GitHub
		endpoint.AuthURL = "https://github.com/login/oauth/authorize"
		endpoint.TokenURL = "https://github.com/login/oauth/access_token"
		scopes = []string{"read:user", "user:email"}
	case "google":
	default:
		return oauth2.Config{}, ErrInvalid
	}
	if p.ID == "" {
		return oauth2.Config{}, ErrForbidden
	}
	return oauth2.Config{ClientID: p.ID, ClientSecret: p.Secret, RedirectURL: p.Redirect, Endpoint: endpoint, Scopes: scopes}, nil
}

func profileJSON(ctx context.Context, client *http.Client, url string, dst any) error {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if e != nil {
		return e
	}
	res, e := client.Do(req)
	if e != nil {
		return ErrUnauthorized
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(dst) != nil {
		return ErrUnauthorized
	}
	return nil
}

func fetchProfile(ctx context.Context, provider string, client *http.Client) (ExternalUser, error) {
	u := ExternalUser{Provider: provider}
	if provider == "google" {
		var g struct {
			Sub, Name, Email string
			Verified         bool `json:"email_verified"`
		}
		if e := profileJSON(ctx, client, "https://openidconnect.googleapis.com/v1/userinfo", &g); e != nil || !g.Verified || g.Sub == "" {
			return u, ErrUnauthorized
		}
		u.Email = g.Email
		u.Name = g.Name
		u.Subject = g.Sub
	} else {
		var g struct {
			ID          int64
			Name, Login string
		}
		if e := profileJSON(ctx, client, "https://api.github.com/user", &g); e != nil || g.ID <= 0 {
			return u, ErrUnauthorized
		}
		u.Subject = strconv.FormatInt(g.ID, 10)
		u.Name = g.Name
		if u.Name == "" {
			u.Name = g.Login
		}
		var emails []struct {
			Email             string
			Verified, Primary bool
		}
		if e := profileJSON(ctx, client, "https://api.github.com/user/emails", &emails); e != nil {
			return u, e
		}
		for _, email := range emails {
			if email.Primary && email.Verified {
				u.Email = email.Email
				break
			}
		}
	}
	if len([]rune(strings.TrimSpace(u.Name))) < 2 {
		u.Name = "New user"
	}
	input := users.CreateInput{Email: u.Email, FullName: u.Name}
	if input.NormalizeAndValidate() != nil {
		return u, ErrUnauthorized
	}
	u.Email = input.Email
	u.Name = input.FullName
	return u, nil
}

// The front end keeps the verifier out of the redirect URL. Bind the flow
// to its provider, operation and initiating session before exchanging a code.
func flowKey(provider string, id Identity, state, verifier string) []byte {
	return digest(strings.Join([]string{provider, id.ID, id.Session, state, verifier}, "|"))
}
func (p *Postgres) Flow(ctx context.Context, key []byte, consume bool) error {
	if consume {
		tag, e := p.pool.Exec(ctx, "DELETE FROM auth_flows WHERE state_hash=$1 AND expires_at>now()", key)
		return requireOne(tag.RowsAffected(), e)
	}
	_, e := p.pool.Exec(ctx, "INSERT INTO auth_flows VALUES($1,now()+interval '10 minutes')", key)
	return e
}
func (s *Service) beginOAuth(ctx context.Context, name string, id Identity) (Authorization, error) {
	cfg, e := s.provider(name)
	if e != nil {
		return Authorization{}, e
	}
	state, proof := randomToken(), oauth2.GenerateVerifier()
	e = s.repo.Flow(ctx, flowKey(name, id, state, proof), false)
	return Authorization{URL: cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(proof)), State: state, Verifier: proof}, e
}
func (s *Service) finishOAuth(ctx context.Context, name string, id Identity, r OAuthRequest, d Device) (Tokens, error) {
	cfg, e := s.provider(name)
	if e != nil {
		return Tokens{}, e
	}
	if len(r.State) != 43 || len(r.Verifier) != 43 || r.Code == "" {
		return Tokens{}, ErrInvalid
	}
	if e = s.repo.Flow(ctx, flowKey(name, id, r.State, r.Verifier), true); e != nil {
		return Tokens{}, e
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	token, e := cfg.Exchange(ctx, r.Code, oauth2.VerifierOption(r.Verifier))
	if e != nil {
		return Tokens{}, ErrUnauthorized
	}
	client := cfg.Client(ctx, token)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	user, e := fetchProfile(ctx, name, client)
	if e != nil {
		return Tokens{}, e
	}
	a, e := s.repo.External(ctx, user, id)
	if e != nil || id.ID != "" {
		return Tokens{}, e
	}
	return s.start(ctx, a, r.TOTP, d)
}

// Never merge accounts by email. Linking requires a protected flow and a
// matching verified email. A returning identity is resolved by subject only.
func (p *Postgres) External(ctx context.Context, u ExternalUser, link Identity) (Account, error) {
	a := Account{Provider: u.Provider, Subject: u.Subject}
	e := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if link.ID != "" {
			if err := p.checkLinkSession(ctx, tx, link, u.Email); err != nil {
				return err
			}
			a.ID = link.ID
		} else {
			err := tx.QueryRow(ctx, "SELECT user_id FROM auth_accounts WHERE provider=$1 AND subject=$2", u.Provider, u.Subject).Scan(&a.ID)
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			err = tx.QueryRow(ctx, `INSERT INTO users(email,full_name,role,is_active,email_verified_at) VALUES($1,$2,'user',true,now()) RETURNING id`, u.Email, u.Name).Scan(&a.ID)
			if err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "INSERT INTO auth_accounts(user_id,provider,subject) VALUES($1,$2,$3)", a.ID, u.Provider, u.Subject)
		return err
	})
	if postgres.IsUniqueViolation(e) {
		return Account{}, ErrProviderConflict
	}
	return a, e
}

var ErrProviderConflict = errors.New("account already exists")

func (p *Postgres) checkLinkSession(ctx context.Context, tx pgx.Tx, id Identity, email string) error {
	var version int64
	e := tx.QueryRow(ctx, "SELECT auth_version FROM users WHERE id=$1 AND email=$2 AND is_active AND deleted_at IS NULL FOR UPDATE", id.ID, email).Scan(&version)
	if e != nil {
		return missing(e)
	}
	rows, e := p.load(ctx, tx, id.ID, sessionKey(id.ID, version))
	if e != nil {
		return e
	}
	for _, r := range rows {
		if r.ID == id.Session {
			return nil
		}
	}
	return ErrUnauthorized
}
