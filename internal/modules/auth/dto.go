package auth

type RegisterRequest struct {
	Email    string `json:"email"`
	FullName string `json:"full_name"`
	Password string `json:"password"`
}

type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type ProfileRequest struct {
	FullName string `json:"full_name"`
}

type RefreshRequest struct {
	Refresh string `json:"refresh_token"`
}

type ChangeRequest struct {
	Current  string `json:"current_password"`
	Password string `json:"new_password"`
}

type EmailRequest struct {
	Email string `json:"email"`
}

type VerifyRequest struct {
	Token string `json:"token"`
}

type ResetRequest struct {
	Token    string `json:"token"`
	Password string `json:"new_password"`
}

type TokenResponse struct {
	Success bool   `json:"success"`
	Data    Tokens `json:"data"`
}
