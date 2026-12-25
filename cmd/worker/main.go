package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/platform/mailer"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
)

func main() {
	cfg, err := config.Load()
	if err != nil || !cfg.Features.Queue {
		slog.Error("configure email and queue before starting the worker")
		os.Exit(1)
	}
	sender, err := mailer.New(cfg.Features)
	if err != nil {
		slog.Error("mail initialization failed")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := postgres.NewPool(ctx, cfg.Database)
	if err != nil {
		slog.Error("database unavailable")
		os.Exit(1)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, "SELECT token_hash FROM email_jobs LIMIT 0"); err != nil {
		db.Close()
		slog.Error("email queue unavailable, check migration 000003")
		os.Exit(1)
	}
	sender.Run(ctx, db)
}
