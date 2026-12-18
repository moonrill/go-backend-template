package auth

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

func BenchmarkPassword(b *testing.B) {
	for _, cost := range []int{10, 11, 12} {
		b.Run(strconv.Itoa(cost), func(b *testing.B) {
			for b.Loop() {
				if _, err := bcrypt.GenerateFromPassword([]byte("example-measurement"), cost); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestTokenValidation(t *testing.T) {
	key := strings.Repeat("secret-", 6)
	svc := NewService(nil, nil, key, nil)
	id := "11111111-2222-3333-4444-555555555555"
	for _, tc := range []struct {
		issuer string
		ttl    time.Duration
		method jwt.SigningMethod
		key    string
	}{
		{issuer, -time.Hour, jwt.SigningMethodHS256, key},
		{"other", time.Hour, jwt.SigningMethodHS256, key},
		{issuer, time.Hour, jwt.SigningMethodHS512, key},
		{issuer, time.Hour, jwt.SigningMethodHS256, "wrong"},
	} {
		raw, err := jwt.NewWithClaims(tc.method, jwt.RegisteredClaims{Subject: id, ID: id, Issuer: tc.issuer, Audience: jwt.ClaimStrings{"api"}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(tc.ttl))}).SignedString([]byte(tc.key))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Authenticate(t.Context(), raw); !errors.Is(err, ErrUnauthorized) {
			t.Fatal("accepted invalid JWT")
		}
	}
	if err := svc.RequestAction(t.Context(), "user@example.test", "reset"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := passwordHash("short"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
