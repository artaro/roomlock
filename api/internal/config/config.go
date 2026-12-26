// Package config loads service configuration from environment variables.
package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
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
	// KafkaBrokers are the seed brokers of spec 012 R16. Empty means unset:
	// the API then runs no outbox relay.
	KafkaBrokers []string
	// RedisAddr is the search cache's host:port (spec 013 R10). Empty means
	// unset: the API then searches Postgres every time.
	RedisAddr string
	// MetricsPort serves GET /metrics (spec 014 R14). Empty means unset: no
	// metrics port.
	MetricsPort string
}

// MaxKafkaBrokers is the most KAFKA_BROKERS entries accepted (spec 012 R16).
const MaxKafkaBrokers = 10

const asciiSpace = " \t\r\n\v\f"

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
	brokers, err := ParseKafkaBrokers(os.Getenv("KAFKA_BROKERS"))
	if err != nil {
		return Config{}, err
	}
	cfg.KafkaBrokers = brokers
	if cfg.RedisAddr, err = parseRedisAddr(os.Getenv("REDIS_ADDR")); err != nil {
		return Config{}, err
	}
	switch v := os.Getenv("COOKIE_SECURE"); v {
	case "", "true":
		cfg.CookieSecure = true
	case "false":
		cfg.CookieSecure = false
	default:
		return Config{}, fmt.Errorf("COOKIE_SECURE must be true or false, got %q", v)
	}
	if cfg.MetricsPort, err = parseMetricsPort(os.Getenv("METRICS_PORT")); err != nil {
		return Config{}, err
	}
	// Compared as numbers: PORT may be written 09464.
	if n, err := strconv.Atoi(cfg.Port); err == nil && strconv.Itoa(n) == cfg.MetricsPort {
		return Config{}, fmt.Errorf("METRICS_PORT %q: must be different from PORT", cfg.MetricsPort)
	}
	return cfg, nil
}

// Worker holds cmd/worker's settings. It reads no other variable (spec 012
// R16, spec 014 R14): COOKIE_SECURE and PORT are the API's.
type Worker struct {
	DatabaseURL     string
	KafkaBrokers    []string
	ShutdownTimeout time.Duration
	MetricsPort     string // as in Config; it also serves GET /healthz
}

// LoadWorker reads DATABASE_URL, then KAFKA_BROKERS, which the worker
// requires (R16), then METRICS_PORT.
func LoadWorker() (Worker, error) {
	w := Worker{DatabaseURL: os.Getenv("DATABASE_URL"), ShutdownTimeout: 15 * time.Second}
	if w.DatabaseURL == "" {
		return Worker{}, fmt.Errorf("DATABASE_URL is required")
	}
	brokers, err := ParseKafkaBrokers(os.Getenv("KAFKA_BROKERS"))
	if err != nil {
		return Worker{}, err
	}
	if len(brokers) == 0 {
		return Worker{}, fmt.Errorf("KAFKA_BROKERS is required")
	}
	w.KafkaBrokers = brokers
	if w.MetricsPort, err = parseMetricsPort(os.Getenv("METRICS_PORT")); err != nil {
		return Worker{}, err
	}
	return w, nil
}

// ParseKafkaBrokers checks a KAFKA_BROKERS value in spec 012 R16's order:
// empty means unset (nil, no error); then any ASCII whitespace; then more
// than MaxKafkaBrokers entries; then each entry left to right. A repeated
// entry is kept as it is.
func ParseKafkaBrokers(v string) ([]string, error) {
	if v == "" {
		return nil, nil
	}
	if strings.ContainsAny(v, asciiSpace) {
		return nil, fmt.Errorf("KAFKA_BROKERS must not contain whitespace")
	}
	entries := strings.Split(v, ",")
	if len(entries) > MaxKafkaBrokers {
		return nil, fmt.Errorf("KAFKA_BROKERS has %d entries, more than the limit of %d", len(entries), MaxKafkaBrokers)
	}
	for _, e := range entries {
		if err := checkHostPort(e); err != nil {
			return nil, fmt.Errorf("KAFKA_BROKERS entry %q: %w", e, err)
		}
	}
	return entries, nil
}

// parseRedisAddr checks a REDIS_ADDR value as spec 013 R10 says: empty means
// unset, then any ASCII whitespace, then the one host:port.
func parseRedisAddr(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if strings.ContainsAny(v, asciiSpace) {
		return "", fmt.Errorf("REDIS_ADDR must not contain whitespace")
	}
	if strings.Contains(v, ",") {
		return "", fmt.Errorf("REDIS_ADDR %q: must be one host:port, not a list", v)
	}
	if err := checkHostPort(v); err != nil {
		return "", fmt.Errorf("REDIS_ADDR %q: %w", v, err)
	}
	return v, nil
}

// parseMetricsPort checks a METRICS_PORT value (spec 014 R14): empty means
// unset, else a port as in KAFKA_BROKERS.
func parseMetricsPort(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if err := checkPort(v); err != nil {
		return "", fmt.Errorf("METRICS_PORT %q: %w", v, err)
	}
	return v, nil
}

func checkHostPort(e string) error {
	if e == "" {
		return fmt.Errorf("empty entry")
	}
	host, port, err := net.SplitHostPort(e)
	if err != nil {
		return err
	}
	if host == "" {
		return fmt.Errorf("empty host")
	}
	return checkPort(port)
}

func checkPort(port string) error {
	if port == "" || port[0] == '0' || strings.Trim(port, "0123456789") != "" {
		return fmt.Errorf("port must be a number from 1 to 65535 with no sign or leading zero")
	}
	if n, err := strconv.Atoi(port); err != nil || n > 65535 {
		return fmt.Errorf("port must be a number from 1 to 65535 with no sign or leading zero")
	}
	return nil
}

func getenv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
