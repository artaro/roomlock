package config

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// Spec 001 R1.
func TestConfig_R1_RequiresDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error when DATABASE_URL is empty")
	}
}

// Spec 001 R2.
func TestConfig_R2_DefaultPort(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("PORT", "") // empty counts as unset
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Port != "8080" {
		t.Errorf("Port = %q, want 8080", cfg.Port)
	}
}

// Spec 001 R2: an explicit PORT is used as given.
func TestConfig_R2_ExplicitPort(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("PORT", "9090")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9090" {
		t.Errorf("Port = %q, want 9090", cfg.Port)
	}
}

// Spec 008 R9: COOKIE_SECURE defaults to true; only "true" and "false" are accepted.
func TestConfig_R9_CookieSecureParsing(t *testing.T) {
	cases := []struct {
		value   string
		unset   bool
		want    bool
		wantErr bool
	}{
		{unset: true, want: true},
		{value: "", want: true},
		{value: "true", want: true},
		{value: "false", want: false},
		{value: "TRUE", wantErr: true},
		{value: "1", wantErr: true},
		{value: "no", wantErr: true},
		{value: " true", wantErr: true},
	}
	for _, c := range cases {
		t.Setenv("DATABASE_URL", "postgres://x")
		if c.unset {
			t.Setenv("COOKIE_SECURE", "") // registers a restore, then unset below
			if err := os.Unsetenv("COOKIE_SECURE"); err != nil {
				t.Fatal(err)
			}
		} else {
			t.Setenv("COOKIE_SECURE", c.value)
		}
		cfg, err := Load()
		if c.wantErr {
			if err == nil {
				t.Errorf("COOKIE_SECURE=%q: expected a startup error", c.value)
			}
			continue
		}
		if err != nil {
			t.Errorf("COOKIE_SECURE=%q (unset=%v): %v", c.value, c.unset, err)
			continue
		}
		if cfg.CookieSecure != c.want {
			t.Errorf("COOKIE_SECURE=%q (unset=%v): CookieSecure = %v, want %v", c.value, c.unset, cfg.CookieSecure, c.want)
		}
	}
}

// Spec 012 R16: KAFKA_BROKERS is checked after DATABASE_URL, in R16's order,
// and the error names the variable and the first bad entry or the limit.
func TestConfig_R16_KafkaBrokers(t *testing.T) {
	eleven := "a:1,a:2,a:3,a:4,a:5,a:6,a:7,a:8,a:9,a:10,a:11"
	ten := "a:1,a:2,a:3,a:4,a:5,a:6,a:7,a:8,a:9,a:10"
	accepted := []struct {
		value string
		want  []string
	}{
		{"", nil},
		{"redpanda:9092", []string{"redpanda:9092"}},
		{"localhost:19092", []string{"localhost:19092"}},
		{"[::1]:9092", []string{"[::1]:9092"}},
		{"redpanda:65535", []string{"redpanda:65535"}},
		{"redpanda:1", []string{"redpanda:1"}},
		{"redpanda:9092,redpanda:9092", []string{"redpanda:9092", "redpanda:9092"}},
		{ten, strings.Split(ten, ",")},
	}
	for _, c := range accepted {
		t.Setenv("DATABASE_URL", "postgres://x")
		t.Setenv("KAFKA_BROKERS", c.value)
		cfg, err := Load()
		if err != nil {
			t.Errorf("KAFKA_BROKERS=%q: %v", c.value, err)
			continue
		}
		if !slices.Equal(cfg.KafkaBrokers, c.want) {
			t.Errorf("KAFKA_BROKERS=%q: got %q, want %q", c.value, cfg.KafkaBrokers, c.want)
		}
	}

	refused := []struct {
		value string
		names string // what the error must name besides KAFKA_BROKERS
	}{
		{"redpanda", `"redpanda"`},
		{"redpanda:0", `"redpanda:0"`},
		{"redpanda:65536", `"redpanda:65536"`},
		{"redpanda:x", `"redpanda:x"`},
		{"redpanda:+9092", `"redpanda:+9092"`},
		{"redpanda:09092", `"redpanda:09092"`},
		{":9092", `":9092"`},
		{"a:1,,b:2", `""`},
		{"a:1,", `""`},
		{"a:1, b:2", "whitespace"},
		{"a:1\tb:2", "whitespace"},
		{"a:1\r\n", "whitespace"},
		{"   ", "whitespace"},
		{eleven, "limit of 10"},
		// Check order: whitespace before the entry count, the count before
		// the entries, and the first bad entry from the left.
		{eleven + ", ", "whitespace"},
		{"x," + eleven, "limit of 10"},
		{"a:0,b:x", `"a:0"`},
	}
	for _, c := range refused {
		t.Setenv("DATABASE_URL", "postgres://x")
		t.Setenv("KAFKA_BROKERS", c.value)
		_, err := Load()
		if err == nil {
			t.Errorf("KAFKA_BROKERS=%q: expected a startup error", c.value)
			continue
		}
		if !strings.Contains(err.Error(), "KAFKA_BROKERS") || !strings.Contains(err.Error(), c.names) {
			t.Errorf("KAFKA_BROKERS=%q: error %q should name KAFKA_BROKERS and %s", c.value, err, c.names)
		}
	}

	// DATABASE_URL is checked first, so a process missing both reports it.
	t.Setenv("DATABASE_URL", "")
	t.Setenv("KAFKA_BROKERS", "bad")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("both missing or bad: %v, want the DATABASE_URL error", err)
	}
}

// Spec 013 R10: REDIS_ADDR is optional, one host:port, and checked after
// KAFKA_BROKERS; the error names it.
func TestLoad_R10_RedisAddr(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("KAFKA_BROKERS", "")
	t.Setenv("REDIS_ADDR", "") // registers a restore, then unset below
	if err := os.Unsetenv("REDIS_ADDR"); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(); err != nil || cfg.RedisAddr != "" {
		t.Errorf("unset: %q, %v; want no address and no error", cfg.RedisAddr, err)
	}
	for _, v := range []string{"", "redis:6379", "localhost:1", "[::1]:65535"} {
		t.Setenv("REDIS_ADDR", v)
		if cfg, err := Load(); err != nil || cfg.RedisAddr != v {
			t.Errorf("REDIS_ADDR=%q: got %q, %v", v, cfg.RedisAddr, err)
		}
	}
	for _, c := range []struct{ value, names string }{
		{" ", "whitespace"},
		{"redis:6379\n", "whitespace"},
		{"redis :x", "whitespace"}, // before the port
		{"redis", `"redis"`},
		{":6379", "empty host"},
		{"redis:", "port must be"},
		{"redis:0", "port must be"},
		{"redis:65536", "port must be"},
		{"redis:06379", "port must be"},
		{"a:6379,b:6379", "not a list"},
		{"a,b:6379", "not a list"},
		{"redis://redis:6379", "too many colons"},
	} {
		t.Setenv("REDIS_ADDR", c.value)
		_, err := Load()
		if err == nil {
			t.Errorf("REDIS_ADDR=%q: expected a startup error", c.value)
			continue
		}
		if !strings.Contains(err.Error(), "REDIS_ADDR") || !strings.Contains(err.Error(), c.names) {
			t.Errorf("REDIS_ADDR=%q: error %q should name REDIS_ADDR and say %s", c.value, err, c.names)
		}
	}

	t.Setenv("KAFKA_BROKERS", "bad")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "KAFKA_BROKERS") {
		t.Errorf("both bad: %v, want the KAFKA_BROKERS error", err)
	}
}

// Spec 014 R14: METRICS_PORT is optional, a port as in KAFKA_BROKERS, and
// different from the API's PORT. OTEL_EXPORTER_OTLP_ENDPOINT is optional, a URL
// with nothing after its host. They are checked last, in that order; the error
// names the variable.
func TestLoad_R14_Telemetry(t *testing.T) {
	loadAPI := func() (string, error) { cfg, err := Load(); return cfg.MetricsPort, err }
	loadWorker := func() (string, error) { cfg, err := LoadWorker(); return cfg.MetricsPort, err }
	loadEndpoint := map[string]func() (string, error){
		"api":    func() (string, error) { cfg, err := Load(); return cfg.TraceEndpoint, err },
		"worker": func() (string, error) { cfg, err := LoadWorker(); return cfg.TraceEndpoint, err },
	}
	for name, load := range map[string]func() (string, error){"api": loadAPI, "worker": loadWorker} {
		t.Setenv("DATABASE_URL", "postgres://x")
		t.Setenv("KAFKA_BROKERS", "redpanda:9092")
		t.Setenv("REDIS_ADDR", "")
		t.Setenv("COOKIE_SECURE", "")
		t.Setenv("PORT", "8080")
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
		t.Setenv("METRICS_PORT", "") // registers a restore, then unset below
		if err := os.Unsetenv("METRICS_PORT"); err != nil {
			t.Fatal(err)
		}
		if port, err := load(); err != nil || port != "" {
			t.Errorf("%s, unset: %q, %v; want no port and no error", name, port, err)
		}
		for _, v := range []string{"", "1", "9464", "65535"} {
			t.Setenv("METRICS_PORT", v)
			if port, err := load(); err != nil || port != v {
				t.Errorf("%s, METRICS_PORT=%q: got %q, %v", name, v, port, err)
			}
		}
		for _, v := range []string{" ", "9464 ", "0", "65536", "99999999999999999999", "-1", "+9464", "09464", "http", ":9464"} {
			t.Setenv("METRICS_PORT", v)
			if _, err := load(); err == nil || !strings.Contains(err.Error(), "METRICS_PORT") {
				t.Errorf("%s, METRICS_PORT=%q: %v, want an error naming it", name, v, err)
			}
		}
		const endpoint = "OTEL_EXPORTER_OTLP_ENDPOINT"
		t.Setenv("METRICS_PORT", "")
		t.Setenv(endpoint, "") // registers a restore, then unset below
		if err := os.Unsetenv(endpoint); err != nil {
			t.Fatal(err)
		}
		if got, err := loadEndpoint[name](); err != nil || got != "" {
			t.Errorf("%s, no endpoint: %q, %v; want none and no error", name, got, err)
		}
		for _, v := range []string{"", "http://tempo:4318", "https://tempo.example.com", "http://127.0.0.1:1", "http://[::1]:65535", "http://[::1]"} {
			t.Setenv(endpoint, v)
			if got, err := loadEndpoint[name](); err != nil || got != v {
				t.Errorf("%s, endpoint %q: got %q, %v", name, v, got, err)
			}
		}
		for _, v := range []string{
			" ", " http://tempo:4318", "http://tempo:4318 ", "tempo:4318", "tempo", "//tempo:4318", "ftp://tempo", "http://", "http://:4318",
			"http://tempo:", "http://tempo:0", "http://tempo:65536", "http://tempo:x", "http://[::1]:0", "http://tempo:4318/", "http://tempo:4318/v1/traces",
			"http://tempo:4318?", "http://tempo:4318?a=b", "http://tempo:4318#a", "http://guest@tempo:4318", "http://guest:hunter2@tempo:4318",
			"http://guest:hunter2@tempo:x",
		} {
			t.Setenv(endpoint, v)
			_, err := load()
			if err == nil || !strings.Contains(err.Error(), endpoint) {
				t.Errorf("%s, endpoint %q: %v, want an error naming it", name, v, err)
			} else if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("%s: the error shows the password: %v", name, err)
			}
		}
		// Both bad: the variables before are reported first.
		t.Setenv("METRICS_PORT", "0")
		if _, err := load(); err == nil || !strings.Contains(err.Error(), "METRICS_PORT") {
			t.Errorf("%s, both of them bad: %v, want the METRICS_PORT error", name, err)
		}
		t.Setenv("KAFKA_BROKERS", "bad")
		if _, err := load(); err == nil || !strings.Contains(err.Error(), "KAFKA_BROKERS") {
			t.Errorf("%s, both bad: %v, want the KAFKA_BROKERS error", name, err)
		}
	}

	t.Setenv("KAFKA_BROKERS", "redpanda:9092")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	for _, c := range []struct{ port, metricsPort string }{{"9464", "9464"}, {"09464", "9464"}, {"", "8080"}} {
		t.Setenv("PORT", c.port)
		t.Setenv("METRICS_PORT", c.metricsPort)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "METRICS_PORT") {
			t.Errorf("PORT=%q, METRICS_PORT=%q: %v, want an error naming METRICS_PORT", c.port, c.metricsPort, err)
		}
		if _, err := LoadWorker(); err != nil { // it has no other port
			t.Errorf("worker, PORT=%q, METRICS_PORT=%q: %v", c.port, c.metricsPort, err)
		}
	}
	t.Setenv("COOKIE_SECURE", "bad")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "COOKIE_SECURE") {
		t.Errorf("both bad: %v, want the COOKIE_SECURE error", err)
	}
}
