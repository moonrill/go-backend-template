package users

import "context"

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) Create(ctx context.Context, req CreateInput) (User, error) {
	if err := req.NormalizeAndValidate(); err != nil {
		return User{}, err
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	return s.repo.Create(ctx, User{
		Email:    req.Email,
		FullName: req.FullName,
		Role:     req.Role,
		IsActive: isActive,
	})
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
	if filter.PageSize < 1 || filter.PageSize > MaxPageSize || filter.Page < 1 {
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
