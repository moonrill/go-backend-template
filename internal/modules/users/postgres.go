package users

import (
	"context"
	"fmt"

	"github.com/moonrill/go-backend-template/internal/platform/postgres"
	"github.com/moonrill/go-backend-template/internal/platform/postgres/sqlc"
)

type PostgresRepository struct {
	queries *sqlc.Queries
}

func NewRepository(db sqlc.DBTX) *PostgresRepository {
	return &PostgresRepository{
		queries: sqlc.New(db),
	}
}

func (r *PostgresRepository) Create(ctx context.Context, arg User) (User, error) {
	u, err := r.queries.CreateUser(ctx, sqlc.CreateUserParams{
		Email: arg.Email, FullName: arg.FullName,
		Role: arg.Role, IsActive: arg.IsActive,
	})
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
	total, err := r.queries.CountUsers(ctx, sqlc.CountUsersParams{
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

	offset := int32((filter.Page - 1) * filter.PageSize)
	limit := int32(filter.PageSize)
	items, err := r.queries.ListUsers(ctx, sqlc.ListUsersParams{
		Role:      filter.Role,
		IsActive:  filter.IsActive,
		Search:    filter.Search,
		SortBy:    filter.SortBy,
		SortOrder: filter.SortOrder,
		Offset:    offset,
		Limit:     limit,
	})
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
		ID:        u.ID,
		Email:     u.Email,
		FullName:  u.FullName,
		Role:      u.Role,
		IsActive:  u.IsActive,
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
	}
}
