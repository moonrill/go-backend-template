package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/moonrill/go-backend-template/docs"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/middleware"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/platform/observability"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/redis"
	"github.com/moonrill/go-backend-template/internal/platform/storage/minio"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

// Dependencies holds optional external resources wired into the HTTP server.
type Dependencies struct {
	DB    *pgxpool.Pool
	Redis *redis.Client
	MinIO *minio.Client
}

func New(cfg config.Config, logger *slog.Logger, deps ...Dependencies) (*http.Server, error) {
	var dep Dependencies
	if len(deps) > 0 {
		dep = deps[0]
	}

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

	var readinessChecks []observability.ReadinessCheck
	if cfg.Database.Enabled {
		readinessChecks = append(readinessChecks, observability.ReadinessCheck{
			Name:  "postgres",
			Check: postgres.HealthCheck(dep.DB, cfg.Database.ConnectTimeout),
		})
	}
	if cfg.Redis.Enabled {
		readinessChecks = append(readinessChecks, observability.ReadinessCheck{
			Name:  "redis",
			Check: redis.HealthCheck(dep.Redis, cfg.Redis.DialTimeout),
		})
	}
	if cfg.MinIO.Enabled {
		readinessChecks = append(readinessChecks, observability.ReadinessCheck{
			Name:  "minio",
			Check: minio.HealthCheck(dep.MinIO, cfg.MinIO.ConnectTimeout),
		})
	}

	api := router.Group("/api")

	health := observability.NewHealthHandler(readinessChecks...)
	api.GET("/health/live", health.Live)
	api.GET("/health/ready", health.Ready)

	if cfg.Database.Enabled && dep.DB != nil {
		usersRepo := users.NewRepository(dep.DB)
		usersService := users.NewService(usersRepo)
		usersHandler := users.NewHandler(usersService, logger)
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
