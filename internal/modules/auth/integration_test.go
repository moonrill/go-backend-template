package auth_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/auth"
	"github.com/moonrill/go-backend-template/internal/server"
	"github.com/moonrill/go-backend-template/tests/fixtures"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"golang.org/x/crypto/bcrypt"
)

type inbox map[string]string

func (m inbox) Send(_ context.Context, email, purpose, raw string) error {
	m[email+purpose] = raw
	return nil
}

func TestAuthLifecycle(t *testing.T) {
	db := fixtures.Database(t)
	mail := inbox{}
	cfg := config.Config{Environment: "production", Database: config.DatabaseConfig{Enabled: true}, Security: config.SecurityConfig{Enabled: true, Key: strings.Repeat("test", 12), LoginLimit: 100}}
	newAPI := func() http.Handler {
		srv, err := server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), server.Dependencies{DB: db, Mailer: mail})
		if err != nil {
			t.Fatal(err)
		}
		return srv.Handler
	}
	h := newAPI()
	do := func(method, path, body, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/"+path, strings.NewReader(body))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	call := func(method, path, body, bearer string, status int) string {
		t.Helper()
		w := do(method, path, body, bearer)
		if w.Code != status {
			t.Fatalf("%s %s: got %d want %d", method, path, w.Code, status)
		}
		var envelope struct {
			Success *bool
			Data    json.RawMessage
			Error   *struct {
				Code, Message string
				ID            string `json:"request_id"`
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || envelope.Success == nil || *envelope.Success != (status < 400) {
			t.Fatalf("%s %s: invalid response envelope", method, path)
		}
		if status < 400 {
			if len(envelope.Data) == 0 || string(envelope.Data) == "null" || envelope.Error != nil {
				t.Fatalf("%s: expected data only", path)
			}
		} else if e := envelope.Error; e == nil || e.Code == "" || e.Message == "" || e.ID == "" || e.ID != w.Header().Get("X-Request-ID") || envelope.Data != nil {
			t.Fatalf("%s: invalid error", path)
		}
		return w.Body.String()
	}
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	const credentials = `{"email":"a@example.test","password":"demo-password-1"}`
	const account = `{"email":"a@example.test","password":"demo-password-1","full_name":"Test A"}`
	const email = `{"email":"a@example.test"}`
	for _, field := range []string{`"role":"admin"`, `"is_active":true`} {
		call("POST", "auth/register", strings.TrimSuffix(account, "}")+","+field+"}", "", 400)
	}
	registered := call("POST", "auth/register", account, "", 201)
	var created struct {
		Data struct{ ID, Role, Email string }
	}
	if json.Unmarshal([]byte(registered), &created) != nil || created.Data.ID == "" || created.Data.Role != "user" || created.Data.Email != "a@example.test" || strings.Contains(registered, "password") {
		t.Fatal("incorrect registration response")
	}
	call("POST", "auth/register", account, "", 409)
	call("POST", "auth/register", strings.Replace(account, "a@", "b@", 1), "", 201)
	var other string
	if err := db.QueryRow(t.Context(), "SELECT id FROM users WHERE email='b@example.test'").Scan(&other); err != nil {
		t.Fatal(err)
	}
	tokens := func(body string) auth.Tokens {
		var v struct{ Data auth.Tokens }
		if json.Unmarshal([]byte(body), &v) != nil || v.Data.Access == "" || len(v.Data.Refresh) != 43 {
			t.Fatal("invalid tokens")
		}
		return v.Data
	}
	login := func() auth.Tokens { return tokens(call("POST", "auth/login", credentials, "", 200)) }
	a := login()
	const profile = `{"full_name":"Updated"}`
	call("GET", "auth/me", "", "", 401)
	call("GET", "auth/me", "", a.Access+"X", 401)
	call("PATCH", "auth/me", profile, a.Access, 200)
	call("PATCH", "auth/me", `{"role":"admin"}`, a.Access, 400)
	call("PATCH", "auth/me", `{"is_active":false}`, a.Access, 400)
	for _, role := range []string{"", "user", "admin"} {
		access, status := a.Access, 403
		if role == "" {
			access = ""
			status = 401
		} else {
			exec("UPDATE users SET role='" + role + "' WHERE email='a@example.test'")
			call("GET", "auth/me", "", access, 200)
		}
		for _, op := range []struct {
			method, path, body string
			want               int
		}{
			{"GET", "users", "", 200}, {"POST", "users", `{"email":"c@example.test","full_name":"Example"}`, 201},
			{"GET", "users/" + other, "", 200}, {"PATCH", "users/" + other, `{"role":"admin"}`, 200}, {"DELETE", "users/" + other, "", 200},
		} {
			if role == "admin" {
				status = op.want
			}
			call(op.method, op.path, op.body, access, status)
		}
		if role != "" {
			call("PATCH", "auth/me", profile, access, 200)
		}
	}

	// Admin can provision a password atomically.
	{
		const loginBody = `{"email":"d@example.test","password":"demo-password-1"}`
		const payload = `{"email":"d@example.test","full_name":"User D","role":"user","password":"demo-password-1"}`
		call("POST", "users", strings.Replace(payload, "demo-password-1", "short", 1), a.Access, 400)
		// Reject the second insert only. The user must not survive the failed transaction.
		exec("ALTER TABLE auth_credentials ADD CONSTRAINT fail_insert CHECK (false) NOT VALID")
		call("POST", "users", payload, a.Access, 500)
		exec("ALTER TABLE auth_credentials DROP CONSTRAINT fail_insert")
		var count int
		if err := db.QueryRow(t.Context(), "SELECT count(*) FROM users WHERE email='d@example.test'").Scan(&count); err != nil || count != 0 {
			t.Fatalf("partial insert: %d %v", count, err)
		}
		check := func(body string, verified bool) string {
			t.Helper()
			if strings.Contains(body, "password") || strings.Contains(body, "$2a$") {
				t.Fatal("exposed credentials")
			}
			var obj struct{ Data map[string]any }
			if err := json.Unmarshal([]byte(body), &obj); err != nil {
				t.Fatal(err)
			}
			at, ok := obj.Data["email_verified_at"]
			if !ok || obj.Data["email_verified"] != verified || (at != nil) != verified {
				t.Fatal("unexpected verification fields")
			}
			return obj.Data["id"].(string)
		}
		id := check(call("POST", "users", payload, a.Access, 201), false)
		call("POST", "users", payload, a.Access, 409)
		user := tokens(call("POST", "auth/login", loginBody, "", 200))
		check(call("GET", "auth/me", "", user.Access, 200), false)
		call("POST", "users", payload, user.Access, 403)
		call("POST", "auth/request-verification", `{"email":"d@example.test"}`, "", 202)
		verify, _ := json.Marshal(auth.VerifyRequest{Token: mail["d@example.testverify"]})
		call("POST", "auth/verify-email", string(verify), "", 200)
		check(call("GET", "auth/me", "", user.Access, 200), true)
		check(call("GET", "users/"+id, "", a.Access, 200), true)
		list := call("GET", "users?search=d%40example.test", "", a.Access, 200)
		if !strings.Contains(list, `"email_verified":true`) || strings.Contains(list, "password") {
			t.Fatal("unexpected list")
		}
		check(call("PATCH", "users/"+id, `{"full_name":"Changed"}`, a.Access, 200), true)
		check(call("PATCH", "users/"+id, `{"email":"renamed@example.test"}`, a.Access, 200), false)
		call("GET", "auth/me", "", user.Access, 401)
	}
	exec("UPDATE users SET role='user' WHERE email='a@example.test'")
	call("GET", "users", "", a.Access, 403)
	refresh := func(raw string) string { return `{"refresh_token":"` + raw + `"}` }
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- do("POST", "auth/refresh", refresh(a.Refresh), "") }()
	}
	x, y := <-results, <-results
	if x.Code != 200 {
		x, y = y, x
	}
	if x.Code != 200 || y.Code != 401 {
		t.Fatalf("rotation %d %d", x.Code, y.Code)
	}
	rotated := tokens(x.Body.String())
	call("POST", "auth/refresh", refresh(a.Refresh), "", 401)
	call("POST", "auth/logout", "", rotated.Access, 200)
	call("POST", "auth/refresh", refresh(rotated.Refresh), "", 401)
	call("GET", "auth/me", "", a.Access, 401)
	a, b := login(), login()
	call("POST", "auth/logout-all", "", a.Access, 200)
	call("GET", "auth/me", "", b.Access, 401)
	a = login()
	exec("UPDATE auth_sessions SET expires_at=now()-interval '1 minute'")
	call("POST", "auth/refresh", refresh(a.Refresh), "", 401)
	call("GET", "auth/me", "", a.Access, 401)
	a = login()
	call("POST", "auth/change-password", `{"current_password":"demo-password-1","new_password":"demo-password-2"}`, a.Access, 200)
	call("GET", "auth/me", "", a.Access, 401)
	call("POST", "auth/login", credentials, "", 401)
	call("POST", "auth/request-verification", email, "", 202)
	verify := `{"token":"` + mail["a@example.testverify"] + `"}`
	call("POST", "auth/verify-email", verify, "", 200)
	call("POST", "auth/verify-email", verify, "", 401)
	call("POST", "auth/forgot-password", email, "", 202)
	reset := `{"new_password":"demo-password-1","token":"` + mail["a@example.testreset"] + `"}`
	call("POST", "auth/reset-password", reset, "", 200)
	call("POST", "auth/reset-password", reset, "", 401)
	a = login()
	exec("UPDATE users SET is_active=false WHERE email='a@example.test'")
	call("GET", "auth/me", "", a.Access, 401)
	call("POST", "auth/login", credentials, "", 401)
	exec("UPDATE users SET is_active=true WHERE email='a@example.test'")
	call("GET", "auth/me", "", a.Access, 401)
	// A pre-auth user has no password. A reset delivered to its email enrolls it.
	legacy := strings.Replace(credentials, "a@", "c@", 1)
	call("POST", "auth/login", legacy, "", 401)
	call("POST", "auth/forgot-password", strings.Replace(email, "a@", "c@", 1), "", 202)
	legacyReset := strings.Replace(reset, mail["a@example.testreset"], mail["c@example.testreset"], 1)
	call("POST", "auth/reset-password", legacyReset, "", 200)
	legacyLogin := tokens(call("POST", "auth/login", legacy, "", 200))
	exec("UPDATE users SET deleted_at=now() WHERE email='c@example.test'")
	call("GET", "auth/me", "", legacyLogin.Access, 401)
	call("POST", "auth/refresh", refresh(legacyLogin.Refresh), "", 401)
	call("POST", "auth/forgot-password", email, "", 202)
	exec("UPDATE auth_actions SET expires_at=now()")
	expiredRequest, _ := json.Marshal(auth.ResetRequest{Token: mail["a@example.testreset"], Password: "new-password-1"})
	call("POST", "auth/reset-password", string(expiredRequest), "", 401)
	cfg.Security.Cookies = true
	cfg.Security.Origins = []string{"https://client.example"}
	h = newAPI()
	call("POST", "auth/login", credentials, "", 403)
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(credentials))
	req.Header.Set("Origin", cfg.Security.Origins[0])
	req.Header.Set("X-CSRF", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || len(w.Result().Cookies()) != 2 || strings.Contains(w.Body.String(), "token") || !strings.Contains(w.Body.String(), `"expires_in":600`) {
		t.Fatal("cookie login")
	}
	for _, cookie := range w.Result().Cookies() {
		if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("cookie flags")
		}
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "__Host-access" {
			r := httptest.NewRequest("GET", "/api/auth/me", nil)
			r.AddCookie(cookie)
			out := httptest.NewRecorder()
			h.ServeHTTP(out, r)
			if out.Code != 200 {
				t.Fatal("cookie profile")
			}
		}
	}
	cfg.Security = config.SecurityConfig{}
	h = newAPI()
	call("GET", "users", "", "", 404)
	call("POST", "auth/login", credentials, "", 404)
}

func TestLoginSpans(t *testing.T) {
	db := fixtures.Database(t)
	repo := auth.NewRepository(db)
	svc := auth.NewService(repo, nil, strings.Repeat("k", 32), nil)
	if _, err := db.Exec(t.Context(), fixtures.InsertUsers, 1); err != nil {
		t.Fatal(err)
	}
	const pass = "fixture-login-password"
	hash, err := auth.HashInitialPassword(pass)
	if err != nil {
		t.Fatal(err)
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != 11 {
		t.Fatal("expected bcrypt cost 11")
	}
	if _, err = db.Exec(t.Context(), "INSERT INTO auth_credentials(user_id,password_hash) VALUES($1,$2)", fixtures.FirstUserID, hash); err != nil {
		t.Fatal(err)
	}
	recorder := tracetest.NewSpanRecorder()
	provider := sdk.NewTracerProvider(sdk.WithSpanProcessor(recorder))
	defer provider.Shutdown(t.Context())
	ctx, root := provider.Tracer("test").Start(t.Context(), "POST /api/auth/login")
	defer root.End()
	_, err = svc.Login(ctx, "fixture-1@example.test", pass, "", auth.Device{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]sdk.ReadOnlySpan{}
	for _, s := range recorder.Ended() {
		if len(s.Attributes()) != 0 || len(s.Events()) != 0 {
			t.Fatal("login spans must not contain account data")
		}
		got[s.Name()] = s
		t.Log(s.Name(), s.EndTime().Sub(s.StartTime()))
	}
	for _, name := range []string{"lookup_account", "verify_password", "create_session", "generate_tokens", "validate_credentials", "check_factor", "persist_session"} {
		span := got["auth."+name]
		parent := root.SpanContext()
		switch name {
		case "validate_credentials", "check_factor", "persist_session":
			parent = got["auth.create_session"].SpanContext()
		}
		if span == nil || span.Parent().SpanID() != parent.SpanID() {
			t.Fatalf("missing or misplaced span %s", name)
		}
	}
}
