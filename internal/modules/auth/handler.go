package auth

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
)

const accessCookie = "__Host-access"
const refreshCookie = "__Host-refresh"
const identityKey = "auth.identity"

type Handler struct {
	svc     *Service
	cookies bool
}

func NewHandler(s *Service, cookies bool) *Handler { return &Handler{s, cookies} }
func fail(c *gin.Context, err error) {
	c.Abort()
	if users.WriteValidationError(c, err) {
		return
	}
	switch {
	case errors.Is(err, ErrProviderConflict):
		httpx.JSONError(c, 409, "CONFLICT", "Account already exists. Sign in first to link a provider.")
	case errors.Is(err, ErrSessionMissing):
		httpx.JSONError(c, 404, "NOT_FOUND", "Session not found")
	case errors.Is(err, ErrFactor):
		httpx.JSONError(c, 401, "TOTP_REQUIRED", "A valid authenticator code is required")
	case errors.Is(err, ErrStore):
		httpx.JSONError(c, 503, "UNAVAILABLE", "Session storage unavailable")
	case errors.Is(err, ErrUnauthorized):
		httpx.JSONError(c, 401, "UNAUTHORIZED", "Invalid credentials, token or session")
	case errors.Is(err, ErrForbidden):
		httpx.JSONError(c, 403, "FORBIDDEN", "Access denied")
	case errors.Is(err, users.ErrEmailConflict):
		httpx.JSONError(c, 409, "CONFLICT", "A user with this email already exists")
	case errors.Is(err, ErrInvalid), errors.Is(err, users.ErrInvalidInput):
		httpx.JSONError(c, 400, "VALIDATION_ERROR", "Request validation failed")
	case errors.Is(err, ErrUnavailable):
		httpx.JSONError(c, 503, "UNAVAILABLE", "Email delivery is disabled")
	default:
		httpx.JSONError(c, 500, "INTERNAL_ERROR", "An unexpected error occurred")
	}
}

func identity(c *gin.Context) Identity { return c.MustGet(identityKey).(Identity) }

// CurrentUserID returns an empty string outside an authenticated route.
func CurrentUserID(c *gin.Context) string {
	v, _ := c.Get(identityKey)
	id, _ := v.(Identity)
	return id.ID
}

func (h *Handler) Require(c *gin.Context) {
	var raw string
	if h.cookies {
		raw, _ = c.Cookie(accessCookie)
	} else {
		var ok bool
		raw, ok = strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok {
			fail(c, ErrUnauthorized)
			return
		}
	}
	id, err := h.svc.authenticate(c.Request.Context(), raw, c.Request.Method == "GET" && c.FullPath() == "/api/auth/me")
	if err != nil {
		fail(c, err)
		return
	}
	c.Set(identityKey, id)
	c.Next()
}

func Admin(c *gin.Context) {
	if identity(c).Role != "admin" {
		fail(c, ErrForbidden)
		return
	}
	c.Next()
}

func (h *Handler) RegisterRoutes(api *gin.RouterGroup) {
	g := api.Group("/auth", func(c *gin.Context) { c.Header("Cache-Control", "no-store") })
	g.POST("/register", h.register)
	g.POST("/login", h.login)
	g.POST("/refresh", h.refresh)
	g.POST("/forgot-password", h.forgot)
	g.POST("/reset-password", h.reset)
	g.POST("/request-verification", h.requestVerification)
	g.POST("/verify-email", h.verify)
	private := g.Group("", h.Require)
	h.extraRoutes(g, private)
	private.GET("/me", h.me)
	private.PATCH("/me", h.update)
	private.POST("/change-password", h.change)
	private.POST("/logout", h.logout)
	private.POST("/logout-all", h.logoutAll)
}

func (h *Handler) setCookies(c *gin.Context, t Tokens) {
	c.SetSameSite(http.SameSiteStrictMode)
	access, refresh := t.ExpiresIn, t.RefreshSeconds
	if t.Access == "" {
		access, refresh = -1, -1
	}
	c.SetCookie(accessCookie, t.Access, access, "/", "", true, true)
	c.SetCookie(refreshCookie, t.Refresh, refresh, "/", "", true, true)
}

func (h *Handler) respond(c *gin.Context, t Tokens, err error) {
	if err != nil {
		fail(c, err)
		return
	}
	if h.cookies {
		h.setCookies(c, t)
		httpx.JSONSuccess(c, 200, Tokens{ExpiresIn: t.ExpiresIn})
		return
	}
	httpx.JSONSuccess(c, 200, t)
}

// @Summary [Public] Register an active user
// @Description Only email, full_name and password (12-72 bytes) are accepted. Role and is_active cannot be supplied.
// @Tags Auth
// @Produce json
// @Accept json
// @Param body body RegisterRequest true "JSON request"
// @Success 201 {object} users.UserSuccessResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/register [post]
func (h *Handler) register(c *gin.Context) {
	var r RegisterRequest
	if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	user, err := h.svc.Register(c.Request.Context(), r.Email, r.FullName, r.Password)
	if err != nil {
		fail(c, err)
		return
	}
	httpx.JSONSuccess(c, 201, users.NewUserResponse(user))
}

// @Summary Sign in
// @Description Bearer mode returns tokens. Cookie mode sets Secure HttpOnly __Host-access and __Host-refresh cookies and returns only expires_in in data.
// @Tags Auth
// @Produce json
// @Accept json
// @Param body body LoginRequest true "JSON request"
// @Success 200 {object} TokenResponse "Bearer mode includes both tokens. Cookie mode returns only expires_in."
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/login [post]
func (h *Handler) login(c *gin.Context) {
	var r LoginRequest
	if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	t, err := h.svc.Login(c.Request.Context(), r.Email, r.Password, r.Code, device(c))
	h.respond(c, t, err)
}

// @Summary Rotate the refresh token
// @Description Send refresh_token in JSON in bearer mode. In cookie mode the browser sends __Host-refresh and no JSON body is needed.
// @Tags Auth
// @Produce json
// @Accept json
// @Param body body RefreshRequest false "JSON request"
// @Success 200 {object} TokenResponse "Bearer mode includes both tokens. Cookie mode returns only expires_in."
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/refresh [post]
func (h *Handler) refresh(c *gin.Context) {
	var r RefreshRequest
	if h.cookies {
		r.Refresh, _ = c.Cookie(refreshCookie)
	} else if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	t, err := h.svc.Refresh(c.Request.Context(), r.Refresh)
	h.respond(c, t, err)
}

// @Summary [Self] Read own profile
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} users.UserSuccessResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/me [get]
func (h *Handler) me(c *gin.Context) {
	u, err := h.svc.Profile(c.Request.Context(), identity(c))
	if err != nil {
		fail(c, err)
		return
	}
	httpx.JSONSuccess(c, 200, users.NewUserResponse(u))
}

// @Summary [Self] Update own name as a user or admin
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param body body ProfileRequest true "JSON request"
// @Success 200 {object} users.UserSuccessResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/me [patch]
func (h *Handler) update(c *gin.Context) {
	var r ProfileRequest
	if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	u, err := h.svc.UpdateProfile(c.Request.Context(), identity(c), r.FullName)
	if err != nil {
		fail(c, err)
		return
	}
	httpx.JSONSuccess(c, 200, users.NewUserResponse(u))
}

// @Summary Revoke this session
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} httpx.MessageResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/logout [post]
func (h *Handler) logout(c *gin.Context) { h.end(c, false) }

// @Summary Revoke all sessions
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} httpx.MessageResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/logout-all [post]
func (h *Handler) logoutAll(c *gin.Context) { h.end(c, true) }
func (h *Handler) end(c *gin.Context, all bool) {
	if err := h.svc.Logout(c.Request.Context(), identity(c), all); err != nil {
		fail(c, err)
		return
	}
	if h.cookies {
		h.setCookies(c, Tokens{})
	}
	httpx.JSONMessage(c, 200, "Logged out")
}

// @Summary Change password and revoke all sessions
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param body body ChangeRequest true "JSON request"
// @Success 200 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/change-password [post]
func (h *Handler) change(c *gin.Context) {
	var r ChangeRequest
	if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	if err := h.svc.ChangePassword(c.Request.Context(), identity(c), r.Current, r.Password); err != nil {
		fail(c, err)
		return
	}
	if h.cookies {
		h.setCookies(c, Tokens{})
	}
	httpx.JSONMessage(c, 200, "Password changed")
}

// @Summary Request a password reset
// @Tags Auth
// @Produce json
// @Accept json
// @Param body body EmailRequest true "JSON request"
// @Success 202 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/forgot-password [post]
func (h *Handler) forgot(c *gin.Context) { h.requestAction(c, "reset") }

// @Summary Request email verification
// @Tags Auth
// @Produce json
// @Accept json
// @Param body body EmailRequest true "JSON request"
// @Success 202 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/request-verification [post]
func (h *Handler) requestVerification(c *gin.Context) { h.requestAction(c, "verify") }
func (h *Handler) requestAction(c *gin.Context, purpose string) {
	var r EmailRequest
	if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	if err := h.svc.RequestAction(c.Request.Context(), r.Email, purpose); err != nil {
		fail(c, err)
		return
	}
	httpx.JSONMessage(c, 202, "Request accepted")
}

// @Summary Set password with a one-time token
// @Tags Auth
// @Produce json
// @Accept json
// @Param body body ResetRequest true "JSON request"
// @Success 200 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/reset-password [post]
func (h *Handler) reset(c *gin.Context) {
	var r ResetRequest
	if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	if err := h.svc.Confirm(c.Request.Context(), "reset", r.Token, r.Password); err != nil {
		fail(c, err)
		return
	}
	httpx.JSONMessage(c, 200, "Password reset")
}

// @Summary Verify an email address
// @Tags Auth
// @Produce json
// @Accept json
// @Param body body VerifyRequest true "JSON request"
// @Success 200 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Param X-CSRF header string false "Cookie mode only. Send 1 from an allowed Origin."
// @Router /auth/verify-email [post]
func (h *Handler) verify(c *gin.Context) {
	var r VerifyRequest
	if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	if err := h.svc.Confirm(c.Request.Context(), "verify", r.Token, ""); err != nil {
		fail(c, err)
		return
	}
	httpx.JSONMessage(c, 200, "Email verified")
}
