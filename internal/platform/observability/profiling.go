package observability

import (
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"time"
)

const profileAddress = "127.0.0.1:6060"

// StartProfiler binds synchronously so startup fails if the port is in use.
// The caller owns the returned server and closes it on shutdown.
func StartProfiler(logger *slog.Logger) (*http.Server, error) {
	ln, err := net.Listen("tcp4", profileAddress)
	if err != nil {
		return nil, err
	}
	profiler := &http.Server{Handler: profileRoutes(), ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 30 * time.Second}
	go func() {
		if err := profiler.Serve(ln); err != nil && err != http.ErrServerClosed {
			logger.Warn("profiling stopped", "error", err)
		}
	}()
	return profiler, nil
}

// Keep diagnostics off the application router. Reject browser cross-origin requests
// and hostnames resolving to loopback through DNS rebinding.
func profileRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.Handle("GET /debug/pprof/heap", pprof.Handler("heap"))
	mux.Handle("GET /debug/pprof/goroutine", pprof.Handler("goroutine"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != profileAddress || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
