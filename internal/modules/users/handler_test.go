package users_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/moonrill/go-backend-template/internal/middleware"
	"github.com/moonrill/go-backend-template/internal/modules/users"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type fakeRepo struct {
	mu    sync.Mutex
	items map[string]users.User
	seq   int
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		items: make(map[string]users.User),
	}
}

func (f *fakeRepo) Create(_ context.Context, arg users.User, _ string) (users.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, existing := range f.items {
		if existing.Email == arg.Email {
			return users.User{}, users.ErrEmailConflict
		}
	}

	f.seq++
	id := "11111111-2222-3333-4444-55555555555" + string(rune('0'+f.seq))
	now := time.Now().UTC()
	u := users.User{
		ID:        id,
		Email:     arg.Email,
		FullName:  arg.FullName,
		Role:      arg.Role,
		IsActive:  arg.IsActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	f.items[id] = u
	return u, nil
}

func (f *fakeRepo) GetByID(_ context.Context, id string) (users.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	u, ok := f.items[id]
	if !ok {
		return users.User{}, users.ErrUserNotFound
	}
	return u, nil
}

func (f *fakeRepo) List(_ context.Context, _ users.ListUsersFilter) ([]users.User, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]users.User, 0, len(f.items))
	for _, u := range f.items {
		out = append(out, u)
	}
	return out, int64(len(out)), nil
}

func (f *fakeRepo) Update(_ context.Context, userID string, arg users.UpdateInput) (users.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	u, ok := f.items[userID]
	if !ok {
		return users.User{}, users.ErrUserNotFound
	}
	if arg.Email != nil {
		for id, existing := range f.items {
			if id != userID && existing.Email == *arg.Email {
				return users.User{}, users.ErrEmailConflict
			}
		}
		u.Email = *arg.Email
	}
	if arg.FullName != nil {
		u.FullName = *arg.FullName
	}
	if arg.Role != nil {
		u.Role = *arg.Role
	}
	if arg.IsActive != nil {
		u.IsActive = *arg.IsActive
	}
	u.UpdatedAt = time.Now().UTC()
	f.items[userID] = u
	return u, nil
}

func (f *fakeRepo) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.items[id]; !ok {
		return users.ErrUserNotFound
	}
	delete(f.items, id)
	return nil
}

func setupTestRouter() *gin.Engine {
	repo := newFakeRepo()
	svc := users.NewService(repo)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	h := users.NewHandler(svc, logger)

	r := gin.New()
	r.Use(middleware.RequestID())
	h.RegisterRoutes(r.Group("/api"))
	return r
}

func TestUsersHandlerCRUDAndValidation(t *testing.T) {
	r := setupTestRouter()

	// 1. Create valid user
	createBody := `{"email":"Alice@Example.com","full_name":"Alice Smith","role":"admin"}`
	req := httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewBufferString(createBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/users status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}

	var createResp struct {
		Success bool               `json:"success"`
		Data    users.UserResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}
	if !createResp.Success || createResp.Data.Email != "alice@example.com" || !createResp.Data.IsActive {
		t.Fatalf("unexpected created user: %+v", createResp.Data)
	}
	userID := createResp.Data.ID

	// 2. Duplicate email returns 409 Conflict
	req = httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewBufferString(createBody))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate POST status = %d, want 409", rec.Code)
	}
	var conflictResp struct {
		Success bool `json:"success"`
		Error   struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &conflictResp); err != nil {
		t.Fatalf("unmarshal conflict response: %v", err)
	}
	if conflictResp.Error.RequestID == "" {
		t.Fatal("expected non-empty request_id in error response")
	}

	// 3. Unknown JSON field rejected with 400
	req = httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewBufferString(`{"email":"b@example.com","full_name":"Bob","extra":123}`))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field POST status = %d, want 400", rec.Code)
	}

	// 4. Invalid fields rejected with 400 VALIDATION_ERROR
	req = httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewBufferString(`{"email":"not-an-email","full_name":"A","role":"superadmin"}`))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid input POST status = %d, want 400", rec.Code)
	}

	// 5. GetByID with invalid UUID returns 400
	req = httptest.NewRequest(http.MethodGet, "/api/users/not-a-uuid", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET invalid UUID status = %d, want 400", rec.Code)
	}

	// 6. GetByID with non-existent UUID returns 404
	req = httptest.NewRequest(http.MethodGet, "/api/users/00000000-0000-0000-0000-000000000000", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET non-existent UUID status = %d, want 404", rec.Code)
	}

	// 7. GetByID succeeds
	req = httptest.NewRequest(http.MethodGet, "/api/users/"+userID, nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET user status = %d, want 200", rec.Code)
	}

	// 8. PATCH with empty object returns 400
	req = httptest.NewRequest(http.MethodPatch, "/api/users/"+userID, bytes.NewBufferString(`{}`))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty PATCH status = %d, want 400", rec.Code)
	}

	// 9. PATCH valid update succeeds
	req = httptest.NewRequest(http.MethodPatch, "/api/users/"+userID, bytes.NewBufferString(`{"full_name":"Alice Updated","is_active":false}`))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}

	// 10. List users with invalid sort_by rejected (allowlist enforcement)
	req = httptest.NewRequest(http.MethodGet, "/api/users?sort_by=password%20DROP%20TABLE%20users", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid sort_by GET status = %d, want 400", rec.Code)
	}

	// 11. List users succeeds with pagination metadata
	req = httptest.NewRequest(http.MethodGet, "/api/users?page=1&page_size=10&sort_by=email&sort_order=asc", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/users status = %d, want 200", rec.Code)
	}

	// 12. DELETE succeeds with 200 and subsequent DELETE returns 404
	req = httptest.NewRequest(http.MethodDelete, "/api/users/"+userID, nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d, want 200", rec.Code)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/users/"+userID, nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second DELETE status = %d, want 404", rec.Code)
	}
}

func TestParseListUsersFilterValidation(t *testing.T) {
	_, err := users.ParseListUsersFilter("0", "200", "invalid", "notbool", "", "badcol", "sideways")
	var valErr *users.ValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	if len(valErr.Fields) != 6 {
		t.Fatalf("expected 6 field errors, got %d: %+v", len(valErr.Fields), valErr.Fields)
	}
}

type failedRead struct{ users.Repository }

func (failedRead) GetByID(context.Context, string) (users.User, error) {
	return users.User{}, errors.New("private driver detail")
}

func TestPrivateErrorStaysInLogs(t *testing.T) {
	var log bytes.Buffer
	h := users.NewHandler(users.NewService(failedRead{}), slog.New(slog.NewTextHandler(&log, nil)))
	r := gin.New()
	r.Use(middleware.RequestID())
	h.RegisterRoutes(r.Group("/api"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/users/11111111-2222-3333-4444-555555555555", nil))
	if w.Code != 500 || !strings.Contains(w.Body.String(), "INTERNAL_ERROR") || strings.Contains(w.Body.String(), "private driver detail") || !strings.Contains(log.String(), "private driver detail") {
		t.Fatalf("response=%s log=%s", w.Body, log.String())
	}
}

func TestUsersHTTPContract(t *testing.T) {
	h := setupTestRouter()
	request := func(method, path, body string, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, "/api/users"+path, strings.NewReader(body))
		r.Header.Set("X-Request-ID", "contract-test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body, status)
		}
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v["success"] != (status < 400) {
			t.Fatalf("invalid envelope %s", w.Body)
		}
		return v
	}
	empty := func() {
		v := request("GET", "", "", 200)
		m := v["meta"].(map[string]any)
		if len(v["data"].([]any)) != 0 || m["page"] != 1.0 || m["page_size"] != 20.0 || m["total_items"] != 0.0 || m["total_pages"] != 0.0 {
			t.Fatal(v)
		}
	}
	empty()
	const payload = `{"email":"Test@example.com","full_name":" Jane "}`
	user := request("POST", "", payload, 201)["data"].(map[string]any)
	if len(user) != 9 || user["email_verified"] != false || user["email_verified_at"] != nil || user["role"] != "user" || user["is_active"] != true || user["email"] != "test@example.com" || user["full_name"] != "Jane" || user["created_at"] == nil || user["updated_at"] == nil {
		t.Fatal(user)
	}
	path := "/" + user["id"].(string)
	request("PATCH", path, `{"is_active":false}`, 200)
	updated := request("PATCH", path, `{"role":"admin"}`, 200)["data"].(map[string]any)
	if updated["is_active"] != false || updated["email"] != user["email"] || updated["role"] != "admin" {
		t.Fatal(updated)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
		code, field        string
	}{
		{"GET", "?role=viewer", "", 400, "VALIDATION_ERROR", "role"},
		{"PATCH", path, `{"role":"member"}`, 400, "VALIDATION_ERROR", "role"},
		{"POST", "", `{"email":"old@example.test","full_name":"Old Role","role":"viewer"}`, 400, "VALIDATION_ERROR", "role"},
		{"GET", "/bad", "", 400, "VALIDATION_ERROR", "id"},
		{"GET", "?include_total=maybe", "", 400, "VALIDATION_ERROR", "include_total"},
		{"GET", "?cursor=bad", "", 400, "VALIDATION_ERROR", "cursor"},
		{"GET", "?cursor=start&page=1", "", 400, "VALIDATION_ERROR", "cursor"},
		{"GET", "?cursor=start&sort_by=email", "", 400, "VALIDATION_ERROR", "cursor"},
		{"GET", "?cursor=start&role=admin", "", 400, "VALIDATION_ERROR", "cursor"},
		{"GET", "?cursor=start&include_total=true", "", 400, "VALIDATION_ERROR", "cursor"},
		{"GET", "?page=2147483647", "", 400, "VALIDATION_ERROR", "page"},
		{"GET", "?page_size=101", "", 400, "VALIDATION_ERROR", "page_size"},
		{"PATCH", path, "{}", 400, "VALIDATION_ERROR", "body"},
		{"POST", "", strings.TrimSuffix(payload, "}") + `,"password":"ExamplePassword123!"}`, 400, "VALIDATION_ERROR", "password"},
		{"POST", "", payload + "{}", 400, "INVALID_JSON", ""},
		{"PATCH", path, `{"extra":1}`, 400, "INVALID_JSON", ""},
		{"POST", "", `{"full_name":"` + strings.Repeat("x", 65536) + `"}`, 413, "PAYLOAD_TOO_LARGE", ""},
		{"POST", "", payload, 409, "CONFLICT", ""},
	} {
		e := request(tc.method, tc.path, tc.body, tc.status)["error"].(map[string]any)
		if e["code"] != tc.code || e["request_id"] != "contract-test" || e["message"] == nil {
			t.Fatal(e)
		}
		if tc.field != "" {
			details := e["details"].([]any)
			if len(details) != 1 || details[0].(map[string]any)["field"] != tc.field || details[0].(map[string]any)["message"] == nil {
				t.Fatal(e)
			}
		} else if _, ok := e["details"]; ok {
			t.Fatal(e)
		}
	}
	if request("DELETE", path, "", 200)["data"].(map[string]any)["message"] != "User deleted" {
		t.Fatal("missing delete confirmation")
	}
	if request("GET", path, "", 404)["error"].(map[string]any)["code"] != "NOT_FOUND" {
		t.Fatal("deleted user visible")
	}
	empty()
}
