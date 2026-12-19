package auth

import "time"

type Identity struct {
	ID, Session, Role string
	Expires           time.Time
}
type Account struct {
	ID, Hash          string
	Provider, Subject string
}
type Tokens struct {
	RefreshSeconds int    `json:"-"`
	Access         string `json:"access_token,omitempty" example:"eyJhbGciOiJIUzI1NiJ9.example.signature"`
	Refresh        string `json:"refresh_token,omitempty" minLength:"43" maxLength:"43" example:"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"`
	ExpiresIn      int    `json:"expires_in" example:"600" validate:"required"`
}
