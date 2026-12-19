package server

import (
	_ "embed"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/moonrill/go-backend-template/docs"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/middleware"
	"github.com/moonrill/go-backend-template/internal/platform/observability"
	"github.com/moonrill/go-backend-template/internal/shared/httpx"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

//go:embed swagger.html
var swaggerIndex []byte

func newHTTPServer(cfg config.Config, logger *slog.Logger, readinessChecks []observability.ReadinessCheck, register func(*gin.RouterGroup), limit gin.HandlerFunc) (*http.Server, error) {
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
		metricsHandler, err := observability.NewMetricsHandler()
		if err != nil {
			return nil, err
		}
		ops.GET("/metrics", gin.WrapH(metricsHandler))
	}

	if expose && !cfg.Security.DisableSwagger {
		ops.GET("/swagger", func(c *gin.Context) {
			c.Redirect(http.StatusMovedPermanently, "/api/swagger/index.html")
		})
		assets := ginSwagger.WrapHandler(swaggerFiles.Handler)
		ops.GET("/swagger/*any", func(c *gin.Context) {
			if c.Param("any") == "/index.html" {
				c.Data(http.StatusOK, "text/html; charset=utf-8", swaggerIndex)
				return
			}
			assets(c)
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
