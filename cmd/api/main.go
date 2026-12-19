package main

// @title Go Backend Template API
// @version 1.0
// @description Lightweight, modular Go REST API starter built with Gin, PostgreSQL, Redis, MinIO, and OpenTelemetry.
// @description Users management requires admin access when auth is enabled. Public registration always creates a user. Without auth, user management is available only in development and test and rejects initial passwords.
// @description Bearer mode uses Authorization. Cookie mode uses Secure HttpOnly SameSite=Strict cookies on same-site HTTPS. Send X-CSRF: 1 and an allowed Origin on every write. Passwords must be 12-72 bytes.
// @termsOfService http://swagger.io/terms/

// @contact.name API Support
// @contact.url https://github.com/moonrill/go-backend-template

// @license.name MIT
// @license.url https://opensource.org/licenses/MIT

// @host localhost:8080
// @BasePath /api
// @schemes http https

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Paste only the access_token from login. This Swagger UI adds the Bearer prefix automatically.

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/moonrill/go-backend-template/internal/app"
	"github.com/moonrill/go-backend-template/internal/config"
)

func main() {
	defaultLogger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(defaultLogger)

	cfg, err := config.Load()
	if err != nil {
		defaultLogger.Error("configuration error", "error", err)
		os.Exit(1)
	}

	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, cfg, logger); err != nil {
		logger.Error("application failed", "error", err)
		os.Exit(1)
	}
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}
