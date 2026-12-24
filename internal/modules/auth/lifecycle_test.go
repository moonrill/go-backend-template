package auth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/auth"
	"github.com/moonrill/go-backend-template/internal/platform/redis"
	"github.com/moonrill/go-backend-template/internal/server"
	"github.com/moonrill/go-backend-template/tests/fixtures"
	"github.com/pquerna/otp/totp"
	"golang.org/x/oauth2"
)

type fakeProvider struct{ other bool }

func (f fakeProvider) RoundTrip(r *http.Request) (*http.Response, error) {
	var data string
	switch r.URL.Path {
	case "/token", "/login/oauth/access_token":
		if r.FormValue("code_verifier") == "" {
			return nil, fmt.Errorf("missing verifier")
		}
		data = `{"access_token":"fixture","token_type":"Bearer","expires_in":300}`
	case "/v1/userinfo":
		data = `{"sub":"123","email":"a@example.test","email_verified":true,"name":"Example A"}`
		if f.other {
			data = `{"sub":"789","email":"other@example.test","email_verified":true,"name":"Other User"}`
		}
	case "/user":
		data = `{"id":456,"login":"demo"}`
	case "/user/emails":
		data = `[{"email":"a@example.test","primary":true,"verified":true}]`
	default:
		return nil, fmt.Errorf("unexpected endpoint")
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
}
func TestSessionOptions(t *testing.T) {
	for _, store := range []string{"postgres", "redis"} {
		t.Run(store, func(t *testing.T) {
			db := fixtures.Database(t)
			cfg := config.Config{Environment: "test", Database: config.DatabaseConfig{Enabled: true}, Security: config.SecurityConfig{Enabled: true, Key: strings.Repeat("a", 40), LoginLimit: 100}}
			opt := config.AuthOptions{Store: store, Access: time.Minute, Refresh: time.Hour, Max: 2, Sliding: true, TOTP: true, FactorKey: []byte(strings.Repeat("b", 32))}
			opt.Google = config.Provider{ID: "google", Secret: "secret", Redirect: "https://client.example/callback"}
			opt.GitHub = opt.Google
			cfg.Security.Auth = opt
			dep := server.Dependencies{DB: db}
			if store == "redis" {
				mr := miniredis.RunT(t)
				cfg.Redis = config.RedisConfig{Enabled: true, URL: "redis://" + mr.Addr(), DialTimeout: time.Second}
				client, e := redis.New(t.Context(), cfg.Redis)
				if e != nil {
					t.Fatal(e)
				}
				defer client.Close()
				dep.Redis = client
			}
			srv, e := server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), dep)
			if e != nil {
				t.Fatal(e)
			}
			providerStub := fakeProvider{}
			call := func(m, path, token string, body any, status int, out any) {
				t.Helper()
				var b []byte
				if body != nil {
					b, _ = json.Marshal(body)
				}
				req := httptest.NewRequest(m, "/api/auth/"+path, strings.NewReader(string(b)))
				req = req.WithContext(context.WithValue(req.Context(), oauth2.HTTPClient, &http.Client{Transport: providerStub}))
				req.Header.Set("User-Agent", "test-device")
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				w := httptest.NewRecorder()
				srv.Handler.ServeHTTP(w, req)
				if w.Code != status {
					t.Fatalf("%s got %d want %d", path, w.Code, status)
				}
				var env struct{ Data json.RawMessage }
				if json.Unmarshal(w.Body.Bytes(), &env) != nil || (out != nil && json.Unmarshal(env.Data, out) != nil) {
					t.Fatalf("bad response %s", path)
				}
			}
			const email = "a@example.test"
			const password = "long-password-123"
			call("POST", "register", "", auth.RegisterRequest{Email: email, Password: password, FullName: "Test Name"}, 201, nil)
			login := func(code string, status int) auth.Tokens {
				t.Helper()
				var pair auth.Tokens
				var out any
				if status == 200 {
					out = &pair
				}
				call("POST", "login", "", auth.LoginRequest{Email: email, Password: password, Code: code}, status, out)
				return pair
			}
			a, b, c := login("", 200), login("", 200), login("", 200)
			if c.ExpiresIn != 60 {
				t.Fatal("access ttl")
			}
			call("GET", "me", a.Access, nil, 401, nil)
			list := func() []auth.Session {
				var rows []auth.Session
				call("GET", "sessions", c.Access, nil, 200, &rows)
				return rows
			}
			rows := list()
			if len(rows) != 2 || !rows[1].Current || rows[1].Agent != "test-device" {
				t.Fatal("sessions")
			}
			var flow auth.Authorization
			call("POST", "oauth/google/start", "", nil, 200, &flow)
			call("POST", "oauth/google/finish", "", auth.OAuthRequest{State: flow.State, Verifier: flow.Verifier, Code: "fixture"}, 409, nil)
			providerStub.other = true
			call("POST", "oauth/google/start", "", nil, 200, &flow)
			var stranger auth.Tokens
			call("POST", "oauth/google/finish", "", auth.OAuthRequest{State: flow.State, Verifier: flow.Verifier, Code: "fixture"}, 200, &stranger)
			providerStub.other = false
			call("DELETE", "sessions/"+rows[0].ID, stranger.Access, nil, 404, nil)
			call("GET", "me", b.Access, nil, 200, nil)
			call("POST", "logout", stranger.Access, nil, 200, nil)
			call("DELETE", "sessions/"+rows[0].ID, c.Access, nil, 200, nil)
			call("GET", "me", b.Access, nil, 401, nil)
			call("POST", "refresh", "", auth.RefreshRequest{Refresh: c.Refresh}, 200, &c)
			if !list()[0].Expires.After(rows[1].Expires) {
				t.Fatal("sliding expiration")
			}
			other := login("", 200)
			call("POST", "logout-others", c.Access, nil, 200, nil)
			call("GET", "me", other.Access, nil, 401, nil)
			for _, provider := range []string{"google", "github"} {
				for _, link := range []bool{true, false} {
					path := "oauth/" + provider + "/"
					tok := ""
					if link {
						path += "link/"
						tok = c.Access
					}
					var flow auth.Authorization
					call("POST", path+"start", tok, nil, 200, &flow)
					if !strings.Contains(flow.URL, "code_challenge=") {
						t.Fatal("missing PKCE")
					}
					r := auth.OAuthRequest{State: flow.State, Code: "fixture", Verifier: flow.Verifier}
					bad := r
					bad.State = strings.Repeat("z", 43)
					call("POST", path+"finish", tok, bad, 401, nil)
					call("POST", path+"finish", tok, r, 200, nil)
					call("POST", path+"finish", tok, r, 401, nil)
					if link {
						continue
					}
					c = login("", 200)
				}
			}
			var setup auth.Enrollment
			call("POST", "2fa/setup", c.Access, auth.SetupRequest{Password: password}, 200, &setup)
			u, e := url.Parse(setup.URI)
			if e != nil {
				t.Fatal(e)
			}
			now := time.Now()
			// Leave room for the previous-step assertion on slower CI hosts.
			if now.Unix()%30 >= 28 {
				time.Sleep(time.Until(now.Truncate(30 * time.Second).Add(30 * time.Second)))
				now = time.Now()
			}
			code := func(offset int) string {
				v, e := totp.GenerateCode(u.Query().Get("secret"), now.Add(time.Duration(offset)*30*time.Second))
				if e != nil {
					t.Fatal(e)
				}
				return v
			}
			call("POST", "2fa/enable", c.Access, auth.CodeRequest{Code: code(-1)}, 200, nil)
			call("GET", "me", c.Access, nil, 401, nil)
			login("", 401)
			c = login(code(0), 200)
			login(code(0), 401)
			call("POST", "2fa/disable", c.Access, auth.CodeRequest{Code: code(1)}, 200, nil)
			current := login("", 200)
			cfg.Security.Auth.Mode = "hybrid"
			srv, e = server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), dep)
			if e != nil {
				t.Fatal(e)
			}
			call("POST", "logout", current.Access, nil, 200, nil)
			call("GET", "me", current.Access, nil, 200, nil)
			call("GET", "sessions", current.Access, nil, 401, nil)
			call("POST", "refresh", "", auth.RefreshRequest{Refresh: current.Refresh}, 401, nil)
			login("", 200)
			if store == "postgres" {
				if _, e = db.Exec(t.Context(), `UPDATE auth_sessions SET expires_at=now()-interval '1 hour' WHERE revoked_at IS NULL;
 INSERT INTO auth_actions SELECT id,'verify','hash',now()-interval '1 hour',now() FROM users WHERE email='a@example.test'`); e != nil {
					t.Fatal(e)
				}
				n, e := auth.Cleanup(t.Context(), db, config.AuthOptions{Batch: 1, Retention: time.Hour})
				if e != nil || n != 2 {
					t.Fatalf("cleanup %d %v", n, e)
				}
				n, e = auth.Cleanup(t.Context(), db, config.AuthOptions{Batch: 1})
				if e != nil || n < 1 {
					t.Fatal("revoked retention", n, e)
				}
			}
		})
	}
}
