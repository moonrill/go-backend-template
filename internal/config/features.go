package config

import (
	"errors"
	"net/mail"
	"os"
	"strings"
)

type Features struct {
	Email, Queue, Files, Audit, Idempotency bool
	MailFrom, ResendKey, QueueKey           string
}

func (cfg *Config) loadFeatures() error {
	f := &cfg.Features
	for _, name := range strings.Split(os.Getenv("APP_FEATURES"), ",") {
		switch strings.TrimSpace(name) {
		case "":
			continue
		case "email":
			f.Email = true
		case "queue":
			f.Queue = true
		case "files":
			f.Files = true
		case "audit":
			f.Audit = true
		case "idempotency":
			f.Idempotency = true
		default:
			return errors.New("unknown APP_FEATURES entry")
		}
	}
	if f.Email {
		f.MailFrom = os.Getenv("MAIL_FROM")
		f.ResendKey = strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	}
	if f.Queue {
		f.QueueKey = strings.TrimSpace(os.Getenv("MAIL_QUEUE_KEY"))
	}
	return cfg.ValidateFeatures()
}

func (cfg Config) ValidateFeatures() error {
	f := cfg.Features
	if (f.Email || f.Queue || f.Files || f.Audit || f.Idempotency) && (!cfg.Security.Enabled || !cfg.Database.Enabled) {
		return errors.New("optional features require authentication and PostgreSQL")
	}
	if f.Files && !cfg.MinIO.Enabled {
		return errors.New("files requires MinIO")
	}
	if f.Email {
		if _, err := mail.ParseAddress(f.MailFrom); err != nil || f.ResendKey == "" {
			return errors.New("email requires MAIL_FROM and RESEND_API_KEY")
		}
	}
	if f.Queue && (!f.Email || len(f.QueueKey) < 32 || f.QueueKey == cfg.Security.Key || f.QueueKey == f.ResendKey) {
		return errors.New("queue requires email and a separate MAIL_QUEUE_KEY of at least 32 bytes")
	}
	return nil
}
