package main

import (
	"strings"
	"testing"
)

func TestRejectNonTestDatabase(t *testing.T) {
	for _, dsn := range []string{"", "postgres://localhost/app", "postgres://localhost/test_prod", "postgres://localhost/production?application_name=app_test"} {
		if _, e := seed(t.Context(), dsn, 1); e == nil || !strings.Contains(e.Error(), "TEST_DATABASE_URL") {
			t.Fatal("unsafe target was not rejected before connecting")
		}
	}
}
