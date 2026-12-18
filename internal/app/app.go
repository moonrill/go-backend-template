// Package app owns the lifetime of the API and its optional resources.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/otel"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/redis"
	"github.com/moonrill/go-backend-template/internal/platform/storage/minio"
	"github.com/moonrill/go-backend-template/internal/server"
)

// Run closes resources in reverse order, including on partial startup failure.
func Run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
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
		dbPool, err := postgres.NewPool(ctx, cfg.Database)
		if err != nil {
			return fmt.Errorf("database initialization failed: %w", err)
		}
		defer func() {
			dbPool.Close()
			logger.Info("database connection pool closed")
		}()
		if cfg.Security.Enabled {
			check, cancel := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
			_, err = dbPool.Exec(check, "SELECT 1 FROM auth_credentials,auth_sessions,auth_actions LIMIT 0")
			cancel()
			if err != nil {
				return errors.New("auth schema unavailable, apply migrations before startup")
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

	srv, err := server.New(cfg, logger, deps)
	if err != nil {
		return fmt.Errorf("server initialization failed: %w", err)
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
