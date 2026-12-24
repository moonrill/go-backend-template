package middleware

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
)

var allowedHTTPMethods = map[string]struct{}{
	http.MethodGet:     {},
	http.MethodHead:    {},
	http.MethodPost:    {},
	http.MethodPut:     {},
	http.MethodPatch:   {},
	http.MethodDelete:  {},
	http.MethodConnect: {},
	http.MethodOptions: {},
	http.MethodTrace:   {},
}

// normalizeMethod maps incoming HTTP methods against a bounded allowlist.
// Any unrecognized or arbitrary method string is collapsed to "UNKNOWN" to prevent cardinality explosion.
func normalizeMethod(method string) string {
	upper := strings.ToUpper(method)
	if _, ok := allowedHTTPMethods[upper]; ok {
		return upper
	}
	return "UNKNOWN"
}

// PrometheusMiddleware holds prometheus metrics collectors for HTTP traffic.
type PrometheusMiddleware struct {
	requestCount    *prometheus.CounterVec
	requestDuration *prometheus.HistogramVec
}

// NewPrometheusMiddleware creates a new PrometheusMiddleware registered to reg.
// If the metrics are already registered (e.g. in test suites), it reuses existing collectors safely.
func NewPrometheusMiddleware(reg prometheus.Registerer) (*PrometheusMiddleware, error) {
	if reg == nil {
		reg = prometheus.DefaultRegisterer
	}

	requestCount := prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total number of HTTP requests processed.",
		},
		[]string{"method", "route", "status"},
	)

	requestDuration := prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency in seconds",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method", "route", "status"},
	)

	if errCount := reg.Register(requestCount); errCount != nil {
		var are prometheus.AlreadyRegisteredError
		if !errors.As(errCount, &are) {
			return nil, errCount
		}
		requestCount = are.ExistingCollector.(*prometheus.CounterVec)
	}

	if errDuration := reg.Register(requestDuration); errDuration != nil {
		var are prometheus.AlreadyRegisteredError
		if !errors.As(errDuration, &are) {
			return nil, errDuration
		}
		requestDuration = are.ExistingCollector.(*prometheus.HistogramVec)
	}

	return &PrometheusMiddleware{
		requestCount:    requestCount,
		requestDuration: requestDuration,
	}, nil
}

// Handler returns the Gin middleware handler.
func (m *PrometheusMiddleware) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Exclude /api/metrics from being counted
		if c.Request.URL.Path == "/api/metrics" {
			c.Next()
			return
		}

		start := time.Now()

		c.Next()

		duration := time.Since(start).Seconds()

		route := c.FullPath()
		if route == "" {
			route = "UNMATCHED"
		}

		statusStr := strconv.Itoa(c.Writer.Status())
		method := normalizeMethod(c.Request.Method)

		m.requestCount.WithLabelValues(
			method,
			route,
			statusStr,
		).Inc()

		m.requestDuration.WithLabelValues(
			method,
			route,
			statusStr,
		).Observe(duration)
	}
}
