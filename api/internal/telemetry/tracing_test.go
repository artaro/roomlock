package telemetry

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

type brokenExporter struct{ sdktrace.SpanExporter }

func (brokenExporter) ExportSpans(context.Context, []sdktrace.ReadOnlySpan) error {
	return errors.New("tempo is down")
}

// Spec 014 R13: failing to send is one warning a minute, and never an error
// that the SDK would print itself.
func TestTelemetry_R13_WarnsOnceAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		e := &quietExporter{SpanExporter: brokenExporter{}, logger: slog.New(slog.NewTextHandler(&log, nil))}
		for second := range 125 { // tries at 0 s to 124 s, so warnings at 0, 60 and 120 s
			if err := e.ExportSpans(t.Context(), nil); err != nil {
				t.Fatalf("after %d s: %v, want no error for the SDK", second, err)
			}
			time.Sleep(time.Second)
		}
		if n := strings.Count(log.String(), "level=WARN"); n != 3 || strings.Count(log.String(), "\n") != 3 {
			t.Errorf("%d warnings in 125 s, want 3:\n%s", n, log.String())
		}
	})
}
