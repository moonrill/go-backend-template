package users

import (
	"context"
	"fmt"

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
	params := sqlc.CreateUserParams{Email: arg.Email, FullName: arg.FullName, Role: arg.Role, IsActive: arg.IsActive}
	var u sqlc.User
	var err error
	if hash == "" {
		u, err = r.queries.CreateUser(ctx, params)
	} else {
		err = postgres.WithQueries(ctx, r.pool, func(ctx context.Context, q *sqlc.Queries) error {
			created, err := q.CreateUser(ctx, params)
			if err != nil {
				return err
			}
			u = created
			return q.CreateUserCredential(ctx, sqlc.CreateUserCredentialParams{UserID: u.ID, PasswordHash: hash})
		})
	}
	if err != nil {
		if postgres.IsUniqueViolation(err) {
			return User{}, fmt.Errorf("%w: %w", ErrEmailConflict, err)
		}
		return User{}, fmt.Errorf("users query: %w", err)
	}
	return fromRow(u), nil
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
