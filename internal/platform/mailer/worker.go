package mailer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Lease one row without holding a transaction during the network request.
// After a crash the lease expires and the provider sees the same idempotency key.
const claim = `WITH candidate AS (
 SELECT token_hash FROM email_jobs
 WHERE NOT failed AND attempts<5 AND next_run<=now() AND expires_at>now()
 ORDER BY next_run LIMIT 1 FOR UPDATE SKIP LOCKED
)
UPDATE email_jobs j SET next_run=now()+interval '30 seconds', attempts=attempts+1
FROM candidate c WHERE j.token_hash=c.token_hash
RETURNING j.token_hash,j.ciphertext,j.attempts`

func (m *Mailer) process(ctx context.Context, db *pgxpool.Pool) (bool, error) {
	var hash, encrypted []byte
	var attempt int
	err := db.QueryRow(ctx, claim).Scan(&hash, &encrypted, &attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var email, purpose string
	err = db.QueryRow(ctx, `SELECT u.email,a.purpose FROM auth_actions a JOIN users u ON u.id=a.user_id
 WHERE token_hash=$1 AND expires_at>now() AND u.deleted_at IS NULL AND u.is_active`, hash).Scan(&email, &purpose)
	if err == nil {
		token, e := m.box.Open(nil, nil, encrypted, nil)
		sum := sha256.Sum256(token)
		if e != nil || !bytes.Equal(sum[:], hash) {
			err = permanent
		} else {
			err = m.deliver(ctx, email, purpose, string(token))
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if err == nil || errors.Is(err, pgx.ErrNoRows) {
		_, err = db.Exec(ctx, "DELETE FROM email_jobs WHERE token_hash=$1 AND attempts=$2", hash, attempt)
	} else {
		failed := errors.Is(err, permanent) || attempt >= 5
		if failed {
			slog.Warn("email job failed", "attempt", attempt)
		}
		_, err = db.Exec(ctx, `UPDATE email_jobs SET failed=$3,next_run=now()+$4*interval '1 second' WHERE token_hash=$1 AND attempts=$2`, hash, attempt, failed, 1<<attempt)
	}
	return true, err
}

func (m *Mailer) Run(ctx context.Context, db *pgxpool.Pool) {
	var cleanup time.Time
	for ctx.Err() == nil {
		job, cancel := context.WithTimeout(ctx, 8*time.Second)
		if time.Now().After(cleanup) {
			if _, err := db.Exec(job, "WITH expired AS (DELETE FROM email_jobs WHERE expires_at<=now()) UPDATE email_jobs SET failed=true WHERE attempts>=5 AND NOT failed AND expires_at>now() AND next_run<=now()"); err != nil {
				slog.Warn("email cleanup failed")
			}
			cleanup = time.Now().Add(time.Minute)
		}
		found, err := m.process(job, db)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("email queue unavailable")
		}
		if !found || err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}
