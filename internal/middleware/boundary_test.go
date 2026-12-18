package middleware

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/redis/go-redis/v9"
)

func TestBoundary(t *testing.T) {
	r := gin.New()
	r.Use(Boundary(config.SecurityConfig{Origins: []string{"https://client.example"}, Cookies: true, QueryTimeout: time.Second}))
	r.POST("/api/auth/login", func(c *gin.Context) {
		if _, ok := c.Request.Context().Deadline(); !ok {
			t.Error("no deadline")
		}
		c.Status(204)
	})
	for _, tc := range []struct {
		origin, csrf string
		want         int
	}{
		{"https://client.example", "1", 204}, {"https://other.example", "1", 403}, {"https://client.example", "", 403}, {"", "1", 403},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/auth/login", nil)
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-CSRF", tc.csrf)
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatal(w.Code)
		}
		if tc.want == 204 && w.Header().Get("Access-Control-Allow-Origin") != tc.origin {
			t.Fatal("origin missing")
		}
	}
}

func TestLimits(t *testing.T) {
	for _, shared := range []bool{false, true} {
		var client *redis.Client
		if shared {
			db := miniredis.RunT(t)
			client = redis.NewClient(&redis.Options{Addr: db.Addr()})
			defer client.Close()
		}
		r := gin.New()
		r.Use(rateLimit(client, 3, 1, func() time.Time { return time.Unix(12345, 0) }))
		r.POST("/api/auth/login", func(c *gin.Context) { c.Status(204) })
		r.POST("/api/users", func(c *gin.Context) { c.Status(204) })
		check := func(path string, status int) {
			t.Helper()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
			if w.Code != status || status == 429 && w.Header().Get("Retry-After") == "" {
				t.Fatalf("%s got %d want %d", path, w.Code, status)
			}
		}
		check("/api/auth/login", 204)
		check("/api/auth/login", 429)
		check("/api/users", 204)
		check("/api/users", 429)
		if shared {
			client.Close()
			check("/api/users", 503)
		}
	}
}
