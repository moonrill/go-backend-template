package auth

type RegisterRequest struct {
	Email    string `json:"email" format:"email" maxLength:"255" example:"jane@example.com" validate:"required"`
	FullName string `json:"full_name" minLength:"2" maxLength:"150" example:"Jane Doe" validate:"required"`
	// Password must be 12-72 UTF-8 bytes.
	Password string `json:"password" format:"password" maxLength:"72" extensions:"x-minBytes=12,x-maxBytes=72" example:"ExamplePassword123!" validate:"required"`
}

type LoginRequest struct {
	Code  string `json:"totp_code,omitempty"`
	Email string `json:"email" format:"email" maxLength:"255" example:"jane@example.com" validate:"required"`
	// Password must be 12-72 UTF-8 bytes.
	Password string `json:"password" format:"password" maxLength:"72" extensions:"x-minBytes=12,x-maxBytes=72" example:"ExamplePassword123!" validate:"required"`
}

type ProfileRequest struct {
	FullName string `json:"full_name" minLength:"2" maxLength:"150" example:"Jane Doe" validate:"required"`
}

type RefreshRequest struct {
	Refresh string `json:"refresh_token" minLength:"43" maxLength:"43" example:"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB" validate:"required"`
}

type ChangeRequest struct {
	// Password must be 12-72 UTF-8 bytes.
	Current string `json:"current_password" format:"password" maxLength:"72" extensions:"x-minBytes=12,x-maxBytes=72" example:"ExamplePassword123!" validate:"required"`
	// Password must be 12-72 UTF-8 bytes.
	Password string `json:"new_password" format:"password" maxLength:"72" extensions:"x-minBytes=12,x-maxBytes=72" example:"NewPassword456!" validate:"required"`
}

type EmailRequest struct {
	Email string `json:"email" format:"email" maxLength:"255" example:"jane@example.com" validate:"required"`
}

type VerifyRequest struct {
	Token string `json:"token" minLength:"43" maxLength:"43" example:"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" validate:"required"`
}

type ResetRequest struct {
	Token string `json:"token" minLength:"43" maxLength:"43" example:"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" validate:"required"`
	// Password must be 12-72 UTF-8 bytes.
	Password string `json:"new_password" format:"password" maxLength:"72" extensions:"x-minBytes=12,x-maxBytes=72" example:"NewPassword456!" validate:"required"`
}

type TokenResponse struct {
	Success bool   `json:"success" example:"true" validate:"required"`
	Data    Tokens `json:"data" validate:"required"`
}
