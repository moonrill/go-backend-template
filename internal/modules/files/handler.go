package files

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/moonrill/go-backend-template/internal/modules/auth"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
)

type UploadResponse struct {
	Success bool `json:"success" example:"true"`
	Data    File `json:"data"`
}

type Download struct {
	URL       string `json:"url"`
	ExpiresIn int    `json:"expires_in" example:"300"`
}

type DownloadResponse struct {
	Success bool     `json:"success" example:"true"`
	Data    Download `json:"data"`
}

type Handler struct{ s *Service }

func NewHandler(s *Service) *Handler { return &Handler{s} }

func (h *Handler) RegisterRoutes(g *gin.RouterGroup) {
	g.POST("/files", h.upload)
	g.GET("/files/:id", h.download)
	g.DELETE("/files/:id", h.delete)
}

func fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, invalid):
		httpx.JSONError(c, 400, "VALIDATION_ERROR", "Expected a JPEG or PNG up to 5 MiB and 8 megapixels")
	case errors.Is(err, missing):
		httpx.JSONError(c, 404, "NOT_FOUND", "File not found")
	default:
		httpx.JSONError(c, 503, "UNAVAILABLE", "File service unavailable")
	}
}

// @Summary Upload a private JPEG or PNG (optional)
// @Tags Files
// @Security BearerAuth
// @Accept mpfd
// @Produce json
// @Param file formData file true "Image up to 5 MiB"
// @Param X-CSRF header string false "Cookie mode only"
// @Success 201 {object} UploadResponse
// @Failure 400,401,403,429,503 {object} httpx.ErrorResponse
// @Router /files [post]
func (h *Handler) upload(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes+(64<<10))
	reader, err := c.Request.MultipartReader()
	if err != nil {
		fail(c, invalid)
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		fail(c, invalid)
		return
	}
	file, err := h.s.upload(c.Request.Context(), auth.CurrentUserID(c), part)
	if err != nil {
		fail(c, err)
		return
	}
	c.Set("audit.target", file.ID)
	httpx.JSONSuccess(c, 201, file)
}

func (h *Handler) authorize(c *gin.Context, deleting bool) bool {
	id := c.Param("id")
	if id != strings.ToLower(id) || !users.IsValidUUID(id) {
		fail(c, missing)
		return false
	}
	ok, err := h.s.repo.owned(c.Request.Context(), auth.CurrentUserID(c), id, deleting)
	if err != nil {
		fail(c, err)
		return false
	}
	if !ok {
		fail(c, missing)
		return false
	}
	return true
}

// @Summary Get a five-minute private download URL (optional)
// @Tags Files
// @Security BearerAuth
// @Param id path string true "File ID"
// @Success 200 {object} DownloadResponse
// @Failure 401,404,429,503 {object} httpx.ErrorResponse
// @Router /files/{id} [get]
func (h *Handler) download(c *gin.Context) {
	if !h.authorize(c, false) {
		return
	}
	url, err := h.s.storage.PresignedGetURL(c.Request.Context(), "files/"+c.Param("id"), 5*time.Minute)
	if err != nil {
		fail(c, err)
		return
	}
	httpx.JSONSuccess(c, 200, Download{URL: url, ExpiresIn: 300})
}

// @Summary Delete an owned file (optional)
// @Tags Files
// @Security BearerAuth
// @Param id path string true "File ID"
// @Param X-CSRF header string false "Cookie mode only"
// @Success 200 {object} httpx.MessageResponse
// @Failure 401,403,404,429,503 {object} httpx.ErrorResponse
// @Router /files/{id} [delete]
func (h *Handler) delete(c *gin.Context) {
	if !h.authorize(c, true) {
		return
	}
	if err := h.s.remove(c.Request.Context(), c.Param("id")); err != nil {
		fail(c, err)
		return
	}
	httpx.JSONMessage(c, 200, "File deleted")
}
