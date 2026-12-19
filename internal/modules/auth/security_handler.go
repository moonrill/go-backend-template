package auth

import (
	"github.com/gin-gonic/gin"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
	"strings"
)

type Authorization struct {
	URL      string `json:"authorization_url" validate:"required"`
	State    string `json:"state" validate:"required"`
	Verifier string `json:"verifier" validate:"required"`
}
type OAuthRequest struct {
	State    string `json:"state" validate:"required"`
	Verifier string `json:"verifier" validate:"required"`
	Code     string `json:"code" validate:"required"`
	TOTP     string `json:"totp_code,omitempty"`
}
type SetupRequest struct {
	Password string `json:"password" validate:"required"`
}
type CodeRequest struct {
	Code string `json:"totp_code" validate:"required"`
}
type Enrollment struct {
	URI string `json:"otpauth_uri" validate:"required"`
}
type EnrollmentResponse struct {
	Success bool       `json:"success" validate:"required"`
	Data    Enrollment `json:"data" validate:"required"`
}
type AuthorizationResponse struct {
	Success bool          `json:"success" validate:"required"`
	Data    Authorization `json:"data" validate:"required"`
}
type SessionResponse struct {
	Success bool      `json:"success" validate:"required"`
	Data    []Session `json:"data" validate:"required"`
}

func device(c *gin.Context) Device {
	agent := strings.ReplaceAll(c.Request.UserAgent(), "\x00", "")
	agent = strings.ToValidUTF8(agent, "")
	if len(agent) > 512 {
		agent = strings.ToValidUTF8(agent[:512], "")
	}
	return Device{IP: c.ClientIP(), Agent: agent}
}
func (h *Handler) extraRoutes(public, private *gin.RouterGroup) {
	private.GET("/sessions", h.getSessions)
	private.DELETE("/sessions/:id", h.deleteSessions)
	private.POST("/logout-others", h.postLogoutOthers)
	if h.svc.opt.TOTP {
		private.POST("/2fa/setup", h.postTOTPSetup)
		private.POST("/2fa/enable", h.postTOTPEnable)
		private.POST("/2fa/disable", h.postTOTPDisable)
	}
	if h.svc.opt.Google.ID != "" || h.svc.opt.GitHub.ID != "" {
		public.POST("/oauth/:provider/start", h.postOAuthStart)
		public.POST("/oauth/:provider/finish", h.postOAuthFinish)
		private.POST("/oauth/:provider/link/start", h.postOAuthLinkStart)
		private.POST("/oauth/:provider/link/finish", h.postOAuthLinkFinish)
	}
}
func (h *Handler) sessions(c *gin.Context, op string) {
	id := identity(c)
	target := c.Param("id")
	if op == "one" && !users.IsValidUUID(target) {
		fail(c, ErrInvalid)
		return
	}
	list, e := h.svc.repo.Sessions(c.Request.Context(), id, op, target)
	if e != nil {
		fail(c, e)
		return
	}
	if op == "list" {
		httpx.JSONSuccess(c, 200, list)
		return
	}
	if h.cookies && target == id.Session {
		h.setCookies(c, Tokens{})
	}
	httpx.JSONMessage(c, 200, "Sessions revoked")
}
func (h *Handler) factor(c *gin.Context, action string) {
	var input string
	if action == "setup" {
		var r SetupRequest
		if httpx.DecodeStrictJSON(c, &r) != nil {
			return
		}
		input = r.Password
	} else {
		var r CodeRequest
		if httpx.DecodeStrictJSON(c, &r) != nil {
			return
		}
		input = r.Code
	}
	uri, e := h.svc.repo.Factor(c.Request.Context(), identity(c), action, input)
	if e != nil {
		fail(c, e)
		return
	}
	if action == "setup" {
		httpx.JSONSuccess(c, 200, Enrollment{URI: uri})
		return
	}
	if h.cookies {
		h.setCookies(c, Tokens{})
	}
	httpx.JSONMessage(c, 200, "Two-factor settings updated. Sign in again.")
}
func (h *Handler) oauth(c *gin.Context, link, finish bool) {
	var id Identity
	if link {
		id = identity(c)
	}
	name := c.Param("provider")
	if !finish {
		data, e := h.svc.beginOAuth(c.Request.Context(), name, id)
		if e != nil {
			fail(c, e)
			return
		}
		httpx.JSONSuccess(c, 200, data)
		return
	}
	var r OAuthRequest
	if httpx.DecodeStrictJSON(c, &r) != nil {
		return
	}
	tokens, e := h.svc.finishOAuth(c.Request.Context(), name, id, r, device(c))
	if e != nil {
		fail(c, e)
		return
	}
	if link {
		httpx.JSONMessage(c, 200, "Provider linked")
		return
	}
	h.respond(c, tokens, nil)
}

// @Summary List active sessions
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} SessionResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/sessions [get]
func (h *Handler) getSessions(c *gin.Context) { h.sessions(c, "list") }

// @Summary Revoke your session by ID
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Param id path string true "Session UUID" format(uuid)
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Success 200 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/sessions/{id} [delete]
func (h *Handler) deleteSessions(c *gin.Context) { h.sessions(c, "one") }

// @Summary Revoke other sessions
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Success 200 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/logout-others [post]
func (h *Handler) postLogoutOthers(c *gin.Context) { h.sessions(c, "others") }

// @Summary Prepare TOTP enrollment using current password
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Description Requires AUTH_TOTP_ENABLED.
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Accept json
// @Param body body SetupRequest true "Request"
// @Success 200 {object} EnrollmentResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/2fa/setup [post]
func (h *Handler) postTOTPSetup(c *gin.Context) { h.factor(c, "setup") }

// @Summary Confirm enrollment and revoke sessions
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Description Requires AUTH_TOTP_ENABLED.
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Accept json
// @Param body body CodeRequest true "Request"
// @Success 200 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/2fa/enable [post]
func (h *Handler) postTOTPEnable(c *gin.Context) { h.factor(c, "enable") }

// @Summary Disable TOTP and revoke sessions
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Description Requires AUTH_TOTP_ENABLED.
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Accept json
// @Param body body CodeRequest true "Request"
// @Success 200 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/2fa/disable [post]
func (h *Handler) postTOTPDisable(c *gin.Context) { h.factor(c, "disable") }

// @Summary Start OAuth login with PKCE
// @Tags Auth
// @Produce json
// @Description Optional provider. Keep the verifier private and validate state before submitting the callback.
// @Param provider path string true "Provider" Enums(google, github)
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Success 200 {object} AuthorizationResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/oauth/{provider}/start [post]
func (h *Handler) postOAuthStart(c *gin.Context) { h.oauth(c, false, false) }

// @Summary Exchange an OAuth code for a session
// @Tags Auth
// @Produce json
// @Description Optional provider. Keep the verifier private and validate state before submitting the callback.
// @Param provider path string true "Provider" Enums(google, github)
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Accept json
// @Param body body OAuthRequest true "Request"
// @Success 200 {object} TokenResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/oauth/{provider}/finish [post]
func (h *Handler) postOAuthFinish(c *gin.Context) { h.oauth(c, false, true) }

// @Summary Start linking a provider
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Description Optional provider. Keep the verifier private and validate state before submitting the callback.
// @Param provider path string true "Provider" Enums(google, github)
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Success 200 {object} AuthorizationResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/oauth/{provider}/link/start [post]
func (h *Handler) postOAuthLinkStart(c *gin.Context) { h.oauth(c, true, false) }

// @Summary Link provider with matching verified email
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Description Optional provider. Keep the verifier private and validate state before submitting the callback.
// @Param provider path string true "Provider" Enums(google, github)
// @Param X-CSRF header string false "Send 1 with an allowed Origin for cookies."
// @Accept json
// @Param body body OAuthRequest true "Request"
// @Success 200 {object} httpx.MessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 413 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 500 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /auth/oauth/{provider}/link/finish [post]
func (h *Handler) postOAuthLinkFinish(c *gin.Context) { h.oauth(c, true, true) }
