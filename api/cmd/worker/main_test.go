package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// Spec 012 R16: the worker requires KAFKA_BROKERS, checks it after
// DATABASE_URL and reads no other variable. main exits with status 1 on any
// error that run returns.
func TestWorker_R16_RequiresKafkaBrokers(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	for _, c := range []struct {
		name, db, brokers string
		unsetBrokers      bool
		want              string
	}{
		{name: "unset", db: "postgres://x", unsetBrokers: true, want: "KAFKA_BROKERS is required"},
		{name: "empty", db: "postgres://x", brokers: "", want: "KAFKA_BROKERS is required"},
		{name: "whitespace only", db: "postgres://x", brokers: "   ", want: "KAFKA_BROKERS must not contain whitespace"},
		{name: "bad entry", db: "postgres://x", brokers: "redpanda", want: `KAFKA_BROKERS entry "redpanda"`},
		{name: "both missing", db: "", unsetBrokers: true, want: "DATABASE_URL is required"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", c.db)
			t.Setenv("KAFKA_BROKERS", c.brokers)
			if c.unsetBrokers {
				if err := os.Unsetenv("KAFKA_BROKERS"); err != nil {
					t.Fatal(err)
				}
			}
			// The API's variables must not matter to the worker.
			t.Setenv("COOKIE_SECURE", "not-a-bool")
			t.Setenv("PORT", "x")
			err := run(context.Background(), logger)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("run: %v, want an error containing %q", err, c.want)
			}
		})
	}
}
