package auth

import "time"

const AccessTTL = 10 * time.Minute
const RefreshTTL = 30 * 24 * time.Hour

type Identity struct{ ID, Session, Role string }
type Account struct{ ID, Hash string }
type Tokens struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ExpiresIn int    `json:"expires_in"`
}
