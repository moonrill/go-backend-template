package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/crypto/bcrypt"
)

const passwordCost = 11
const issuer = "go-backend-template"

type Service struct {
	opt   config.AuthOptions
	repo  Repository
	users *users.Service
	key   []byte
	mail  Mailer
}

func NewService(r Repository, u *users.Service, key string, m Mailer) *Service {
	return &Service{opt: config.AuthOptions{}.Defaults(), repo: r, users: u, key: []byte(key), mail: m}
}

func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func digest(raw string) []byte { sum := sha256.Sum256([]byte(raw)); return sum[:] }
func passwordHash(password string) (string, error) {
	if len(password) < 12 || len(password) > 72 || strings.TrimSpace(password) == "" {
		return "", ErrInvalid
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), passwordCost)
	return string(hash), err
}

// HashInitialPassword applies the same password policy as public registration.
func HashInitialPassword(raw string) (string, error) {
	hash, err := passwordHash(raw)
	if errors.Is(err, ErrInvalid) {
		return "", &users.ValidationError{Fields: []users.FieldError{{Field: "password", Message: "must be 12 to 72 bytes and not blank"}}}
	}
	return hash, err
}

func (s *Service) Register(ctx context.Context, email, name, password string) (users.User, error) {
	// Public registration always requires a password and defaults to the user role.
	return s.users.Create(ctx, users.CreateInput{Email: email, FullName: name, Password: &password})
}

// Use only the request provider so tracing stays optional. Never attach credentials.
func authSpan(ctx context.Context, name string) (context.Context, trace.Span) {
	return trace.SpanFromContext(ctx).TracerProvider().Tracer("auth").Start(ctx, name)
}

func (s *Service) Login(ctx context.Context, email, password, code string, device Device) (Tokens, error) {
	if password == "" || len(password) > 72 {
		return Tokens{}, ErrUnauthorized
	}
	lookup, span := authSpan(ctx, "auth.lookup_account")
	a, err := s.repo.Account(lookup, strings.ToLower(strings.TrimSpace(email)))
	span.End()
	if err != nil && !errors.Is(err, ErrUnauthorized) {
		return Tokens{}, err
	}
	_, span = authSpan(ctx, "auth.verify_password")
	if err != nil {
		// Keep missing-account attempts comparable to incorrect passwords.
		_, _ = bcrypt.GenerateFromPassword([]byte(password), passwordCost)
	} else {
		err = bcrypt.CompareHashAndPassword([]byte(a.Hash), []byte(password))
	}
	span.End()
	if err != nil {
		return Tokens{}, ErrUnauthorized
	}
	return s.start(ctx, a, code, device)
}

func (s *Service) start(ctx context.Context, a Account, code string, device Device) (Tokens, error) {
	session, span := authSpan(ctx, "auth.create_session")
	raw := randomToken()
	id, err := s.repo.Start(session, a, digest(raw), device, code)
	span.End()
	if err != nil {
		return Tokens{}, err
	}
	_, span = authSpan(ctx, "auth.generate_tokens")
	defer span.End()
	return s.tokens(id, raw)
}

func (s *Service) tokens(id Identity, raw string) (Tokens, error) {
	now := time.Now()
	ttl := min(s.opt.Access, id.Expires.Sub(now))
	if ttl < time.Second {
		return Tokens{}, ErrUnauthorized
	}
	claims := jwt.RegisteredClaims{
		Subject: id.ID, ID: id.Session,
		Issuer: issuer, Audience: jwt.ClaimStrings{"api"},
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
	}
	access, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.key)
	return Tokens{Access: access, Refresh: raw, ExpiresIn: int(ttl.Seconds()), RefreshSeconds: int(id.Expires.Sub(now).Seconds())}, err
}

func (s *Service) Authenticate(ctx context.Context, raw string) (Identity, error) {
	return s.authenticate(ctx, raw, false)
}
func (s *Service) authenticate(ctx context.Context, raw string, allowHybrid bool) (Identity, error) {
	var claims jwt.RegisteredClaims
	token, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return s.key, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(issuer),
		jwt.WithAudience("api"), jwt.WithExpirationRequired(),
	)
	if err != nil || !token.Valid || !users.IsValidUUID(claims.Subject) || !users.IsValidUUID(claims.ID) {
		return Identity{}, ErrUnauthorized
	}
	if allowHybrid && s.opt.Mode == "hybrid" {
		return Identity{ID: claims.Subject, Session: claims.ID}, nil
	}
	return s.repo.Resolve(ctx, claims.Subject, claims.ID)
}

func (s *Service) Refresh(ctx context.Context, raw string) (Tokens, error) {
	if len(raw) != 43 {
		return Tokens{}, ErrUnauthorized
	}
	next := randomToken()
	id, err := s.repo.Rotate(ctx, digest(raw), digest(next))
	if err != nil {
		return Tokens{}, err
	}
	return s.tokens(id, next)
}

func (s *Service) Profile(ctx context.Context, id Identity) (users.User, error) {
	user, err := s.users.GetByID(ctx, id.ID)
	if errors.Is(err, users.ErrUserNotFound) || err == nil && !user.IsActive {
		return users.User{}, ErrUnauthorized
	}
	return user, err
}

func (s *Service) UpdateProfile(ctx context.Context, id Identity, name string) (users.User, error) {
	if id.Role != "admin" && id.Role != "user" {
		return users.User{}, ErrForbidden
	}
	return s.users.Update(ctx, id.ID, users.UpdateInput{FullName: &name})
}

func (s *Service) ChangePassword(ctx context.Context, id Identity, current, next string) error {
	old, err := s.repo.CurrentHash(ctx, id.ID)
	if err != nil {
		return err
	}
	if len(current) > 72 || bcrypt.CompareHashAndPassword([]byte(old), []byte(current)) != nil {
		return ErrUnauthorized
	}
	hash, err := passwordHash(next)
	if err != nil {
		return err
	}
	return s.repo.Change(ctx, Account{ID: id.ID, Hash: old}, hash)
}

func (s *Service) RequestAction(ctx context.Context, email, purpose string) error {
	if purpose != "reset" && purpose != "verify" || strings.TrimSpace(email) == "" {
		return ErrInvalid
	}
	if s.mail == nil {
		return ErrUnavailable
	}
	email = strings.ToLower(strings.TrimSpace(email))
	raw := randomToken()
	var job []byte
	if queue, ok := s.mail.(interface{ Seal(string) []byte }); ok {
		job = queue.Seal(raw)
	}
	ok, err := s.repo.Issue(ctx, email, purpose, digest(raw), job)
	if err != nil {
		return err
	}
	if ok && job == nil {
		// Delivery errors must not reveal whether the recipient exists.
		_ = s.mail.Send(ctx, email, purpose, raw)
	}
	return nil
}

func (s *Service) Confirm(ctx context.Context, purpose, raw, password string) error {
	if len(raw) != 43 {
		return ErrUnauthorized
	}
	var hash string
	if purpose == "reset" {
		var err error
		hash, err = passwordHash(password)
		if err != nil {
			return err
		}
	} else if purpose != "verify" {
		return ErrInvalid
	}
	return s.repo.Consume(ctx, purpose, digest(raw), hash)
}

func (s *Service) Logout(ctx context.Context, id Identity, all bool) error {
	return s.repo.Revoke(ctx, id, all)
}
