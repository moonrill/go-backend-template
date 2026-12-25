package middleware

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Audit records route patterns only. A failed insert must not trigger a client retry.
func Audit(db *pgxpool.Pool, actor func(*gin.Context) string, log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		path := c.FullPath()
		if !strings.HasPrefix(path, "/api/users") && !strings.HasPrefix(path, "/api/files") && !strings.HasPrefix(path, "/api/auth/logout") && !strings.HasPrefix(path, "/api/auth/sessions") && path != "/api/auth/change-password" {
			return
		}
		action := c.Request.Method + " " + path
		if c.GetBool("audit.role") {
			action += " role"
		}
		id := c.GetString("audit.target")
		if id == "" {
			id = c.Param("id")
		}
		if _, err := uuid.Parse(id); err != nil {
			id = ""
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), time.Second)
		defer cancel()
		_, err := db.Exec(ctx, "INSERT INTO audit_events(actor_id,action,target_id,status) VALUES(NULLIF($1,'')::uuid,$2,NULLIF($3,'')::uuid,$4)", actor(c), action, id, c.Writer.Status())
		if err != nil {
			log.Warn("audit write failed", "action", action)
		}
	}
}
