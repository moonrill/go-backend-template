package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/middleware"
	"github.com/moonrill/go-backend-template/internal/modules/auth"
	"github.com/moonrill/go-backend-template/internal/modules/files"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/platform/observability"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/redis"
	"github.com/moonrill/go-backend-template/internal/platform/storage/minio"
)

// Dependencies holds optional external resources wired into the HTTP server.
type Dependencies struct {
	DB     *pgxpool.Pool
	Mailer auth.Mailer
	Files  *files.Service
	Redis  *redis.Client
	MinIO  *minio.Client
}

// New borrows resources from the caller and wires enabled modules into the router.
func New(cfg config.Config, logger *slog.Logger, deps ...Dependencies) (*http.Server, error) {
	var dep Dependencies
	if len(deps) > 0 {
		dep = deps[0]
	}

	if err := cfg.ValidateSecurity(); err != nil {
		return nil, err
	}
	if err := cfg.ValidateFeatures(); err != nil {
		return nil, err
	}
	if cfg.Features.Files && dep.Files == nil {
		return nil, errors.New("files requires storage")
	}
	if cfg.Features.Email && dep.Mailer == nil {
		return nil, errors.New("email requires mailer")
	}
	if cfg.Security.Enabled && dep.DB == nil {
		return nil, errors.New("auth requires PostgreSQL pool")
	}
	if cfg.Security.Enabled && cfg.Security.Auth.Store == "redis" && dep.Redis == nil {
		return nil, errors.New("Redis sessions require Redis client")
	}
	if cfg.Security.RequestLimit == 0 {
		cfg.Security.RequestLimit = 300
	}
	if cfg.Security.LoginLimit == 0 {
		cfg.Security.LoginLimit = 10
	}
	limit := middleware.RateLimit(nil, cfg.Security.RequestLimit, cfg.Security.LoginLimit)
	if cfg.Security.RedisLimits {
		if dep.Redis == nil {
			return nil, errors.New("shared limits require Redis client")
		}
		limit = middleware.RateLimit(dep.Redis.RDB(), cfg.Security.RequestLimit, cfg.Security.LoginLimit)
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

	register := func(api *gin.RouterGroup) {
		if !cfg.Database.Enabled || dep.DB == nil {
			return
		}
		repo := users.NewRepository(dep.DB)
		if cfg.Security.Enabled {
			svc := users.NewServiceWithCredentials(repo, auth.HashInitialPassword)
			store := auth.NewRepository(dep.DB)
			if cfg.Security.Auth.Store == "redis" {
				store.UseRedis(dep.Redis.RDB())
			}
			a := auth.NewHandler(auth.ConfiguredService(store, svc, cfg.Security.Key, dep.Mailer, cfg.Security.Auth), cfg.Security.Cookies)
			if cfg.Features.Audit {
				api.Use(middleware.Audit(dep.DB, auth.CurrentUserID, logger))
			}
			a.RegisterRoutes(api)
			if cfg.Features.Files {
				files.NewHandler(dep.Files).RegisterRoutes(api.Group("", a.Require))
			}
			admin := users.NewHandler(svc, logger)
			if cfg.Features.Idempotency {
				admin.EnableIdempotency(auth.CurrentUserID, cfg.Security.Key)
			}
			admin.RegisterRoutes(api.Group("", a.Require, auth.Admin))
		} else if !cfg.Restricted() {
			users.NewHandler(users.NewService(repo), logger).RegisterRoutes(api)
		}
	}
	return newHTTPServer(cfg, logger, readinessChecks, register, limit, dep.DB)
}
