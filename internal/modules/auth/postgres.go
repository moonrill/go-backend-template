package auth

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/postgres/sqlc"
)

type Postgres struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

func NewRepository(db *pgxpool.Pool) *Postgres { return &Postgres{pool: db, q: sqlc.New(db)} }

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

func (p *Postgres) Register(ctx context.Context, email, name, hash string) error {
	err := p.q.RegisterMember(ctx, sqlc.RegisterMemberParams{Email: email, FullName: name, PasswordHash: hash})
	if postgres.IsUniqueViolation(err) {
		return users.ErrEmailConflict
	}
	return err
}

func (p *Postgres) Account(ctx context.Context, email string) (Account, error) {
	a, err := p.q.LoginAccount(ctx, email)
	return Account{ID: a.ID, Hash: a.PasswordHash}, missing(err)
}

func (p *Postgres) CurrentHash(ctx context.Context, id string) (string, error) {
	hash, err := p.q.CurrentHash(ctx, id)
	return hash, missing(err)
}

func (p *Postgres) Start(ctx context.Context, a Account, digest []byte) (Identity, error) {
	var session string
	// Serialize login with password changes and deactivation, then recheck the hash.
	err := postgres.WithQueries(ctx, p.pool, func(ctx context.Context, q *sqlc.Queries) error {
		if _, err := q.LockActiveUser(ctx, a.ID); err != nil {
			return missing(err)
		}
		var err error
		session, err = q.StartSession(ctx, sqlc.StartSessionParams{
			UserID: a.ID, PasswordHash: a.Hash, RefreshHash: digest, Expiry: time.Now().Add(RefreshTTL),
		})
		return missing(err)
	})
	return Identity{ID: a.ID, Session: session}, err
}

func (p *Postgres) Rotate(ctx context.Context, old, next []byte) (Identity, error) {
	// A concurrent loser no longer matches the old hash after the row lock is released.
	row, err := p.q.RotateSession(ctx, sqlc.RotateSessionParams{OldHash: old, NextHash: next})
	return Identity{ID: row.UserID, Session: row.ID}, missing(err)
}

func (p *Postgres) Resolve(ctx context.Context, uid, sid string) (Identity, error) {
	role, err := p.q.SessionRole(ctx, sqlc.SessionRoleParams{UserID: uid, SessionID: sid})
	return Identity{ID: uid, Session: sid, Role: role}, missing(err)
}

func (p *Postgres) Revoke(ctx context.Context, id Identity, all bool) error {
	return p.q.RevokeSessions(ctx, sqlc.RevokeSessionsParams{UserID: id.ID, ID: id.Session, AllSessions: all})
}

func invalidate(ctx context.Context, q *sqlc.Queries, id string) error {
	if err := q.ClearActions(ctx, id); err != nil {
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

func (p *Postgres) Issue(ctx context.Context, email, purpose string, digest []byte) (bool, error) {
	n, err := p.q.IssueAction(ctx, sqlc.IssueActionParams{Email: email, Purpose: purpose, TokenHash: digest})
	return n == 1, err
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
