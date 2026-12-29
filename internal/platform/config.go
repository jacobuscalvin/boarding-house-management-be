package platform

import (
	"os"
	"strings"
	"time"
)

// Config contains process-level settings. Secrets and the database URL are
// injected through the environment and are never committed to the repository.
type Config struct {
	HTTPAddr       string
	DatabaseURL    string
	CookieName     string
	CookieSecure   bool
	SessionTTL     time.Duration
	SessionIdleTTL time.Duration
	AppTimezone    *time.Location
}

func LoadConfig() (Config, error) {
	tzName := envOr("APP_TIMEZONE", "Asia/Jakarta")
	tz, err := time.LoadLocation(tzName)
	if err != nil {
		return Config{}, err
	}
	ttl, err := time.ParseDuration(envOr("SESSION_TTL", "24h"))
	if err != nil {
		return Config{}, err
	}
	idle, err := time.ParseDuration(envOr("SESSION_IDLE_TTL", "8h"))
	if err != nil {
		return Config{}, err
	}
	return Config{
		HTTPAddr:       envOr("APP_ADDR", ":8080"),
		DatabaseURL:    os.Getenv("DATABASE_URL"),
		CookieName:     envOr("COOKIE_NAME", "bhm_session"),
		CookieSecure:   strings.EqualFold(os.Getenv("COOKIE_SECURE"), "true"),
		SessionTTL:     ttl,
		SessionIdleTTL: idle,
		AppTimezone:    tz,
	}, nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
