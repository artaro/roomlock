// Package config loads service configuration from environment variables.
package config

import (
	"fmt"
	"os"
	"time"
)

// Config holds runtime settings for the API service.
type Config struct {
	Port            string
	DatabaseURL     string
	ShutdownTimeout time.Duration
	// CookieSecure adds Secure to the session cookie (spec 008 R9). Only
	// local plain-HTTP setups turn it off.
	CookieSecure bool
}

// Load reads configuration from the environment, applying defaults where sensible.
func Load() (Config, error) {
	cfg := Config{
		Port:            getenv("PORT", "8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		ShutdownTimeout: 10 * time.Second,
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	switch v := os.Getenv("COOKIE_SECURE"); v {
	case "", "true":
		cfg.CookieSecure = true
	case "false":
		cfg.CookieSecure = false
	default:
		return Config{}, fmt.Errorf("COOKIE_SECURE must be true or false, got %q", v)
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
