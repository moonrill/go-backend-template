package middleware

import (
	"io"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
)

func Recovery(logger *slog.Logger) gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, recovered any) {
		reqID := c.GetString("request_id")
		logger.Error("panic recovered",
			"request_id", reqID,
			"method", c.Request.Method,
			"path", c.FullPath(),
			"panic", "redacted",
		)
		c.Abort()
		if !c.Writer.Written() {
			httpx.JSONError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected error occurred")
		}
	})
}
