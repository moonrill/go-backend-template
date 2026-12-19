package config

import (
	"strings"
	"testing"
)

func TestSecurityConfig(t *testing.T) {
	valid := strings.Repeat("key-", 10)
	for _, s := range []SecurityConfig{
		{Enabled: true, Key: "weak"}, {Enabled: true, Key: valid, Cookies: true}, {RedisLimits: true}, {OpsToken: "short"}, {Key: valid, OpsToken: valid}, {Origins: []string{"*"}}, {Origins: []string{"http://client.example"}},
	} {
		c := Config{Environment: "production", Security: s, Database: DatabaseConfig{Enabled: true}}
		if c.ValidateSecurity() == nil {
			t.Fatal("accepted unsafe settings")
		}
	}
	cfg := Config{Environment: "production", Security: SecurityConfig{Enabled: true, Key: valid}}
	if cfg.ValidateSecurity() == nil {
		t.Fatal("auth without database")
	}
	cfg.Database.Enabled = true
	if err := cfg.ValidateSecurity(); err != nil {
		t.Fatal(err)
	}
}

func TestAuthOptions(t *testing.T) {
	for _, opt := range []AuthOptions{{Mode: "bad"}, {Store: "redis"}, {Max: -1}, {TOTP: true}, {Google: Provider{ID: "client", Secret: "secret", Redirect: "http://example.com"}}} {
		cfg := Config{Environment: "production", Security: SecurityConfig{Auth: opt}}
		if cfg.ValidateSecurity() == nil {
			t.Fatal("accepted invalid auth option")
		}
	}
	t.Setenv("AUTH_CLEANUP_ENABLED", "true")
	t.Setenv("AUTH_MAX_SESSIONS_PER_USER", "7")
	t.Setenv("AUTH_SLIDING", "true")
	t.Setenv("AUTH_ACCESS_TTL", "5m")
	opt, e := loadAuth()
	if e != nil || opt.Max != 7 || !opt.Sliding || !opt.Cleanup || opt.Access.Seconds() != 300 {
		t.Fatal("auth option parsing", e)
	}
	t.Setenv("AUTH_CLEANUP_BATCH_SIZE", "0")
	if _, e = loadAuth(); e == nil {
		t.Fatal("zero cleanup batch")
	}
}
