package server

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/platform/observability"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/redis"
	"github.com/moonrill/go-backend-template/internal/platform/storage/minio"
)

// Dependencies holds optional external resources wired into the HTTP server.
type Dependencies struct {
	DB    *pgxpool.Pool
	Redis *redis.Client
	MinIO *minio.Client
}

// New borrows resources from the caller and wires enabled modules into the router.
func New(cfg config.Config, logger *slog.Logger, deps ...Dependencies) (*http.Server, error) {
	var dep Dependencies
	if len(deps) > 0 {
		dep = deps[0]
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

	var handler *users.Handler
	if cfg.Database.Enabled && dep.DB != nil {
		repo := users.NewRepository(dep.DB)
		handler = users.NewHandler(users.NewService(repo), logger)
	}
	return newHTTPServer(cfg, logger, readinessChecks, handler)
}
