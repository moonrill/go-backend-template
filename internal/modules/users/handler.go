package users

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
)

type Handler struct {
	service *Service
	logger  *slog.Logger
	actor   func(*gin.Context) string
	secret  []byte
}

func NewHandler(service *Service, logger *slog.Logger) *Handler {
	return &Handler{
		service: service,
		logger:  logger,
	}
}

func (h *Handler) EnableIdempotency(actor func(*gin.Context) string, secret string) {
	h.actor = actor
	h.secret = []byte(secret)
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	usersGroup := rg.Group("/users")
	usersGroup.GET("", h.List)
	usersGroup.GET("/:id", h.GetByID)
	usersGroup.POST("", h.Create)
	usersGroup.PATCH("/:id", h.Update)
	usersGroup.DELETE("/:id", h.Delete)
}

// List godoc
// @Summary [Admin] List users
// @Description Retrieves a paginated list of users with optional filtering, searching, and sorting.
// @Tags Users
// @Failure 503 {object} httpx.ErrorResponse "Rate limit service unavailable"
// @Security BearerAuth
// @Failure 401 {object} httpx.ErrorResponse "Authentication required"
// @Failure 403 {object} httpx.ErrorResponse "Admin required"
// @Failure 429 {object} httpx.ErrorResponse "Rate limited"
// @Produce json
// @Param page query int false "Page number" default(1) minimum(1)
// @Param page_size query int false "Page size" default(20) minimum(1) maximum(100)
// @Param include_total query bool false "Include exact totals (default true for numbered pages, false for cursors)"
// @Param cursor query string false "Use start or next_cursor, without page, filters or custom ordering"
// @Param role query string false "Filter by user role" Enums(admin, user)
// @Param is_active query bool false "Filter by active status"
// @Param search query string false "Search query matching full name or email (max 100 characters)" maxlength(100)
// @Param sort_by query string false "Field to sort by" Enums(created_at, full_name, email) default(created_at)
// @Param sort_order query string false "Sort order direction" Enums(asc, desc) default(desc)
// @Success 200 {object} UserListResponse "Paginated list of users"
// @Failure 400 {object} httpx.ErrorResponse "Invalid query parameters"
// @Failure 500 {object} httpx.ErrorResponse "Internal server error"
// @Router /users [get]
func (h *Handler) List(c *gin.Context) {
	filter, err := ParseListUsersFilter(
		c.Query("page"),
		c.Query("page_size"),
		c.Query("role"),
		c.Query("is_active"),
		c.Query("search"),
		c.Query("sort_by"),
		c.Query("sort_order"),
	)
	if err != nil {
		h.writeError(c, err)
		return
	}

	if err := pagination(c, &filter); err != nil {
		h.writeError(c, err)
		return
	}
	items, meta, err := h.service.List(c.Request.Context(), filter)
	if err != nil {
		h.writeError(c, err)
		return
	}
	data := make([]UserResponse, len(items))
	for i, item := range items {
		data[i] = NewUserResponse(item)
	}
	out := httpx.PageMeta{PageSize: meta.PageSize, NextCursor: meta.NextCursor}
	if !filter.Cursor {
		out.Page = meta.Page
	}
	if !filter.SkipTotal {
		out.TotalItems = &meta.TotalItems
		out.TotalPages = &meta.TotalPages
	}
	httpx.JSONPaginated(c, http.StatusOK, data, out)
}

// GetByID godoc
// @Summary [Admin] Get user by ID
// @Description Fetches a single user record by its canonical UUID.
// @Tags Users
// @Failure 503 {object} httpx.ErrorResponse "Rate limit service unavailable"
// @Security BearerAuth
// @Failure 401 {object} httpx.ErrorResponse "Authentication required"
// @Failure 403 {object} httpx.ErrorResponse "Admin required"
// @Failure 429 {object} httpx.ErrorResponse "Rate limited"
// @Produce json
// @Param id path string true "User UUID" format(uuid)
// @Success 200 {object} UserSuccessResponse "User details"
// @Failure 400 {object} httpx.ErrorResponse "Invalid UUID format"
// @Failure 404 {object} httpx.ErrorResponse "User not found"
// @Failure 500 {object} httpx.ErrorResponse "Internal server error"
// @Router /users/{id} [get]
func (h *Handler) GetByID(c *gin.Context) {
	user, err := h.service.GetByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.writeError(c, err)
		return
	}
	httpx.JSONSuccess(c, http.StatusOK, NewUserResponse(user))
}

// Create godoc
// @Summary [Admin] Create a user
// @Description Admin only with authentication enabled. Optional password (12-72 bytes) enables immediate login for active accounts. Omit for reset-based enrollment.
// @Tags Users
// @Failure 503 {object} httpx.ErrorResponse "Rate limit service unavailable"
// @Security BearerAuth
// @Failure 401 {object} httpx.ErrorResponse "Authentication required"
// @Failure 403 {object} httpx.ErrorResponse "Admin required"
// @Failure 429 {object} httpx.ErrorResponse "Rate limited"
// @Accept json
// @Produce json
// @Param Idempotency-Key header string false "Optional admin create key, scoped to the actor for 24 hours when enabled"
// @Param user body CreateUserRequest true "User creation payload"
// @Success 201 {object} UserSuccessResponse "User created successfully"
// @Failure 400 {object} httpx.ErrorResponse "Validation failure or invalid JSON"
// @Failure 409 {object} httpx.ErrorResponse "Email already exists or idempotency key conflicts"
// @Failure 413 {object} httpx.ErrorResponse "Request body exceeds maximum allowed size"
// @Failure 500 {object} httpx.ErrorResponse "Internal server error"
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /users [post]
func (h *Handler) Create(c *gin.Context) {
	var req CreateUserRequest
	if err := httpx.DecodeStrictJSON(c, &req); err != nil {
		return
	}

	var key *creationKey
	if values := c.Request.Header.Values("Idempotency-Key"); len(values) > 0 {
		if h.actor == nil || len(values) != 1 || len(values[0]) < 1 || len(values[0]) > 128 || strings.IndexFunc(values[0], func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			httpx.JSONError(c, 400, "VALIDATION_ERROR", "Idempotency key invalid or feature disabled")
			return
		}
		body, err := json.Marshal(req)
		if err != nil {
			h.writeError(c, err)
			return
		}
		mac := hmac.New(sha256.New, h.secret)
		mac.Write([]byte("users.create\x00" + h.actor(c) + "\x00" + values[0] + "\x00"))
		mac.Write(body)
		key = &creationKey{actor: h.actor(c), hash: sha256.Sum256([]byte(values[0])), fingerprint: mac.Sum(nil)}
	}
	user, err := h.service.create(c.Request.Context(), CreateInput(req), key)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.Set("audit.target", user.ID)
	httpx.JSONSuccess(c, http.StatusCreated, NewUserResponse(user))
}

// Update godoc
// @Summary [Admin] Update a user
// @Description Partially updates an existing user record. At least one non-null field is required. Changing email clears verification and revokes sessions. Password changes use the auth endpoints.
// @Tags Users
// @Failure 503 {object} httpx.ErrorResponse "Rate limit service unavailable"
// @Security BearerAuth
// @Failure 401 {object} httpx.ErrorResponse "Authentication required"
// @Failure 403 {object} httpx.ErrorResponse "Admin required"
// @Failure 429 {object} httpx.ErrorResponse "Rate limited"
// @Accept json
// @Produce json
// @Param id path string true "User UUID" format(uuid)
// @Param user body UpdateUserRequest true "Fields to update"
// @Success 200 {object} UserSuccessResponse "User updated successfully"
// @Failure 400 {object} httpx.ErrorResponse "Validation failure or invalid JSON"
// @Failure 404 {object} httpx.ErrorResponse "User not found"
// @Failure 409 {object} httpx.ErrorResponse "Email address already exists"
// @Failure 413 {object} httpx.ErrorResponse "Request body exceeds maximum allowed size"
// @Failure 500 {object} httpx.ErrorResponse "Internal server error"
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /users/{id} [patch]
func (h *Handler) Update(c *gin.Context) {
	var req UpdateUserRequest
	if err := httpx.DecodeStrictJSON(c, &req); err != nil {
		return
	}

	if req.Role != nil {
		c.Set("audit.role", true)
	}
	user, err := h.service.Update(c.Request.Context(), c.Param("id"), UpdateInput(req))
	if err != nil {
		h.writeError(c, err)
		return
	}
	httpx.JSONSuccess(c, http.StatusOK, NewUserResponse(user))
}

// Delete godoc
// @Summary [Admin] Delete a user
// @Description Soft-deletes a user by UUID and revokes sessions.
// @Tags Users
// @Failure 503 {object} httpx.ErrorResponse "Rate limit service unavailable"
// @Security BearerAuth
// @Failure 401 {object} httpx.ErrorResponse "Authentication required"
// @Failure 403 {object} httpx.ErrorResponse "Admin required"
// @Failure 429 {object} httpx.ErrorResponse "Rate limited"
// @Produce json
// @Param id path string true "User UUID" format(uuid)
// @Success 200 {object} httpx.MessageResponse "User deleted successfully"
// @Failure 400 {object} httpx.ErrorResponse "Invalid UUID format"
// @Failure 404 {object} httpx.ErrorResponse "User not found"
// @Failure 500 {object} httpx.ErrorResponse "Internal server error"
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /users/{id} [delete]
func (h *Handler) Delete(c *gin.Context) {
	if err := h.service.Delete(c.Request.Context(), c.Param("id")); err != nil {
		h.writeError(c, err)
		return
	}
	httpx.JSONMessage(c, http.StatusOK, "User deleted")
}

func (h *Handler) writeError(c *gin.Context, err error) {
	if WriteValidationError(c, err) {
		return
	}
	switch {
	case errors.Is(err, ErrUserNotFound):
		httpx.JSONError(c, http.StatusNotFound, "NOT_FOUND", "User not found")
	case errors.Is(err, ErrKeyConflict):
		httpx.JSONError(c, 409, "IDEMPOTENCY_CONFLICT", "Key already used with different input")
	case errors.Is(err, ErrEmailConflict):
		httpx.JSONError(c, http.StatusConflict, "CONFLICT", "A user with this email already exists")
	default:
		if h.logger != nil {
			h.logger.Error("users handler error",
				"request_id", c.GetString("request_id"),
				"method", c.Request.Method,
				"path", c.Request.URL.Path,
				"error", err,
			)
		}
		httpx.JSONError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected error occurred")
	}
}

// WriteValidationError writes field errors shared by registration and user management.
func WriteValidationError(c *gin.Context, err error) bool {
	var valErr *ValidationError
	if !errors.As(err, &valErr) {
		return false
	}
	details := make([]httpx.FieldError, len(valErr.Fields))
	for i, f := range valErr.Fields {
		details[i] = httpx.FieldError(f)
	}
	httpx.JSONError(c, http.StatusBadRequest, "VALIDATION_ERROR", "Request validation failed", details...)
	return true
}

func pagination(c *gin.Context, f *ListUsersFilter) error {
	invalid := func(field, msg string) error {
		return &ValidationError{Fields: []FieldError{{Field: field, Message: msg}}}
	}
	raw, cursor := c.GetQuery("cursor")
	total, explicit := c.GetQuery("include_total")
	if explicit && total != "true" && total != "false" {
		return invalid("include_total", "expected true or false")
	}
	f.SkipTotal = total == "false" || cursor
	if !cursor {
		return nil
	}
	if _, page := c.GetQuery("page"); page || total == "true" || f.Role != nil || f.IsActive != nil || f.Search != nil || f.SortBy != "created_at" || f.SortOrder != "desc" {
		return invalid("cursor", "requires default ordering, no filters, no page and no totals")
	}
	f.Cursor = true
	if raw == "start" {
		return nil
	}
	if len(raw) <= 100 {
		data, err := base64.RawURLEncoding.Strict().DecodeString(raw)
		stamp, id, ok := strings.Cut(string(data), "|")
		if err == nil && ok && IsValidUUID(id) {
			at, e := time.Parse(time.RFC3339Nano, stamp)
			if e == nil && at.Year() > 0 && at.Nanosecond()%1000 == 0 {
				f.AfterTime = at
				f.AfterID = id
				return nil
			}
		}
	}
	return invalid("cursor", "expected start or a valid next_cursor")
}
