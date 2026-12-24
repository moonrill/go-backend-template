package server

import (
	_ "embed"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moonrill/go-backend-template/docs"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/middleware"
	"github.com/moonrill/go-backend-template/internal/platform/observability"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
	swaggerFiles "github.com/swaggo/files"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

//go:embed swagger.html
var swaggerIndex []byte

// ReadDoc mutates its receiver. Render a private copy only once.
var swaggerJSON = sync.OnceValue(func() []byte {
	spec := *docs.SwaggerInfo
	return []byte(spec.ReadDoc())
})

func newHTTPServer(cfg config.Config, logger *slog.Logger, readinessChecks []observability.ReadinessCheck, register func(*gin.RouterGroup), limit gin.HandlerFunc, db *pgxpool.Pool) (*http.Server, error) {
	switch cfg.GinMode {
	case "release":
		gin.SetMode(gin.ReleaseMode)
	case "test":
		gin.SetMode(gin.TestMode)
	case "debug":
		gin.SetMode(gin.DebugMode)
	default:
		switch cfg.Environment {
		case "production":
			gin.SetMode(gin.ReleaseMode)
		case "test":
			gin.SetMode(gin.TestMode)
		default:
			gin.SetMode(gin.DebugMode)
		}
	}

	router := gin.New()
	router.HandleMethodNotAllowed = true
	router.NoRoute(func(c *gin.Context) { httpx.JSONError(c, http.StatusNotFound, "NOT_FOUND", "Route not found") })
	router.NoMethod(func(c *gin.Context) {
		httpx.JSONError(c, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
	})
	if err := router.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, fmt.Errorf("configure trusted proxies: %w", err)
	}

	if cfg.TracingEnabled {
		serviceName := cfg.Tracing.ServiceName
		if serviceName == "" {
			serviceName = cfg.Name
		}
		// Keep query values out of HTTP span attributes while preserving handler filters.
		router.Use(func(c *gin.Context) {
			c.Set("originalQuery", c.Request.URL.RawQuery)
			c.Request.URL.RawQuery = ""
		}, otelgin.Middleware(serviceName), func(c *gin.Context) {
			c.Request.URL.RawQuery = c.GetString("originalQuery")
		})
	}

	router.Use(
		middleware.RequestID(),
		middleware.SecurityHeaders(),
		middleware.AccessLog(logger),
		middleware.Recovery(logger),
		middleware.Boundary(cfg.Security),
	)

	if cfg.MetricsEnabled {
		promMiddleware, err := middleware.NewPrometheusMiddleware(nil)
		if err != nil {
			return nil, fmt.Errorf("configure prometheus middleware: %w", err)
		}
		router.Use(promMiddleware.Handler())
	}

	api := router.Group("/api")

	health := observability.NewHealthHandler(readinessChecks...)
	api.GET("/health/live", health.Live)
	api.GET("/health/ready", health.Ready)

	register(api.Group("", limit))
	ops := api.Group("")
	if cfg.Security.OpsToken != "" || cfg.Restricted() {
		ops.Use(middleware.Operations(cfg.Security.OpsToken))
	}
	expose := !cfg.Restricted() || cfg.Security.OpsToken != ""

	if cfg.MetricsEnabled && expose {
		ops.GET("/metrics", gin.WrapH(observability.MetricsHandler(db)))
	}

	if expose && !cfg.Security.DisableSwagger {
		ops.GET("/swagger", func(c *gin.Context) {
			c.Redirect(http.StatusMovedPermanently, "/api/swagger/index.html")
		})
		assets := http.StripPrefix("/api/swagger/", http.FileServer(swaggerFiles.HTTP))
		ops.GET("/swagger/*any", func(c *gin.Context) {
			switch c.Param("any") {
			case "/doc.json":
				c.Data(http.StatusOK, "application/json; charset=utf-8", swaggerJSON())
			case "/index.html":
				c.Data(http.StatusOK, "text/html; charset=utf-8", swaggerIndex)
			case "/swagger-ui.css", "/swagger-ui-bundle.js", "/swagger-ui-standalone-preset.js", "/favicon-32x32.png", "/favicon-16x16.png", "/swagger-ui.css.map", "/swagger-ui-bundle.js.map", "/swagger-ui-standalone-preset.js.map":
				assets.ServeHTTP(c.Writer, c.Request)
			default:
				c.Status(http.StatusNotFound)
			}
		})
	}

	return &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		ReadHeaderTimeout: 5 * time.Second,
	}, nil
}
