package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/moonrill/go-backend-template/docs"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/middleware"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/platform/observability"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

func newHTTPServer(cfg config.Config, logger *slog.Logger, readinessChecks []observability.ReadinessCheck, usersHandler *users.Handler) (*http.Server, error) {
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
	if err := router.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, fmt.Errorf("configure trusted proxies: %w", err)
	}

	if cfg.TracingEnabled {
		serviceName := cfg.Tracing.ServiceName
		if serviceName == "" {
			serviceName = cfg.Name
		}
		router.Use(otelgin.Middleware(serviceName))
	}

	router.Use(
		middleware.RequestID(),
		middleware.SecurityHeaders(),
		middleware.AccessLog(logger),
		middleware.Recovery(logger),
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

	if usersHandler != nil {
		usersHandler.RegisterRoutes(api)
	}

	if cfg.MetricsEnabled {
		metricsHandler, err := observability.NewMetricsHandler()
		if err != nil {
			return nil, err
		}
		router.GET("/api/metrics", gin.WrapH(metricsHandler))
	}

	router.GET("/api/swagger", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/api/swagger/index.html")
	})
	router.GET("/api/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	return &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		ReadHeaderTimeout: 5 * time.Second,
	}, nil
}
