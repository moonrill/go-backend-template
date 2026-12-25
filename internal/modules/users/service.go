package users

import (
	"context"
	"encoding/base64"
	"time"
)

type Service struct {
	repo                Repository
	hashInitialPassword func(string) (string, error)
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

// NewServiceWithCredentials enables password creation for registration and authorized admins.
func NewServiceWithCredentials(repo Repository, hash func(string) (string, error)) *Service {
	return &Service{repo: repo, hashInitialPassword: hash}
}

func (s *Service) Create(ctx context.Context, req CreateInput) (User, error) {
	return s.create(ctx, req, nil)
}

func (s *Service) create(ctx context.Context, req CreateInput, key *creationKey) (User, error) {
	if err := req.NormalizeAndValidate(); err != nil {
		return User{}, err
	}

	var hash string
	if req.Password != nil {
		if s.hashInitialPassword == nil {
			return User{}, &ValidationError{Fields: []FieldError{{Field: "password", Message: "initial password requires authentication"}}}
		}
		var err error
		hash, err = s.hashInitialPassword(*req.Password)
		if err != nil {
			return User{}, err
		}
	}
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	user := User{
		Email:    req.Email,
		FullName: req.FullName,
		Role:     req.Role,
		IsActive: isActive,
	}
	if key != nil {
		repo, ok := s.repo.(creationStore)
		if !ok {
			return User{}, ErrInvalidInput
		}
		return repo.createOnce(ctx, user, hash, *key)
	}
	return s.repo.Create(ctx, user, hash)
}

func (s *Service) GetByID(ctx context.Context, id string) (User, error) {
	if !IsValidUUID(id) {
		return User{}, &ValidationError{
			Fields: []FieldError{{Field: "id", Message: "must be a valid UUID"}},
		}
	}
	return s.repo.GetByID(ctx, id)
}

func (s *Service) List(ctx context.Context, filter ListUsersFilter) ([]User, PageMeta, error) {
	if filter.PageSize < 1 || filter.PageSize > MaxPageSize || filter.Page < 1 || filter.Page-1 > (1<<31-1)/filter.PageSize {
		return nil, PageMeta{}, ErrInvalidInput
	}
	rows, total, err := s.repo.List(ctx, filter)
	if err != nil {
		return nil, PageMeta{}, err
	}

	totalPages := 0
	if total > 0 {
		totalPages = int((total + int64(filter.PageSize) - 1) / int64(filter.PageSize))
	}

	meta := PageMeta{
		Page:       filter.Page,
		PageSize:   filter.PageSize,
		TotalItems: total,
		TotalPages: totalPages,
	}
	if filter.Cursor && len(rows) > filter.PageSize {
		rows = rows[:filter.PageSize]
		last := rows[len(rows)-1]
		meta.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(last.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + last.ID))
	}
	return rows, meta, nil
}

func (s *Service) Update(ctx context.Context, id string, req UpdateInput) (User, error) {
	if !IsValidUUID(id) {
		return User{}, &ValidationError{
			Fields: []FieldError{{Field: "id", Message: "must be a valid UUID"}},
		}
	}
	if err := req.NormalizeAndValidate(); err != nil {
		return User{}, err
	}

	return s.repo.Update(ctx, id, req)
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if !IsValidUUID(id) {
		return &ValidationError{
			Fields: []FieldError{{Field: "id", Message: "must be a valid UUID"}},
		}
	}
	return s.repo.Delete(ctx, id)
}
