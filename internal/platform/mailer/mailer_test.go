package mailer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/auth"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/tests/fixtures"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(code int) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(""))}
}

func TestDirect(t *testing.T) {
	m, err := New(config.Features{})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return response(503), nil
		}
		return response(200), nil
	})
	if m.Seal("test") != nil || m.Send(t.Context(), "a@example.test", "reset", "test") != nil || calls != 2 {
		t.Fatal("direct retry")
	}
}

func TestWorkerRecovery(t *testing.T) {
	ctx := t.Context()
	db := fixtures.Database(t)
	if _, err := db.Exec(ctx, fixtures.InsertUsers, 1); err != nil {
		t.Fatal(err)
	}
	m, err := New(config.Features{Queue: true, QueueKey: strings.Repeat("x", 32)})
	if err != nil {
		t.Fatal(err)
	}
	svc := auth.NewService(auth.NewRepository(db), users.NewService(users.NewRepository(db)), strings.Repeat("k", 36), m)
	issue := func() {
		if err := svc.RequestAction(ctx, "fixture-1@example.test", "verify"); err != nil {
			t.Fatal(err)
		}
	}
	issue()
	var first []byte
	if err := db.QueryRow(ctx, "SELECT ciphertext FROM email_jobs").Scan(&first); err != nil {
		t.Fatal(err)
	}
	old, err := m.box.Open(nil, nil, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	issue()
	if svc.Confirm(ctx, "verify", string(old), "") == nil {
		t.Fatal("replaced token accepted")
	}
	run, cancel := context.WithCancel(ctx)
	calls := 0
	var key, raw string
	m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		var data struct{ Text string }
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(data.Text, "\n\n")
		if len(parts) != 3 || parts[1] == string(old) {
			t.Fatal("invalid token")
		}
		if calls == 1 {
			raw = parts[1]
			key = r.Header.Get("Idempotency-Key")
			cancel()
			return nil, context.Canceled
		}
		if key == "" || key != r.Header.Get("Idempotency-Key") || raw != parts[1] {
			t.Fatal("unstable delivery")
		}
		if calls == 2 {
			return response(503), nil
		}
		return response(200), nil
	})
	// A superseded job may be claimed first. It must never reach the provider.
	for range 2 {
		_, err = m.process(run, db)
		if calls > 0 {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected interrupted delivery: %d %v", calls, err)
	}
	process := func() {
		if _, err := m.process(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	process()
	if calls != 1 {
		t.Fatal("job leased")
	}
	for range 2 {
		if _, err := db.Exec(ctx, "UPDATE email_jobs SET next_run=now()"); err != nil {
			t.Fatal(err)
		}
		process()
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	if err := svc.Confirm(ctx, "verify", raw, ""); err != nil {
		t.Fatal(err)
	}
	if svc.Confirm(ctx, "verify", raw, "") == nil {
		t.Fatal("reused token")
	}
	issue()
	if _, err := db.Exec(ctx, "UPDATE auth_actions SET expires_at=now()"); err != nil {
		t.Fatal(err)
	}
	process()
	if calls != 3 {
		t.Fatal("expired message")
	}
	issue()
	m.client.Transport = transport(func(*http.Request) (*http.Response, error) { return response(400), nil })
	process()
	var failed bool
	if err := db.QueryRow(ctx, "SELECT failed FROM email_jobs WHERE attempts=1").Scan(&failed); err != nil || !failed {
		t.Fatalf("permanent failure: %v", err)
	}
}
