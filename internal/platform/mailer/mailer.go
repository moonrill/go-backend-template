package mailer

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"time"

	"github.com/moonrill/go-backend-template/internal/config"
)

type Mailer struct {
	from, key string
	client    *http.Client
	box       cipher.AEAD
}

func New(f config.Features) (*Mailer, error) {
	m := &Mailer{from: f.MailFrom, key: f.ResendKey, client: &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if f.Queue {
		key := sha256.Sum256([]byte(f.QueueKey))
		block, err := aes.NewCipher(key[:])
		if err != nil {
			return nil, err
		}
		m.box, err = cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return nil, err
		}
	}
	return m, nil
}

// Seal returns nil for synchronous delivery. Only the opaque token needs storage.
func (m *Mailer) Seal(raw string) []byte {
	if m.box == nil {
		return nil
	}
	return m.box.Seal(nil, nil, []byte(raw), nil)
}

var permanent = errors.New("mail rejected")
var transient = errors.New("mail temporarily unavailable")

func (m *Mailer) Send(ctx context.Context, email, purpose, token string) error {
	err := m.deliver(ctx, email, purpose, token)
	if errors.Is(err, transient) && ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		err = m.deliver(ctx, email, purpose, token)
	}
	if err != nil {
		slog.Warn("email delivery failed", "purpose", purpose)
	}
	return err
}

func (m *Mailer) deliver(ctx context.Context, email, purpose, token string) error {
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return permanent
	}
	subject := "Verify your email"
	if purpose == "reset" {
		subject = "Reset your password"
	} else if purpose != "verify" {
		return permanent
	}
	body, err := json.Marshal(map[string]any{"from": m.from, "to": []string{email}, "subject": subject, "text": subject + " using this single-use token within 15 minutes of your request:\n\n" + token + "\n\nIgnore this message if you did not request it."})
	if err != nil {
		return permanent
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(body))
	if err != nil {
		return permanent
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+m.key)
	req.Header.Set("Idempotency-Key", fmt.Sprintf("auth-%x", sha256.Sum256([]byte(token))))
	res, err := m.client.Do(req)
	if err != nil {
		return transient
	}
	defer res.Body.Close()
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	if res.StatusCode >= 500 || res.StatusCode == 408 || res.StatusCode == 429 || res.StatusCode == 409 {
		return transient
	}
	return permanent
}
