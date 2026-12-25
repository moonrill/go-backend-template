package users

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/postgres/sqlc"
)

type PostgresRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewRepository(db *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{
		pool: db, queries: sqlc.New(db),
	}
}

func (r *PostgresRepository) Create(ctx context.Context, arg User, hash string) (User, error) {
	if hash == "" {
		return insertUser(ctx, r.queries, arg, hash)
	}
	var user User
	err := postgres.WithQueries(ctx, r.pool, func(ctx context.Context, q *sqlc.Queries) error {
		var err error
		user, err = insertUser(ctx, q, arg, hash)
		return err
	})
	return user, err
}

func insertUser(ctx context.Context, q *sqlc.Queries, arg User, hash string) (User, error) {
	u, err := q.CreateUser(ctx, sqlc.CreateUserParams{Email: arg.Email, FullName: arg.FullName, Role: arg.Role, IsActive: arg.IsActive})
	if postgres.IsUniqueViolation(err) {
		return User{}, ErrEmailConflict
	}
	if err != nil {
		return User{}, err
	}
	if hash != "" {
		err = q.CreateUserCredential(ctx, sqlc.CreateUserCredentialParams{UserID: u.ID, PasswordHash: hash})
	}
	return fromRow(u), err
}

func (r *PostgresRepository) createOnce(ctx context.Context, user User, hash string, k creationKey) (User, error) {
	var out User
	err := postgres.WithTx(ctx, r.pool, func(tx pgx.Tx) error {
		// A conflicting INSERT waits for the first creation to commit or roll back.
		const reserve = `INSERT INTO request_keys(actor_id,operation,key_hash,fingerprint)
 VALUES($1,'users.create',$2,$3)
 ON CONFLICT (actor_id,operation,key_hash) DO UPDATE SET
 fingerprint=excluded.fingerprint, result=NULL, expires_at=excluded.expires_at
 WHERE request_keys.expires_at<=now()`
		tag, err := tx.Exec(ctx, reserve, k.actor, k.hash[:], k.fingerprint)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var stored, raw []byte
			err = tx.QueryRow(ctx, `SELECT fingerprint,result FROM request_keys WHERE actor_id=$1 AND operation='users.create' AND key_hash=$2`, k.actor, k.hash[:]).Scan(&stored, &raw)
			if err != nil {
				return err
			}
			if !bytes.Equal(stored, k.fingerprint) {
				return ErrKeyConflict
			}
			return json.Unmarshal(raw, &out)
		}
		out, err = insertUser(ctx, sqlc.New(tx), user, hash)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE request_keys SET result=$3 WHERE actor_id=$1 AND operation='users.create' AND key_hash=$2`, k.actor, k.hash[:], out)
		return err
	})
	return out, err
}

func (r *PostgresRepository) GetByID(ctx context.Context, id string) (User, error) {
	u, err := r.queries.GetUserByID(ctx, id)
	if err != nil {
		if postgres.IsNotFound(err) {
			return User{}, fmt.Errorf("%w: %w", ErrUserNotFound, err)
		}
		return User{}, fmt.Errorf("users query: %w", err)
	}
	return fromRow(u), nil
}

func (r *PostgresRepository) List(ctx context.Context, filter ListUsersFilter) ([]User, int64, error) {
	var total int64
	var err error
	if !filter.SkipTotal {
		total, err = r.queries.CountUsers(ctx, sqlc.CountUsersParams{
			Role:     filter.Role,
			IsActive: filter.IsActive,
			Search:   filter.Search,
		})
		if err != nil {
			return nil, 0, fmt.Errorf("list users: %w", err)
		}
		if total == 0 {
			return []User{}, 0, nil
		}
	}
	offset := int32((filter.Page - 1) * filter.PageSize)
	limit := int32(filter.PageSize)
	if filter.Cursor {
		limit++
	}
	var items []sqlc.User
	if filter.AfterID != "" {
		items, err = r.queries.ListUsersAfter(ctx, sqlc.ListUsersAfterParams{AfterTime: filter.AfterTime, AfterID: filter.AfterID, Limit: limit})
	} else {
		items, err = r.queries.ListUsers(ctx, sqlc.ListUsersParams{
			Role:      filter.Role,
			IsActive:  filter.IsActive,
			Search:    filter.Search,
			SortBy:    filter.SortBy,
			SortOrder: filter.SortOrder,
			Offset:    offset,
			Limit:     limit,
		})
	}
	if err != nil {
		return nil, 0, fmt.Errorf("list users: %w", err)
	}
	out := make([]User, len(items))
	for i, row := range items {
		out[i] = fromRow(row)
	}
	return out, total, nil
}

func (r *PostgresRepository) Update(ctx context.Context, id string, arg UpdateInput) (User, error) {
	u, err := r.queries.UpdateUser(ctx, sqlc.UpdateUserParams{
		ID: id, Email: arg.Email, FullName: arg.FullName,
		Role: arg.Role, IsActive: arg.IsActive,
	})
	if err != nil {
		if postgres.IsNotFound(err) {
			return User{}, fmt.Errorf("%w: %w", ErrUserNotFound, err)
		}
		if postgres.IsUniqueViolation(err) {
			return User{}, fmt.Errorf("%w: %w", ErrEmailConflict, err)
		}
		return User{}, fmt.Errorf("users query: %w", err)
	}
	return fromRow(u), nil
}

func (r *PostgresRepository) Delete(ctx context.Context, id string) error {
	rows, err := r.queries.DeleteUser(ctx, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if rows == 0 {
		return ErrUserNotFound
	}
	return nil
}

func fromRow(u sqlc.User) User {
	return User{
		ID: u.ID, EmailVerifiedAt: u.EmailVerifiedAt,
		Email:     u.Email,
		FullName:  u.FullName,
		Role:      u.Role,
		IsActive:  u.IsActive,
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
	}
}
