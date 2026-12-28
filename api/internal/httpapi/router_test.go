package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/artaro/roomlock/api/internal/telemetry"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

// blockingPinger never answers until the caller gives up.
type blockingPinger struct{}

func (blockingPinger) Ping(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func jsonBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q is not JSON: %v", rec.Body, err)
	}
	return m
}

// Spec 001 R4: liveness does not depend on the database.
func TestHealth_R4_LivenessIgnoresDatabase(t *testing.T) {
	rec := get(t, NewRouter(Deps{Logger: quietLogger(), DB: fakePinger{err: errors.New("db down")}}), "/healthz")
	if rec.Code != http.StatusOK || jsonBody(t, rec)["status"] != "ok" {
		t.Fatalf("GET /healthz = %d %s, want 200 status=ok", rec.Code, rec.Body)
	}
}

// Spec 001 R5.
func TestHealth_R5_ReadyWhenDatabaseUp(t *testing.T) {
	rec := get(t, NewRouter(Deps{Logger: quietLogger(), DB: fakePinger{}}), "/readyz")
	b := jsonBody(t, rec)
	if rec.Code != http.StatusOK || b["status"] != "ready" || b["database"] != "up" {
		t.Fatalf("GET /readyz = %d %s, want 200 ready/up", rec.Code, rec.Body)
	}
}

// Spec 001 R6: a failing ping means not ready.
func TestHealth_R6_NotReadyWhenDatabaseDown(t *testing.T) {
	rec := get(t, NewRouter(Deps{Logger: quietLogger(), DB: fakePinger{err: errors.New("db down")}}), "/readyz")
	b := jsonBody(t, rec)
	if rec.Code != http.StatusServiceUnavailable || b["status"] != "unavailable" || b["database"] != "down" {
		t.Fatalf("GET /readyz = %d %s, want 503 unavailable/down", rec.Code, rec.Body)
	}
}

// Spec 001 R6: a ping that hangs is cut off at 2 seconds.
func TestHealth_R6_ReadinessTimesOutAfterTwoSeconds(t *testing.T) {
	start := time.Now()
	rec := get(t, NewRouter(Deps{Logger: quietLogger(), DB: blockingPinger{}}), "/readyz")
	took := time.Since(start)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if took < 1900*time.Millisecond || took > 3*time.Second {
		t.Fatalf("readiness took %v, want about 2s", took)
	}
}

// Spec 001 R7.
func TestRouter_R7_UnknownRouteIs404(t *testing.T) {
	if rec := get(t, NewRouter(Deps{Logger: quietLogger(), DB: fakePinger{}}), "/nope"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// Spec 001 R8: one JSON log line per request with the agreed fields.
func TestRouter_R8_LogsEachRequestAsJSON(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(telemetry.LogHandler(slog.NewJSONHandler(&buf, nil))) // spec 014 R7 adds request_id
	get(t, NewRouter(Deps{Logger: logger, DB: fakePinger{},
		Telemetry: telemetry.HTTPRequests(prometheus.NewRegistry(), sdktrace.NewTracerProvider())}), "/healthz")

	var line map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &line); err != nil {
		t.Fatalf("log output %q is not a single JSON line: %v", buf.String(), err)
	}
	for _, field := range []string{"method", "path", "status", "duration_ms", "request_id"} {
		if _, ok := line[field]; !ok {
			t.Errorf("log line missing %q: %s", field, buf.String())
		}
	}
	if line["path"] != "/healthz" || line["status"] != float64(200) || line["request_id"] == "" {
		t.Errorf("unexpected log values: %s", buf.String())
	}
}

// Spec 001 R9: a panicking handler returns 500 and the server keeps working.
func TestRouter_R9_RecoversFromPanics(t *testing.T) {
	h := NewRouter(Deps{Logger: quietLogger(), DB: fakePinger{}})
	r, ok := h.(chi.Router)
	if !ok {
		t.Fatal("NewRouter no longer returns a chi.Router; update this test")
	}
	r.Get("/boom", func(http.ResponseWriter, *http.Request) { panic("boom") })

	if rec := get(t, h, "/boom"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("panicking route = %d, want 500", rec.Code)
	}
	if rec := get(t, h, "/healthz"); rec.Code != http.StatusOK {
		t.Fatalf("request after panic = %d, want 200", rec.Code)
	}
}
