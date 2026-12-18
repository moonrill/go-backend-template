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
