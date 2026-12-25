package config

import (
	"strings"
	"testing"
)

func TestFeatures(t *testing.T) {
	t.Setenv("MAIL_FROM", "test@example.test")
	t.Setenv("RESEND_API_KEY", "test-key")
	t.Setenv("MAIL_QUEUE_KEY", strings.Repeat("k", 32))
	for _, tc := range []struct {
		names string
		ok    bool
	}{
		{"", true}, {"audit", true}, {"idempotency", true}, {"email", true}, {"email, queue", true}, {"queue", false}, {"files", false}, {"unknown", false},
	} {
		t.Run(tc.names, func(t *testing.T) {
			t.Setenv("APP_FEATURES", tc.names)
			var cfg Config
			cfg.Security.Enabled = true
			cfg.Database.Enabled = true
			if err := cfg.loadFeatures(); (err == nil) != tc.ok {
				t.Fatal(err)
			}
			if tc.names == "" && cfg.Features != (Features{}) {
				t.Fatal("features must default off")
			}
			if tc.names == "email, queue" {
				cfg.Security.Key = cfg.Features.QueueKey
				if cfg.ValidateFeatures() == nil {
					t.Fatal("reused queue key")
				}
			}
			if tc.names == "files" {
				cfg.MinIO.Enabled = true
				if err := cfg.ValidateFeatures(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
