package users_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/server"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
	"github.com/moonrill/go-backend-template/tests/fixtures"
)

func postgresUsersHandler(t testing.TB) http.Handler {
	pool := fixtures.Database(t)
	cfg := config.Config{
		Name:            "test-api",
		Environment:     "test",
		Port:            "8080",
		ReadTimeout:     5 * time.Second,
		WriteTimeout:    5 * time.Second,
		IdleTimeout:     30 * time.Second,
		ShutdownTimeout: 5 * time.Second,
		LogLevel:        "info",
		Database: config.DatabaseConfig{
			Enabled:        true,
			ConnectTimeout: 2 * time.Second,
		},
	}
	if _, benchmarking := t.(*testing.B); benchmarking {
		// Exercise the limiter without exhausting its per-minute budget.
		cfg.Security.RequestLimit = 1 << 30
		if _, err := pool.Exec(t.Context(), fixtures.InsertUsers, 100); err != nil {
			t.Fatal(err)
		}
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	srv, err := server.New(cfg, logger, server.Dependencies{DB: pool})
	if err != nil {
		t.Fatalf("server.New() error = %v", err)
	}

	return srv.Handler
}

func BenchmarkGetUserByID(b *testing.B) {
	h := postgresUsersHandler(b)
	path := "/api/users/" + fixtures.FirstUserID
	first := httptest.NewRecorder()
	h.ServeHTTP(first, httptest.NewRequest("GET", path, nil))
	var response users.UserSuccessResponse
	if err := json.Unmarshal(first.Body.Bytes(), &response); err != nil || first.Code != 200 || response.Data.ID != fixtures.FirstUserID {
		b.Fatal(first.Body.String())
	}
	b.ReportAllocs()
	for b.Loop() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), first.Body.Bytes()) {
			b.Fatal(w.Body.String())
		}
	}
}

func TestUsersModulePostgresIntegration(t *testing.T) {
	handler := postgresUsersHandler(t)
	// Seed 3 users via HTTP POST /api/users
	seedPayloads := []string{
		`{"email":"charlie@example.com","full_name":"Charlie Admin","role":"admin","is_active":true}`,
		`{"email":"alice@example.com","full_name":"Alice User","role":"user","is_active":true}`,
		`{"email":"bob@example.com","full_name":"Bob User","role":"user","is_active":false}`,
	}
	var createdIDs []string
	for _, payload := range seedPayloads {
		req := httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /api/users status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Data users.UserResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal create: %v", err)
		}
		createdIDs = append(createdIDs, resp.Data.ID)
	}

	// Verify pagination and sorting by email ASC (page_size=2, page=1 -> alice, bob)
	req := httptest.NewRequest(http.MethodGet, "/api/users?page=1&page_size=2&sort_by=email&sort_order=asc", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/users status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Success bool                 `json:"success"`
		Data    []users.UserResponse `json:"data"`
		Meta    httpx.PageMeta       `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if listResp.Meta.TotalItems == nil || *listResp.Meta.TotalItems != 3 || listResp.Meta.TotalPages == nil || *listResp.Meta.TotalPages != 2 || len(listResp.Data) != 2 {
		t.Fatalf("unexpected pagination meta/data: meta=%+v len=%d", listResp.Meta, len(listResp.Data))
	}
	if listResp.Data[0].Email != "alice@example.com" || listResp.Data[1].Email != "bob@example.com" {
		t.Fatalf("unexpected sort order: got [%s, %s]", listResp.Data[0].Email, listResp.Data[1].Email)
	}

	// Verify filtering by role=admin and search
	req = httptest.NewRequest(http.MethodGet, "/api/users?role=admin&search=charlie", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal filtered list: %v", err)
	}
	if listResp.Meta.TotalItems == nil || *listResp.Meta.TotalItems != 1 || listResp.Data[0].Email != "charlie@example.com" {
		t.Fatalf("unexpected filtered result: %+v", listResp)
	}

	// Verify PATCH and DELETE against PostgreSQL
	targetID := createdIDs[0]
	req = httptest.NewRequest(http.MethodPatch, "/api/users/"+targetID, bytes.NewBufferString(`{"full_name":"Charlie Lead Admin"}`))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/users/"+targetID, nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d, want 200", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/users/"+targetID, nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after DELETE status = %d, want 404", rec.Code)
	}
}

func TestCursorPagination(t *testing.T) {
	pool := fixtures.Database(t)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(fixtures.InsertUsers, 4)
	exec("UPDATE users SET created_at='2025-01-01T00:00:00Z'")
	srv, err := server.New(config.Config{Environment: "test", Database: config.DatabaseConfig{Enabled: true}}, slog.Default(), server.Dependencies{DB: pool})
	if err != nil {
		t.Fatal(err)
	}
	list := func(q string) users.UserListResponse {
		t.Helper()
		w := httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/users?page_size=2&"+q, nil))
		var v users.UserListResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || !v.Success {
			t.Fatal(w.Code, w.Body)
		}
		return v
	}
	normal, fast, first := list("page=1"), list("include_total=false"), list("cursor=start")
	if normal.Meta.TotalItems == nil || *normal.Meta.TotalItems != 4 || fast.Meta.TotalItems != nil || fast.Meta.TotalPages != nil || fast.Meta.Page != 1 || first.Meta.Page != 0 || first.Meta.NextCursor == "" || first.Meta.TotalItems != nil {
		t.Fatal(normal.Meta, fast.Meta, first.Meta)
	}
	if len(first.Data) != 2 || first.Data[0].ID != fixtures.FirstUserID || !reflect.DeepEqual(normal.Data, fast.Data) || !reflect.DeepEqual(first.Data, normal.Data) {
		t.Fatal(first.Data)
	}
	// Delete the boundary row and insert a newer row before requesting page two.
	exec("UPDATE users SET deleted_at=now() WHERE id=$1", first.Data[1].ID)
	exec("INSERT INTO users(email,full_name,created_at) VALUES('new@example.test','New User','2025-01-02')")
	next := list("cursor=" + first.Meta.NextCursor)
	if len(next.Data) != 2 || next.Data[0].FullName != "Fixture User 3" || next.Data[1].FullName != "Fixture User 4" || next.Meta.NextCursor != "" {
		t.Fatal(next)
	}
}
