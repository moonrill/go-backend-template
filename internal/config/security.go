package config

import (
	"errors"
	"net/url"
	"os"
	"strings"
	"time"
)

type SecurityConfig struct {
	Auth                                          AuthOptions
	Enabled, Cookies, RedisLimits, DisableSwagger bool
	Key, OpsToken                                 string
	Origins                                       []string
	RequestLimit, LoginLimit                      int
	QueryTimeout                                  time.Duration
}

func (c Config) Restricted() bool { return c.Environment != "development" && c.Environment != "test" }
func (c Config) ValidateSecurity() error {
	if err := c.validateAuth(); err != nil {
		return err
	}
	s := c.Security
	if s.RequestLimit < 0 || s.LoginLimit < 0 || s.QueryTimeout < 0 {
		return errors.New("invalid request limits")
	}
	if s.Enabled && (!c.Database.Enabled || len(strings.TrimSpace(s.Key)) < 32) {
		return errors.New("auth requires DATABASE_ENABLED and AUTH_JWT_SECRET of at least 32 bytes")
	}
	if s.Cookies && (!s.Enabled || len(s.Origins) == 0) {
		return errors.New("cookie mode requires auth and explicit CORS_ORIGINS")
	}
	if s.RedisLimits && !c.Redis.Enabled {
		return errors.New("shared limits require Redis")
	}
	if s.OpsToken != "" && (len(strings.TrimSpace(s.OpsToken)) < 32 || s.OpsToken == s.Key) {
		return errors.New("OPS_TOKEN must be independent and at least 32 bytes")
	}
	for _, o := range s.Origins {
		u, e := url.Parse(o)
		if e != nil || u.Hostname() == "" || u.User != nil || o != u.Scheme+"://"+u.Host || strings.Contains(o, "*") || (u.Scheme != "https" && (u.Scheme != "http" || c.Restricted())) {
			return errors.New("invalid CORS_ORIGINS")
		}
	}
	if c.Restricted() {
		for _, p := range c.TrustedProxies {
			if strings.HasSuffix(p, "/0") {
				return errors.New("cannot trust all proxies")
			}
		}
	}
	return nil
}

func (c *Config) loadSecurity() error {
	s := &c.Security
	s.Key = os.Getenv("AUTH_JWT_SECRET")
	s.OpsToken = os.Getenv("OPS_TOKEN")
	for _, v := range strings.Split(os.Getenv("CORS_ORIGINS"), ",") {
		if o := strings.TrimSpace(v); o != "" {
			s.Origins = append(s.Origins, o)
		}
	}
	var err error
	if s.Auth, err = loadAuth(); err != nil {
		return err
	}
	if s.Enabled, err = getBool("AUTH_ENABLED", false); err != nil {
		return err
	}
	if s.Cookies, err = getBool("AUTH_COOKIES", false); err != nil {
		return err
	}
	if s.RedisLimits, err = getBool("RATE_LIMIT_REDIS", false); err != nil {
		return err
	}
	if s.DisableSwagger, err = getBool("SWAGGER_DISABLED", c.Restricted()); err != nil {
		return err
	}
	if s.RequestLimit, err = getInt("REQUESTS_PER_MINUTE", 300); err != nil || s.RequestLimit < 1 {
		return errors.New("invalid REQUESTS_PER_MINUTE")
	}
	if s.LoginLimit, err = getInt("AUTH_REQUESTS_PER_MINUTE", 10); err != nil || s.LoginLimit < 1 {
		return errors.New("invalid AUTH_REQUESTS_PER_MINUTE")
	}
	if s.QueryTimeout, err = getDuration("REQUEST_TIMEOUT", 8*time.Second); err != nil || s.QueryTimeout <= 0 {
		return errors.New("invalid REQUEST_TIMEOUT")
	}
	return c.ValidateSecurity()
}
