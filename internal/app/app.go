// Package app owns the lifetime of the API and its optional resources.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/auth"
	"github.com/moonrill/go-backend-template/internal/modules/files"
	"github.com/moonrill/go-backend-template/internal/otel"
	"github.com/moonrill/go-backend-template/internal/platform/mailer"
	"github.com/moonrill/go-backend-template/internal/platform/observability"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/redis"
	"github.com/moonrill/go-backend-template/internal/platform/storage/minio"
	"github.com/moonrill/go-backend-template/internal/server"
)

// Run closes resources in reverse order, including on partial startup failure.
func Run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if cfg.ProfilingEnabled {
		if cfg.Restricted() {
			return errors.New("profiling is limited to development and test")
		}
		profiler, err := observability.StartProfiler(logger)
		if err != nil {
			return fmt.Errorf("profiling listener unavailable: %w", err)
		}
		defer profiler.Close()
	}

	otelShutdown, err := otel.Init(ctx, time.Local)
	if err != nil {
		return fmt.Errorf("tracing initialization failed: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := otelShutdown(shutdownCtx); err != nil {
			logger.Warn("tracing shutdown failed", "error", err)
		}
	}()

	var deps server.Dependencies
	if cfg.Database.Enabled {
		var tracers []pgx.QueryTracer
		if cfg.MetricsEnabled {
			tracers = append(tracers, observability.QueryTracer{})
		}
		dbPool, err := postgres.NewPool(ctx, cfg.Database, tracers...)
		if err != nil {
			return fmt.Errorf("database initialization failed: %w", err)
		}
		defer func() {
			dbPool.Close()
			logger.Info("database connection pool closed")
		}()
		if cfg.Security.Enabled || !cfg.Restricted() {
			check, cancel := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
			query := "SELECT email_verified_at FROM users LIMIT 0"
			if cfg.Security.Enabled {
				query = "SELECT users.email_verified_at,users.auth_version,auth_sessions.user_agent FROM users,auth_credentials,auth_sessions,auth_actions,auth_accounts,auth_factors,auth_flows LIMIT 0"
			}
			_, err = dbPool.Exec(check, query)
			var rolesReady bool
			if err == nil {
				err = dbPool.QueryRow(check, `SELECT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'users'::regclass AND conname = 'users_role_admin_user_check' AND convalidated)`).Scan(&rolesReady)
			}
			cancel()
			if err != nil || !rolesReady {
				return errors.New("users or auth schema unavailable, check the migration baseline in docs/development.md#database before startup")
			}
		}
		deps.DB = dbPool
		logger.Info("database connection pool initialized", "max_conns", cfg.Database.MaxConns)
	}

	if cfg.Redis.Enabled {
		redisClient, err := redis.New(ctx, cfg.Redis)
		if err != nil {
			return fmt.Errorf("redis initialization failed: %w", err)
		}
		defer func() {
			if err := redisClient.Close(); err != nil {
				logger.Warn("redis close failed", "error", err)
			} else {
				logger.Info("redis client closed")
			}
		}()
		deps.Redis = redisClient
		logger.Info("redis client initialized", "db", cfg.Redis.DB, "pool_size", cfg.Redis.PoolSize)
	}

	if cfg.MinIO.Enabled {
		minioClient, err := minio.New(ctx, cfg.MinIO)
		if err != nil {
			return fmt.Errorf("minio initialization failed: %w", err)
		}
		defer func() {
			if err := minioClient.Close(); err != nil {
				logger.Warn("minio close failed", "error", err)
			} else {
				logger.Info("minio client closed")
			}
		}()
		deps.MinIO = minioClient
		logger.Info("minio client initialized", "endpoint", cfg.MinIO.Endpoint, "bucket", cfg.MinIO.Bucket, "use_ssl", cfg.MinIO.UseSSL)
	}

	f := cfg.Features
	if err := cfg.ValidateFeatures(); err != nil {
		return err
	}
	for table, enabled := range map[string]bool{"files": f.Files, "audit_events": f.Audit, "request_keys": f.Idempotency, "email_jobs": f.Queue} {
		if enabled {
			check, cancel := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
			var ok bool
			err := deps.DB.QueryRow(check, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&ok)
			cancel()
			if err != nil || !ok {
				return fmt.Errorf("%s unavailable, check migration 000003", table)
			}
		}
	}
	if f.Files {
		deps.Files = files.NewService(files.NewRepository(deps.DB), deps.MinIO)
	}
	if f.Email {
		sender, err := mailer.New(f)
		if err != nil {
			return err
		}
		deps.Mailer = sender
	}
	srv, err := server.New(cfg, logger, deps)
	if err != nil {
		return fmt.Errorf("server initialization failed: %w", err)
	}

	if cfg.Security.Enabled && cfg.Security.Auth.Cleanup {
		stop := auth.StartCleanup(ctx, deps.DB, cfg.Security.Auth, logger)
		defer stop()
	}
	if f.Files || f.Audit || f.Idempotency {
		defer startMaintenance(ctx, f, deps, logger)()
	}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("http server starting", "port", cfg.Port, "environment", cfg.Environment)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		return fmt.Errorf("http server failed: %w", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return errors.Join(fmt.Errorf("graceful shutdown failed: %w", err), srv.Close())
	}
	logger.Info("server stopped")
	return nil
}
