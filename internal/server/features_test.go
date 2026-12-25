package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/files"
	"github.com/moonrill/go-backend-template/internal/platform/storage/minio"
	"github.com/moonrill/go-backend-template/tests/fixtures"
)

type testBucket struct {
	minio.Storage
	key  string
	fail bool
}

func (b *testBucket) PutObject(_ context.Context, key string, _ io.Reader, _ int64, kind string) error {
	b.key = key
	if b.fail || kind != "image/png" {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func (b *testBucket) DeleteObject(_ context.Context, key string) error {
	if key != b.key {
		return io.ErrUnexpectedEOF
	}
	b.key = ""
	return nil
}

func (b *testBucket) PresignedGetURL(_ context.Context, key string, ttl time.Duration) (string, error) {
	if key != b.key || ttl != 5*time.Minute {
		return "", io.ErrUnexpectedEOF
	}
	return "https://bucket.example/" + key, nil
}

func TestOptionalRoutes(t *testing.T) {
	cfg := testConfig()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := New(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, httptest.NewRequest("POST", "/api/files", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestOptionalFeatures(t *testing.T) {
	db := fixtures.Database(t)
	ctx := t.Context()
	cfg := testConfig()
	cfg.Database.Enabled = true
	cfg.Security.Enabled = true
	cfg.Security.Key = strings.Repeat("key!", 10)
	cfg.MinIO.Enabled = true
	cfg.Features = config.Features{Files: true, Idempotency: true, Audit: true}
	bucket := new(testBucket)
	fs := files.NewService(files.NewRepository(db), bucket)
	srv, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Dependencies{DB: db, Files: fs})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, token, body, kind string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/"+path, strings.NewReader(body))
		if kind == "" {
			kind = "application/json"
		}
		r.Header.Set("Content-Type", kind)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if path == "users" && method == "POST" {
			r.Header.Set("Idempotency-Key", "test-key")
		}
		w := httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s %s got %d want %d", method, path, w.Code, want)
		}
		return w.Body.String()
	}
	field := func(raw, name string) string {
		var out struct{ Data map[string]any }
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		v, _ := out.Data[name].(string)
		if v == "" {
			t.Fatal("missing " + name)
		}
		return v
	}
	login := func(name string) string {
		props := `"email":"` + name + `@example.test","password":"my-test-12345678"`
		call("POST", "auth/register", "", "{"+props+`,"full_name":"Test Name"}`, "", 201)
		if name == "admin" {
			if _, err := db.Exec(ctx, "UPDATE users SET role='admin' WHERE email='admin@example.test'"); err != nil {
				t.Fatal(err)
			}
		}
		return field(call("POST", "auth/login", "", "{"+props+"}", "", 200), "access_token")
	}
	admin, other := login("admin"), login("other")
	body := `{"full_name":"Test User","email":"new@example.test"}`
	call("POST", "users", other, body, "", 403)
	ch := make(chan string, 2)
	start := make(chan struct{})
	for range 2 {
		go func() { <-start; ch <- call("POST", "users", admin, body, "", 201) }()
	}
	close(start)
	one, two := <-ch, <-ch
	if one != two {
		t.Fatal("different replay")
	}
	id := field(one, "id")
	changed := strings.Replace(body, "new@", "another@", 1)
	call("POST", "users", admin, changed, "", 409)
	if _, err := db.Exec(ctx, "UPDATE request_keys SET expires_at=now()"); err != nil {
		t.Fatal(err)
	}
	call("POST", "users", admin, changed, "", 201)
	call("PATCH", "users/"+id, admin, `{"role":"admin"}`, "", 200)
	upload := func(data []byte, want int) string {
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		part, err := writer.CreateFormFile("file", "../test.png")
		if err != nil {
			t.Fatal(err)
		}
		part.Write(data)
		writer.Close()
		return call("POST", "files", admin, buf.String(), writer.FormDataContentType(), want)
	}
	upload([]byte("not PNG"), 400)
	upload(make([]byte, 5<<20+1), 400)
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	bucket.fail = true
	upload(img.Bytes(), 503)
	if bucket.key != "" {
		t.Fatal("orphan")
	}
	bucket.fail = false
	path := "files/" + field(upload(img.Bytes(), 201), "id")
	if bucket.key != path {
		t.Fatal("unexpected object key")
	}
	call("GET", path, other, "", "", 404)
	call("DELETE", path, other, "", "", 404)
	call("GET", path, admin, "", "", 200)
	call("DELETE", path, admin, "", "", 200)
	call("GET", path, admin, "", "", 404)
	// Simulate a crash between writing the object and publishing its metadata.
	pending := field(upload(img.Bytes(), 201), "id")
	if _, err := db.Exec(ctx, "UPDATE files SET ready=false,created_at=now()-interval '2 hours' WHERE id=$1", pending); err != nil {
		t.Fatal(err)
	}
	if err := fs.Cleanup(ctx); err != nil || bucket.key != "" {
		t.Fatalf("pending cleanup: %v", err)
	}
	call("POST", "auth/logout-all", admin, "{}", "", 200)
	for _, action := range []string{"PATCH /api/users/:id role", "POST /api/auth/logout-all"} {
		var count int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action=$1 AND status=200 AND actor_id IS NOT NULL", action).Scan(&count); err != nil || count != 1 {
			t.Errorf("audit %s: %d %v", action, count, err)
		}
	}
}
