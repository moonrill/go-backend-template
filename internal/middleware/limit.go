package middleware

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type window struct {
	sync.Mutex
	minute int64
	counts map[string]int
}

var increment = redis.NewScript(`
local n=redis.call("INCR",KEYS[1])
if n==1 then redis.call("EXPIRE",KEYS[1],120) end
return n`)

func (w *window) take(ctx context.Context, client *redis.Client, key string, minute int64, limit int) (bool, error) {
	if client != nil {
		n, err := increment.Run(ctx, client, []string{"api:limit:" + strconv.FormatInt(minute, 10) + ":" + key}).Int()
		return n <= limit, err
	}
	w.Lock()
	defer w.Unlock()
	if w.counts == nil || minute > w.minute {
		w.minute = minute
		w.counts = make(map[string]int)
	}
	if w.counts[key] == 0 && len(w.counts) >= 100000 {
		return false, errors.New("limiter full")
	}
	w.counts[key]++
	return w.counts[key] <= limit, nil
}

func RateLimit(client *redis.Client, requests, auth int) gin.HandlerFunc {
	return rateLimit(client, requests, auth, time.Now)
}
func rateLimit(client *redis.Client, requests, auth int, clock func() time.Time) gin.HandlerFunc {
	var w window
	return func(c *gin.Context) {
		now := clock().Unix()
		check := func(kind string, limit int) bool {
			if limit <= 0 {
				return true
			}
			ok, err := w.take(c.Request.Context(), client, kind+c.ClientIP(), now/60, limit)
			if err != nil {
				reject(c, 503, "UNAVAILABLE")
				return false
			}
			if !ok {
				c.Header("Retry-After", strconv.FormatInt(60-now%60, 10))
				reject(c, 429, "RATE_LIMITED")
			}
			return ok
		}
		if !check("all:", requests) {
			return
		}
		if strings.HasPrefix(c.FullPath(), "/api/auth/") && c.Request.Method == "POST" {
			switch c.FullPath() {
			case "/api/auth/logout", "/api/auth/logout-all", "/api/auth/refresh":
			default:
				if !check("auth:", auth) {
					return
				}
			}
		}
		c.Next()
	}
}
