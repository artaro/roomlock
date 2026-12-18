package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// Spec 012 R16: with KAFKA_BROKERS unset the API starts no relay and logs
// "outbox relay disabled" once, as a warning.
func TestAPI_R16_NoBrokersNoRelay(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	var wg sync.WaitGroup
	// A nil pool: starting a relay would need it, so this also shows none starts.
	if err := startRelay(context.Background(), &wg, nil, nil, logger); err != nil {
		t.Fatal(err)
	}
	wg.Wait() // returns at once: nothing was added

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("log lines: %q, want one", lines)
	}
	var line struct{ Level, Msg string }
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
		t.Fatal(err)
	}
	if line.Level != "WARN" || line.Msg != "outbox relay disabled" {
		t.Errorf("log line %+v, want WARN outbox relay disabled", line)
	}
}
