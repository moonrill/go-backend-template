package users

import "errors"

type FieldError struct{ Field, Message string }

var (
	ErrUserNotFound  = errors.New("user not found")
	ErrKeyConflict   = errors.New("idempotency conflict")
	ErrEmailConflict = errors.New("user with this email already exists")
	ErrInvalidInput  = errors.New("invalid user input")
)

// ValidationError carries field-level validation failures.
type ValidationError struct {
	Fields []FieldError
}

func (e *ValidationError) Error() string {
	return ErrInvalidInput.Error()
}

func (e *ValidationError) Unwrap() error {
	return ErrInvalidInput
}
