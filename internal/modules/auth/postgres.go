package auth

import (
	"context"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/redis/go-redis/v9"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/postgres/sqlc"
)

type Postgres struct {
	opt   config.AuthOptions
	cache *redis.Client
	pool  *pgxpool.Pool
	q     *sqlc.Queries
}

func NewRepository(db *pgxpool.Pool) *Postgres {
	return &Postgres{opt: config.AuthOptions{}.Defaults(), pool: db, q: sqlc.New(db)}
}

func missing(err error) error {
	if postgres.IsNotFound(err) {
		return ErrUnauthorized
	}
	return err
}

func requireOne(rows int64, err error) error {
	if err != nil {
		return err
	}
	if rows != 1 {
		return ErrUnauthorized
	}
	return nil
}

func (p *Postgres) Account(ctx context.Context, email string) (Account, error) {
	a, err := p.q.LoginAccount(ctx, email)
	return Account{ID: a.ID, Hash: a.PasswordHash}, missing(err)
}

func (p *Postgres) CurrentHash(ctx context.Context, id string) (string, error) {
	hash, err := p.q.CurrentHash(ctx, id)
	return hash, missing(err)
}

func invalidate(ctx context.Context, q *sqlc.Queries, id string) error {
	if err := q.ClearActions(ctx, id); err != nil {
		return err
	}
	if err := q.ClearPendingFactor(ctx, id); err != nil {
		return err
	}
	return q.RevokeAll(ctx, id)
}

func (p *Postgres) Change(ctx context.Context, a Account, hash string) error {
	return postgres.WithQueries(ctx, p.pool, func(ctx context.Context, q *sqlc.Queries) error {
		if _, err := q.LockActiveUser(ctx, a.ID); err != nil {
			return missing(err)
		}
		if err := requireOne(q.ChangeHash(ctx, sqlc.ChangeHashParams{UserID: a.ID, OldHash: a.Hash, NextHash: hash})); err != nil {
			return err
		}
		return invalidate(ctx, q, a.ID)
	})
}

func (p *Postgres) Issue(ctx context.Context, email, purpose string, digest, job []byte) (bool, error) {
	params := sqlc.IssueActionParams{Email: email, Purpose: purpose, TokenHash: digest}
	if job == nil {
		n, err := p.q.IssueAction(ctx, params)
		return n == 1, err
	}
	var issued bool
	err := postgres.WithTx(ctx, p.pool, func(tx pgx.Tx) error {
		n, err := sqlc.New(tx).IssueAction(ctx, params)
		if err != nil || n == 0 {
			return err
		}
		issued = true
		_, err = tx.Exec(ctx, "INSERT INTO email_jobs(token_hash,ciphertext,expires_at) SELECT token_hash,$2,expires_at FROM auth_actions WHERE token_hash=$1", digest, job)
		return err
	})
	return issued, err
}

func (p *Postgres) Consume(ctx context.Context, purpose string, digest []byte, hash string) error {
	if purpose != "verify" && (purpose != "reset" || hash == "") {
		return ErrInvalid
	}
	return postgres.WithQueries(ctx, p.pool, func(ctx context.Context, q *sqlc.Queries) error {
		id, err := q.LockActionOwner(ctx, sqlc.LockActionOwnerParams{Purpose: purpose, TokenHash: digest})
		if err != nil {
			return missing(err)
		}
		if err = requireOne(q.ConsumeAction(ctx, sqlc.ConsumeActionParams{Purpose: purpose, TokenHash: digest})); err != nil {
			return err
		}
		if purpose == "verify" {
			return requireOne(q.MarkVerified(ctx, id))
		}
		if err = q.ResetHash(ctx, sqlc.ResetHashParams{UserID: id, PasswordHash: hash}); err != nil {
			return err
		}
		return invalidate(ctx, q, id)
	})
}
