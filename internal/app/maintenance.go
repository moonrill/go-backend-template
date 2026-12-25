package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/server"
)

func startMaintenance(parent context.Context, f config.Features, d server.Dependencies, log *slog.Logger) func() {
	ctx, stop := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			run, cancel := context.WithTimeout(ctx, 30*time.Second)
			if f.Audit {
				if _, err := d.DB.Exec(run, "DELETE FROM audit_events WHERE occurred_at<now()-interval '90 days'"); err != nil {
					log.Warn("audit cleanup failed")
				}
			}
			if f.Idempotency {
				if _, err := d.DB.Exec(run, "DELETE FROM request_keys WHERE expires_at<=now()"); err != nil {
					log.Warn("request key cleanup failed")
				}
			}
			if f.Files {
				if err := d.Files.Cleanup(run); err != nil {
					log.Warn("file cleanup failed")
				}
			}
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return func() { stop(); <-done }
}
