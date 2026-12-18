package auth

import "errors"

var (
	ErrUnauthorized = errors.New("invalid credentials or session")
	ErrForbidden    = errors.New("access denied")
	ErrInvalid      = errors.New("invalid input")
	ErrUnavailable  = errors.New("delivery unavailable")
)
