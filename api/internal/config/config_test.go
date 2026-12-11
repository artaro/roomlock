package config

import (
	"os"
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
