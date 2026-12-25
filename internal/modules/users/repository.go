package users

import "context"

// Repository defines persistence operations for the users module.
type Repository interface {
	Create(ctx context.Context, user User, passwordHash string) (User, error)
	GetByID(ctx context.Context, id string) (User, error)
	List(ctx context.Context, filter ListUsersFilter) ([]User, int64, error)
	Update(ctx context.Context, id string, changes UpdateInput) (User, error)
	Delete(ctx context.Context, id string) error
}

type creationKey struct {
	actor       string
	hash        [32]byte
	fingerprint []byte
}
type creationStore interface {
	createOnce(context.Context, User, string, creationKey) (User, error)
}
