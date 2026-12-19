package auth

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/prometheus/client_golang/prometheus"
	"log/slog"
	"time"
)

var deleted = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "auth_cleanup_deleted_total", Help: "Expired or revoked records removed."}, []string{"table"})
var failures = prometheus.NewCounter(prometheus.CounterOpts{Name: "auth_cleanup_failures_total", Help: "Failed cleanup runs."})

func init() { prometheus.MustRegister(deleted, failures) }

// Each batch holds a transaction-scoped advisory lock. A competing replica
// skips the batch, and cancellation releases locks with the transaction.
func Cleanup(ctx context.Context, db *pgxpool.Pool, o config.AuthOptions) (int64, error) {
	o = o.Defaults()
	var total int64
	cutoff := time.Now().Add(-o.Retention)
	for _, job := range []struct {
		table, predicate string
		at               time.Time
	}{
		{"auth_sessions", "(revoked_at IS NULL AND expires_at <= $1)", time.Now()},
		{"auth_sessions", "revoked_at <= $1", cutoff},
		{"auth_actions", "expires_at <= $1", time.Now()},
		{"auth_flows", "expires_at <= $1", time.Now()},
		{"auth_factors", "NOT enabled AND created_at <= $1", time.Now().Add(-10 * time.Minute)},
	} {
		for {
			var n int64
			e := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
				var locked bool
				if e := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(183504, 232)").Scan(&locked); e != nil || !locked {
					return e
				}
				// Identifiers and predicates are fixed above, never provided by callers.
				tag, e := tx.Exec(ctx, "DELETE FROM "+job.table+" WHERE ctid IN (SELECT ctid FROM "+job.table+" WHERE "+job.predicate+" LIMIT $2 FOR UPDATE SKIP LOCKED)", job.at, o.Batch)
				n = tag.RowsAffected()
				return e
			})
			if e != nil {
				return total, e
			}
			total += n
			deleted.WithLabelValues(job.table).Add(float64(n))
			if n < int64(o.Batch) {
				break
			}
		}
	}
	return total, nil
}
func StartCleanup(parent context.Context, db *pgxpool.Pool, o config.AuthOptions, log *slog.Logger) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(o.Defaults().Interval)
		defer tick.Stop()
		for {
			run, stop := context.WithTimeout(ctx, time.Minute)
			n, e := Cleanup(run, db, o)
			stop()
			if ctx.Err() != nil {
				return
			}
			if e != nil {
				failures.Inc()
				log.Warn("auth cleanup failed", "deleted", n)
			} else {
				log.Info("auth cleanup finished", "deleted", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
