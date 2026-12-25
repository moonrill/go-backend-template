package middleware

import (
	"context"
	"crypto/subtle"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
)

func Boundary(s config.SecurityConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		c.Writer.Header().Add("Vary", "Origin")
		if origin != "" {
			if !slices.Contains(s.Origins, origin) && origin != "https://"+c.Request.Host && !(c.Request.TLS == nil && origin == "http://"+c.Request.Host) {
				reject(c, 403, "FORBIDDEN")
				return
			}
			if slices.Contains(s.Origins, origin) {
				c.Header("Access-Control-Allow-Origin", origin)
				if s.Cookies {
					c.Header("Access-Control-Allow-Credentials", "true")
				}
				c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CSRF, X-Request-ID, Idempotency-Key")
				c.Header("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			}
		}
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		if s.Cookies && c.Request.Method != "GET" && (!slices.Contains(s.Origins, origin) || c.GetHeader("X-CSRF") != "1") {
			reject(c, 403, "FORBIDDEN")
			return
		}
		timeout := s.QueryTimeout
		if timeout <= 0 {
			timeout = 8 * time.Second
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func reject(c *gin.Context, status int, code string) {
	c.Abort()
	httpx.JSONError(c, status, code, "Request rejected")
}

func Operations(secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok || secret == "" || subtle.ConstantTimeCompare([]byte(token), []byte(secret)) != 1 {
			reject(c, 401, "UNAUTHORIZED")
			return
		}
		c.Next()
	}
}
