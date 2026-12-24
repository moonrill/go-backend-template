package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/platform/redis"
	"github.com/moonrill/go-backend-template/internal/platform/storage/minio"
)

func testConfig() config.Config {
	return config.Config{
		Name:            "test-api",
		Environment:     "test",
		Port:            "8080",
		ReadTimeout:     5 * time.Second,
		WriteTimeout:    5 * time.Second,
		IdleTimeout:     30 * time.Second,
		ShutdownTimeout: 5 * time.Second,
		LogLevel:        "info",
		MetricsEnabled:  true,
		Database: config.DatabaseConfig{
			Enabled:        false,
			MaxConns:       5,
			MinConns:       1,
			ConnectTimeout: time.Second,
		},
	}
}

func TestRoutingErrors(t *testing.T) {
	srv, err := New(testConfig(), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		status       int
		code         string
	}{{"GET", "/api/missing", 404, "NOT_FOUND"}, {"POST", "/api/health/live", 405, "METHOD_NOT_ALLOWED"}} {
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		var body struct {
			Success *bool
			Error   struct {
				Code, Message string
				ID            string `json:"request_id"`
			}
		}
		if rec.Code != tc.status || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Success == nil || *body.Success || body.Error.Code != tc.code || body.Error.Message == "" || body.Error.ID == "" || body.Error.ID != rec.Header().Get("X-Request-ID") {
			t.Fatalf("%s: %d %s", tc.path, rec.Code, rec.Body)
		}
	}
}

func TestServerHealthAndMetrics(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := testConfig()

	srv, err := New(cfg, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	for _, path := range []string{"/api/health/live", "/api/health/ready"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/metrics", nil)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/metrics status = %d, want 200", rec.Code)
	}
}

func TestServerReadyFailsWhenDatabaseEnabledButUnavailable(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := testConfig()
	cfg.Database.Enabled = true

	srv, err := New(cfg, logger, Dependencies{DB: nil})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/health/ready", nil)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/health/ready status = %d, want 503", rec.Code)
	}
}

func TestServerMetricsDisabled(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := testConfig()
	cfg.MetricsEnabled = false

	srv, err := New(cfg, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/metrics", nil)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/metrics when disabled status = %d, want 404", rec.Code)
	}
}

func TestServerUntrustedProxyIgnoresForwardedFor(t *testing.T) {
	var logBuf strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	cfg := testConfig()
	cfg.TrustedProxies = nil // Do not trust any proxy by default

	srv, err := New(cfg, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/health/live", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)

	logs := logBuf.String()
	if strings.Contains(logs, "203.0.113.99") {
		t.Fatalf("expected X-Forwarded-For to be ignored when TrustedProxies is empty, logs: %s", logs)
	}
	if !strings.Contains(logs, "192.0.2.10") {
		t.Fatalf("expected RemoteAddr IP 192.0.2.10 in logs, got: %s", logs)
	}
}

func TestServerRedisReadiness(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("redis disabled does not affect readiness", func(t *testing.T) {
		cfg := testConfig()
		cfg.Redis.Enabled = false

		srv, err := New(cfg, logger)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/health/ready", nil)
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/health/ready status = %d, want 200", rec.Code)
		}
	})

	t.Run("redis enabled but unavailable fails ready, live still passes", func(t *testing.T) {
		cfg := testConfig()
		cfg.Redis.Enabled = true
		cfg.Redis.DialTimeout = 500 * time.Millisecond

		srv, err := New(cfg, logger, Dependencies{Redis: nil})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		// Liveness must NOT fail just because Redis is unavailable
		liveReq := httptest.NewRequest(http.MethodGet, "/api/health/live", nil)
		liveRec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(liveRec, liveReq)
		if liveRec.Code != http.StatusOK {
			t.Fatalf("GET /api/health/live status = %d, want 200", liveRec.Code)
		}

		// Readiness must reflect unavailable dependency
		readyReq := httptest.NewRequest(http.MethodGet, "/api/health/ready", nil)
		readyRec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(readyRec, readyReq)
		if readyRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /api/health/ready status = %d, want 503", readyRec.Code)
		}
		if !strings.Contains(readyRec.Body.String(), `"redis":"unavailable"`) {
			t.Fatalf("expected redis:unavailable in body, got: %s", readyRec.Body.String())
		}
	})

	t.Run("redis enabled and healthy passes readiness", func(t *testing.T) {
		mr := miniredis.RunT(t)
		cfg := testConfig()
		cfg.Redis.Enabled = true
		cfg.Redis.URL = "redis://" + mr.Addr() + "/0"
		cfg.Redis.DialTimeout = 1 * time.Second

		client, err := redis.New(context.Background(), cfg.Redis)
		if err != nil {
			t.Fatalf("redis.New() error = %v", err)
		}
		defer client.Close()

		srv, err := New(cfg, logger, Dependencies{Redis: client})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/health/ready", nil)
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/health/ready status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"redis":"ready"`) {
			t.Fatalf("expected redis:ready in body, got: %s", rec.Body.String())
		}
	})
}

func TestServerMinIOReadiness(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("minio disabled does not affect readiness", func(t *testing.T) {
		cfg := testConfig()
		cfg.MinIO.Enabled = false

		srv, err := New(cfg, logger)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/health/ready", nil)
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/health/ready status = %d, want 200", rec.Code)
		}
	})

	t.Run("minio enabled but unavailable fails ready, live still passes", func(t *testing.T) {
		cfg := testConfig()
		cfg.MinIO.Enabled = true
		cfg.MinIO.ConnectTimeout = 500 * time.Millisecond

		srv, err := New(cfg, logger, Dependencies{MinIO: nil})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		// Liveness must NOT fail just because MinIO is unavailable
		liveReq := httptest.NewRequest(http.MethodGet, "/api/health/live", nil)
		liveRec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(liveRec, liveReq)
		if liveRec.Code != http.StatusOK {
			t.Fatalf("GET /api/health/live status = %d, want 200", liveRec.Code)
		}

		// Readiness must reflect unavailable dependency
		readyReq := httptest.NewRequest(http.MethodGet, "/api/health/ready", nil)
		readyRec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(readyRec, readyReq)
		if readyRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /api/health/ready status = %d, want 503", readyRec.Code)
		}
		if !strings.Contains(readyRec.Body.String(), `"minio":"unavailable"`) {
			t.Fatalf("expected minio:unavailable in body, got: %s", readyRec.Body.String())
		}
	})

	t.Run("minio enabled and healthy passes readiness", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodHead:
				w.WriteHeader(http.StatusOK)
			case http.MethodGet:
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write([]byte(`<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">us-east-1</LocationConstraint>`))
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer ts.Close()

		endpoint := strings.TrimPrefix(ts.URL, "http://")
		cfg := testConfig()
		cfg.MinIO.Enabled = true
		cfg.MinIO.Endpoint = endpoint
		cfg.MinIO.Bucket = "ready-bucket"
		cfg.MinIO.AccessKey = "key"
		cfg.MinIO.SecretKey = "secret"
		cfg.MinIO.UseSSL = false
		cfg.MinIO.ConnectTimeout = 1 * time.Second

		client, err := minio.New(context.Background(), cfg.MinIO)
		if err != nil {
			t.Fatalf("minio.New() error = %v", err)
		}
		defer client.Close()

		srv, err := New(cfg, logger, Dependencies{MinIO: client})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/health/ready", nil)
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/health/ready status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"minio":"ready"`) {
			t.Fatalf("expected minio:ready in body, got: %s", rec.Body.String())
		}
	})
}

func TestServerTracingEnabled(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := testConfig()
	cfg.TracingEnabled = true
	cfg.Tracing.Enabled = true
	cfg.Tracing.ServiceName = "test-tracing-api"

	srv, err := New(cfg, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/health/live", nil)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestServerSwaggerEndpoints(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := testConfig()

	srv, err := New(cfg, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// 1. /api/swagger redirect
	req1 := httptest.NewRequest(http.MethodGet, "/api/swagger", nil)
	rec1 := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusMovedPermanently {
		t.Fatalf("GET /api/swagger status = %d, want 301", rec1.Code)
	}
	if loc := rec1.Header().Get("Location"); loc != "/api/swagger/index.html" {
		t.Fatalf("GET /api/swagger redirect location = %q, want /api/swagger/index.html", loc)
	}

	// 2. /api/swagger/index.html
	req2 := httptest.NewRequest(http.MethodGet, "/api/swagger/index.html", nil)
	rec2 := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /api/swagger/index.html status = %d, want 200", rec2.Code)
	}
	if !strings.Contains(rec2.Body.String(), "requestInterceptor") || !strings.Contains(rec2.Body.String(), `"Bearer " + token`) {
		t.Fatalf("expected Swagger Bearer interceptor, got: %s", rec2.Body.String()[:100])
	}

	for _, asset := range []string{"swagger-ui.css", "swagger-ui-bundle.js", "swagger-ui-standalone-preset.js", "favicon-32x32.png"} {
		w := httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/swagger/"+asset, nil))
		if w.Code != 200 || w.Body.Len() == 0 {
			t.Errorf("%s: status %d", asset, w.Code)
		}
	}
	// 3. /api/swagger/doc.json
	req3 := httptest.NewRequest(http.MethodGet, "/api/swagger/doc.json", nil)
	rec3 := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET /api/swagger/doc.json status = %d, want 200", rec3.Code)
	}
	if !strings.Contains(rec3.Body.String(), "Go Backend Template API") {
		t.Fatalf("expected API title in doc.json, got: %s", rec3.Body.String()[:100])
	}
}

func TestServerSwaggerMaliciousHostHeader(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := testConfig()

	srv, err := New(cfg, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	maliciousHosts := []string{
		"evil.attacker.com",
		"phishing-site.example.org:8443",
		"169.254.169.254",
		"localhost:8080/malicious",
		`evil.com", "injected": "json`,
	}

	for _, malHost := range maliciousHosts {
		req := httptest.NewRequest(http.MethodGet, "/api/swagger/doc.json", nil)
		req.Host = malHost
		req.Header.Set("X-Forwarded-Proto", "evilproto")
		rec := httptest.NewRecorder()

		srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request with host %q returned status %d, want 200", malHost, rec.Code)
		}

		body := rec.Body.String()
		if strings.Contains(body, malHost) {
			t.Errorf("Swagger doc was poisoned with untrusted Host header %q", malHost)
		}
		if strings.Contains(body, "evilproto") {
			t.Errorf("Swagger doc was poisoned with untrusted X-Forwarded-Proto header")
		}
	}

	// A cached document must let the UI resolve requests against its own origin.
	normalReq := httptest.NewRequest(http.MethodGet, "/api/swagger/doc.json", nil)
	normalRec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(normalRec, normalReq)

	if normalRec.Code != http.StatusOK {
		t.Fatalf("normal request status = %d, want 200", normalRec.Code)
	}
	var doc struct {
		Host, BasePath string
		Schemes        []string
	}
	if err := json.Unmarshal(normalRec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Host != "" || len(doc.Schemes) != 0 || doc.BasePath != "/api" {
		t.Fatalf("Swagger must follow the UI origin: %+v", doc)
	}
}

func TestServerSwaggerConcurrentRequests(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := testConfig()

	srv, err := New(cfg, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	const goroutines = 50
	const requestsPerGoroutine = 10
	var wg sync.WaitGroup

	errCh := make(chan error, goroutines*requestsPerGoroutine)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for j := 0; j < requestsPerGoroutine; j++ {
				var path string
				if j%2 == 0 {
					path = "/api/swagger/doc.json"
				} else {
					path = "/api/swagger/index.html"
				}
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Host = fmt.Sprintf("tenant-%d-%d.example.com", workerID, j)
				req.Header.Set("X-Forwarded-Proto", "https")
				rec := httptest.NewRecorder()

				srv.Handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					errCh <- fmt.Errorf("worker %d req %d: unexpected status %d", workerID, j, rec.Code)
					return
				}
			}
		}(i)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
}

func TestUsersRoutesRequireDatabase(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		cfg := testConfig()
		cfg.Database.Enabled = enabled
		srv, err := New(cfg, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/users", nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("DB enabled=%v, nil pool: got %d", enabled, w.Code)
		}
	}
}

func TestRestrictedOperations(t *testing.T) {
	cfg := testConfig()
	cfg.Environment = "production"
	for _, secret := range []string{"", strings.Repeat("ops-", 10)} {
		cfg.Security.OpsToken = secret
		srv, err := New(cfg, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/api/metrics", "/api/swagger/doc.json"} {
			for _, pass := range []bool{false, true} {
				r := httptest.NewRequest("GET", path, nil)
				want := 401
				if pass {
					r.Header.Set("Authorization", "Bearer "+secret)
					want = 200
				}
				if secret == "" {
					want = 404
				}
				w := httptest.NewRecorder()
				srv.Handler.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("%s got %d want %d", path, w.Code, want)
				}
			}
		}
	}
}
