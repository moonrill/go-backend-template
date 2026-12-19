package users

import (
	"time"

	"github.com/moonrill/go-backend-template/internal/shared/httpx"
)

// UserResponse is the public API representation of a user.
type UserResponse struct {
	ID              string     `json:"id" format:"uuid" example:"a1b2c3d4-e5f6-4a8b-9c0d-1e2f3a4b5c6d" validate:"required"`
	Email           string     `json:"email" format:"email" maxLength:"255" example:"jane@example.com" validate:"required"`
	FullName        string     `json:"full_name" minLength:"2" maxLength:"150" example:"Jane Doe" validate:"required"`
	Role            string     `json:"role" enums:"admin,user" example:"user" validate:"required"`
	IsActive        bool       `json:"is_active" example:"true" validate:"required"`
	EmailVerified   bool       `json:"email_verified" example:"true" validate:"required"`
	EmailVerifiedAt *time.Time `json:"email_verified_at" format:"date-time" extensions:"x-nullable" example:"2026-12-19T10:05:00Z" validate:"required"`
	CreatedAt       time.Time  `json:"created_at" format:"date-time" example:"2026-12-19T10:00:00Z" validate:"required"`
	UpdatedAt       time.Time  `json:"updated_at" format:"date-time" example:"2026-12-19T10:05:00Z" validate:"required"`
}

// UserSuccessResponse wraps UserResponse in standard JSON envelope.
type UserSuccessResponse struct {
	Success bool         `json:"success" example:"true" validate:"required"`
	Data    UserResponse `json:"data" validate:"required"`
}

// UserListResponse wraps paginated UserResponse in standard JSON envelope.
type UserListResponse struct {
	Success bool           `json:"success" example:"true" validate:"required"`
	Data    []UserResponse `json:"data" validate:"required"`
	Meta    httpx.PageMeta `json:"meta" validate:"required"`
}

// CreateUserRequest is the payload for POST /api/users.
type CreateUserRequest struct {
	// Optional initial password (12-72 bytes) for admin creation only. Omit for email enrollment.
	Password *string `json:"password" format:"password" maxLength:"72" extensions:"x-minBytes=12,x-maxBytes=72" example:"ExamplePassword123!"`
	Email    string  `json:"email" format:"email" maxLength:"255" example:"jane@example.com" validate:"required"`
	FullName string  `json:"full_name" minLength:"2" maxLength:"150" example:"Jane Doe" validate:"required"`
	Role     string  `json:"role" enums:"admin,user" example:"user" default:"user"`
	IsActive *bool   `json:"is_active" example:"true" default:"true"`
}

// UpdateUserRequest is the payload for PATCH /api/users/:id.
type UpdateUserRequest struct {
	Email    *string `json:"email" format:"email" maxLength:"255" example:"jane@example.com"`
	FullName *string `json:"full_name" minLength:"2" maxLength:"150" example:"Jane Doe"`
	Role     *string `json:"role" enums:"admin,user" example:"user"`
	IsActive *bool   `json:"is_active" example:"true"`
}

func NewUserResponse(user User) UserResponse {
	return UserResponse{ID: user.ID, Email: user.Email, FullName: user.FullName, Role: user.Role, IsActive: user.IsActive,
		EmailVerified: user.EmailVerifiedAt != nil, EmailVerifiedAt: user.EmailVerifiedAt,
		CreatedAt: user.CreatedAt, UpdatedAt: user.UpdatedAt}
}
