// Package benchmark drives the real HTTP router over loopback, with disposable PostgreSQL schemas.
package benchmark

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/auth"
	"github.com/moonrill/go-backend-template/internal/server"
	"github.com/moonrill/go-backend-template/tests/fixtures"
	"github.com/prometheus/client_golang/prometheus"
)

var duration = flag.Duration("load", 0, "measurement time per scenario (opt in)")
var clients = flag.Int("clients", 1, "concurrent HTTP clients")

func TestLoad(t *testing.T) {
	if *duration <= 0 {
		t.Skip("pass -load=1s to run")
	}
	if *clients < 1 || *clients > 512 || os.Getenv("TEST_DATABASE_URL") == "" {
		t.Fatal("set TEST_DATABASE_URL and 1..512 clients")
	}
	var readPool *pgxpool.Pool
	for _, name := range []string{"health", "read", "list20", "list100", "deep", "search", "create", "update", "delete", "auth", "login", "mixed", "swagger", "noTotal", "cursor"} {
		parent := t
		t.Run(name, func(t *testing.T) {
			switch name {
			case "list20", "list100", "deep", "noTotal", "cursor", "read", "search":
				if readPool == nil {
					readPool = fixtures.Database(parent)
					seed(t, readPool)
				}
				run(t, name, readPool)
			default:
				db := fixtures.Database(t)
				if name != "health" && name != "swagger" {
					seed(t, db)
				}
				run(t, name, db)
			}
		})
	}
}

func seed(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	if _, err := db.Exec(t.Context(), fixtures.InsertUsers, 100000); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), "ANALYZE users"); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, name string, db *pgxpool.Pool) {
	ctx := t.Context()
	cfg := config.Config{Environment: "test", MetricsEnabled: true, Database: config.DatabaseConfig{Enabled: true, ConnectTimeout: 2 * time.Second}}
	cfg.Security.RequestLimit = 1 << 30
	if name == "auth" || name == "login" {
		cfg.Security.LoginLimit = 1 << 30
		cfg.Security.Enabled = true
		cfg.Security.Key = strings.Repeat("test", 12)
	}
	srv, err := server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), server.Dependencies{DB: db})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler)
	defer ts.Close()
	transport := &http.Transport{MaxIdleConnsPerHost: *clients}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 30 * time.Second}
	token := ""
	call := func(method, path, body string, status int, contains string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, method, ts.URL+"/api/"+path, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status || !bytes.Contains(data, []byte(contains)) || !json.Valid(data) {
			return nil, fmt.Errorf("%s: status %d or invalid body: %v", path, res.StatusCode, err)
		}
		return data, nil
	}
	const credentials = `{"email":"load@example.test","password":"load-password-123"}`
	if name == "auth" || name == "login" {
		const account = `{"email":"load@example.test","password":"load-password-123","full_name":"Load Test"}`
		if _, err := call("POST", "auth/register", account, 201, "load@example.test"); err != nil {
			t.Fatal(err)
		}
		raw, err := call("POST", "auth/login", credentials, 200, "access_token")
		if err != nil {
			t.Fatal(err)
		}
		var session struct {
			Data struct {
				Access string `json:"access_token"`
			}
		}
		if json.Unmarshal(raw, &session) != nil || session.Data.Access == "" {
			t.Fatal("missing token")
		}
		if name == "auth" {
			token = session.Data.Access
		}
	}
	request := func(i int64) error {
		method, path, body, status, want := "GET", "users/"+fixtures.FirstUserID, "", 200, "fixture-1@example.test"
		scenario := name
		if name == "mixed" && i%5 == 0 {
			scenario = "update"
		}
		switch scenario {
		case "health":
			path, want = "health/live", `"status":"live"`
		case "swagger":
			path, want = "swagger/doc.json", `"swagger"`
		case "login":
			method, path, body, want = "POST", "auth/login", credentials, `"access_token"`
		case "auth":
			path, want = "auth/me", "load@example.test"
		case "noTotal", "cursor", "list20", "list100", "deep", "search":
			path = "users?page_size=20"
			want = "fixture-100000@example.test"
			if name == "list100" {
				path = "users?page_size=100"
			}
			if name == "noTotal" {
				path += "&include_total=false"
			}
			if name == "cursor" {
				path += "&cursor=" + base64.RawURLEncoding.EncodeToString([]byte("2025-01-01T02:46:41Z|00000000-0000-4000-8000-000000010001"))
				want = "fixture-10000@example.test"
			}
			if name == "deep" {
				path += "&page=4501"
				want = "fixture-10000@example.test"
			}
			if name == "search" {
				path += "&search=9999"
				want = "fixture-99999@example.test"
			}
		case "create":
			want = fmt.Sprintf("load-%d@example.test", i)
			method, path, status, body = "POST", "users", 201, fmt.Sprintf(`{"email":"%s","full_name":"Load User"}`, want)
		case "update", "delete":
			if i > 100000 {
				return fmt.Errorf("write dataset exhausted, shorten -load")
			}
			path = fmt.Sprintf("users/00000000-0000-4000-8000-%012d", i)
			method, body, want = "PATCH", `{"full_name":"Updated User"}`, "Updated User"
			if scenario == "delete" {
				method, body, want = "DELETE", "", "User deleted"
			}
		}
		raw, err := call(method, path, body, status, want)
		if err == nil && scenario == "login" && !bytes.Contains(raw, []byte(`"refresh_token"`)) {
			return fmt.Errorf("missing refresh token")
		}
		if err == nil && strings.HasPrefix(path, "users?") {
			if (name == "cursor" || name == "noTotal") && bytes.Contains(raw, []byte("total_items")) {
				return fmt.Errorf("unexpected totals")
			}
			size := 20
			if name == "search" {
				size = 19
			}
			if name == "list100" {
				size = 100
			}
			if bytes.Count(raw, []byte(`"email":`)) != size {
				return fmt.Errorf("wrong result length")
			}
		}
		return err
	}
	// Prime HTTP and the pool without consuming write fixtures.
	for range *clients {
		if _, err := call("GET", "health/ready", "", 200, "ready"); err != nil {
			t.Fatal(err)
		}
	}
	var seq, failed atomic.Int64
	var wg sync.WaitGroup
	samples := make([][]time.Duration, *clients)
	before := db.Stat()
	var a, z runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	cpu := cpuSeconds()
	start := time.Now()
	for worker := range *clients {
		wg.Go(func() {
			for time.Since(start) < *duration {
				i := seq.Add(1)
				then := time.Now()
				err := request(i)
				if err != nil {
					if failed.Add(1) == 1 {
						t.Error(err)
					}
					return
				}
				samples[worker] = append(samples[worker], time.Since(then))
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	runtime.ReadMemStats(&z)
	cpu = cpuSeconds() - cpu
	after := db.Stat()
	lat := slices.Concat(samples...)
	n := len(lat)
	if n == 0 {
		t.Fatal("no valid responses")
	}
	slices.Sort(lat)
	ms := func(p int) float64 { return float64(lat[(n*p-1)/100]) / 1e6 }
	t.Logf("%s c=%d pool=%d n=%d err=%.2f%% rps=%.0f ms=%.2f/%.2f/%.2f cpu=%.2f heapMiB=%.1f B/op=%d alloc/op=%d GC=%d go=%d wait_ms=%.2f", name, *clients, before.MaxConns(), n, 100*float64(failed.Load())/float64(seq.Load()), float64(n)/elapsed, ms(50), ms(95), ms(99), cpu/elapsed, float64(z.HeapAlloc)/(1<<20), (z.TotalAlloc-a.TotalAlloc)/uint64(n), (z.Mallocs-a.Mallocs)/uint64(n), z.NumGC-a.NumGC, runtime.NumGoroutine(), float64(after.EmptyAcquireWaitTime()-before.EmptyAcquireWaitTime())/1e6)
	checkWrites(t, db, name, n)
}

func cpuSeconds() float64 {
	metrics, err := prometheus.DefaultGatherer.Gather()
	if err == nil {
		for _, m := range metrics {
			if m.GetName() == "process_cpu_seconds_total" {
				return m.Metric[0].GetCounter().GetValue()
			}
		}
	}
	return 0
}

func checkWrites(t *testing.T, db *pgxpool.Pool, name string, n int) {
	if name == "login" {
		var total, active int
		err := db.QueryRow(t.Context(), "SELECT count(*),count(*) FILTER (WHERE revoked_at IS NULL) FROM auth_sessions").Scan(&total, &active)
		// Include the warm-up login.
		if err != nil || total != n+1 || active != min(n+1, config.AuthOptions{}.Defaults().Max) {
			t.Fatalf("sessions total=%d active=%d measured=%d err=%v", total, active, n, err)
		}
		return
	}
	predicate := map[string]string{"create": "email LIKE 'load-%'", "update": "full_name='Updated User'", "mixed": "full_name='Updated User'", "delete": "deleted_at IS NOT NULL"}[name]
	if predicate == "" {
		return
	}
	if name == "mixed" {
		n /= 5
	}
	var got int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM users WHERE "+predicate).Scan(&got); err != nil || got != n {
		t.Fatalf("writes %d want %d: %v", got, n, err)
	}
}

// BenchmarkSessionStart isolates session writes from bcrypt and HTTP.
func BenchmarkSessionStart(b *testing.B) {
	db := fixtures.Database(b)
	ctx := b.Context()
	if _, err := db.Exec(ctx, fixtures.InsertUsers, 1); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO auth_credentials(user_id,password_hash) VALUES($1,'fixture')", fixtures.FirstUserID); err != nil {
		b.Fatal(err)
	}
	repo := auth.NewRepository(db)
	account, err := repo.Account(ctx, "fixture-1@example.test")
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		var hash [32]byte
		rand.Read(hash[:])
		if _, err := repo.Start(ctx, account, hash[:], auth.Device{}, ""); err != nil {
			b.Fatal(err)
		}
	}
}
