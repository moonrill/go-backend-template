package config

import (
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"
)

type Provider struct{ ID, Secret, Redirect string }
type AuthOptions struct {
	Store, Mode                          string
	Access, Refresh, Interval, Retention time.Duration
	Max, Batch                           int
	Cleanup, Sliding, TOTP               bool
	FactorKey                            []byte
	Google, GitHub                       Provider
}

func (o AuthOptions) Defaults() AuthOptions {
	if o.Store == "" {
		o.Store = "postgres"
	}
	if o.Mode == "" {
		o.Mode = "strict"
	}
	if o.Access == 0 {
		o.Access = 10 * time.Minute
	}
	if o.Refresh == 0 {
		o.Refresh = 30 * 24 * time.Hour
	}
	if o.Interval == 0 {
		o.Interval = time.Hour
	}
	if o.Batch == 0 {
		o.Batch = 1000
	}
	if o.Max == 0 {
		o.Max = 5
	}
	return o
}
func (c Config) validateAuth() error {
	o := c.Security.Auth.Defaults()
	if o.Store != "postgres" && o.Store != "redis" || o.Store == "redis" && !c.Redis.Enabled {
		return errors.New("AUTH_SESSION_STORE requires postgres or enabled redis")
	}
	if o.Mode != "strict" && o.Mode != "hybrid" {
		return errors.New("invalid AUTH_VALIDATION_MODE")
	}
	if o.Access < time.Second || o.Access > time.Hour || o.Refresh <= o.Access || o.Retention < 0 || o.Interval < time.Second || o.Max < 1 || o.Max > 100 || o.Batch < 1 || o.Batch > 10000 {
		return errors.New("invalid auth duration or session limit")
	}
	if o.TOTP && len(o.FactorKey) != 32 {
		return errors.New("AUTH_TOTP_KEY must be 32 independent hex-encoded bytes")
	}
	for _, p := range []Provider{o.Google, o.GitHub} {
		if p == (Provider{}) {
			continue
		}
		u, e := url.Parse(p.Redirect)
		if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && (c.Restricted() || u.Scheme != "http" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1"))) || p.ID == "" || p.Secret == "" {
			return errors.New("OAuth requires client ID, secret and HTTPS redirect URL")
		}
	}
	return nil
}
func loadAuth() (AuthOptions, error) {
	o := AuthOptions{Store: getEnv("AUTH_SESSION_STORE", "postgres"), Mode: getEnv("AUTH_VALIDATION_MODE", "strict"), Retention: 7 * 24 * time.Hour}.Defaults()
	for k, v := range map[string]*time.Duration{"AUTH_ACCESS_TTL": &o.Access, "AUTH_REFRESH_TTL": &o.Refresh, "AUTH_CLEANUP_INTERVAL": &o.Interval, "AUTH_REVOKED_SESSION_RETENTION": &o.Retention} {
		d, e := getDuration(k, *v)
		if e != nil || d < 0 || (d == 0 && v != &o.Retention) {
			return o, errors.New("invalid " + k)
		}
		*v = d
	}
	for k, v := range map[string]*int{"AUTH_MAX_SESSIONS_PER_USER": &o.Max, "AUTH_CLEANUP_BATCH_SIZE": &o.Batch} {
		n, e := getInt(k, *v)
		if e != nil || n < 1 {
			return o, errors.New("invalid " + k)
		}
		*v = n
	}
	o.Cleanup = true
	for k, v := range map[string]*bool{"AUTH_CLEANUP_ENABLED": &o.Cleanup, "AUTH_SLIDING": &o.Sliding, "AUTH_TOTP_ENABLED": &o.TOTP} {
		b, e := getBool(k, *v)
		if e != nil {
			return o, e
		}
		*v = b
	}
	if o.TOTP {
		key := os.Getenv("AUTH_TOTP_KEY")
		var err error
		o.FactorKey, err = hex.DecodeString(key)
		if err != nil || strings.EqualFold(key, os.Getenv("AUTH_JWT_SECRET")) {
			return o, errors.New("invalid or reused AUTH_TOTP_KEY")
		}
	}
	for name, p := range map[string]*Provider{"GOOGLE": &o.Google, "GITHUB": &o.GitHub} {
		prefix := "AUTH_" + name + "_"
		on, e := getBool(prefix+"ENABLED", false)
		if e != nil {
			return o, e
		}
		if on {
			*p = Provider{os.Getenv(prefix + "CLIENT_ID"), os.Getenv(prefix + "CLIENT_SECRET"), os.Getenv(prefix + "REDIRECT_URL")}
			if p.ID == "" {
				return o, errors.New("missing " + prefix + "CLIENT_ID")
			}
		}
	}
	return o, nil
}
