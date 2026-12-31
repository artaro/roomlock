package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/artaro/roomlock/api/internal/auth"
	"github.com/artaro/roomlock/api/internal/telemetry"
)

const (
	callerTrace = "0af7651916cd43dd8448eb211c80319c"
	callerSpan  = "b7ad6b7169203331"
	traceparent = "00-" + callerTrace + "-" + callerSpan + "-01"
)

var requestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// logLines decodes a JSON log.
func logLines(t *testing.T, log string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for text := range strings.Lines(log) {
		var line map[string]any
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			t.Fatalf("log line %q: %v", text, err)
		}
		lines = append(lines, line)
	}
	return lines
}

// brokenSummary fails only where the admin page's own query runs.
type brokenSummary struct{ *fakeAuth }

func (brokenSummary) AdminSummary(context.Context, time.Time) (auth.AdminSummary, error) {
	return auth.AdminSummary{}, errDBDown
}

// Spec 014 R7: on every route, each log line written for a request carries the
// caller's trace ID, also when a dependency fails or a handler panics.
func TestLogs_R7_EveryLineHasTheRequestID(t *testing.T) {
	const search = searchPath + "Bangkok"
	creds := credsBody("admin@example.com", "validpassword12")
	// The session lookup fails, or it works and then the handler's own call fails.
	for _, sessions := range []bool{false, true} {
		logs := &lockedBuffer{}
		svc := newFakeAuth()
		svc.addUser("admin@example.com", "validpassword12", "admin")
		token := svc.addSession(t, "admin@example.com")
		signedOut := svc.addSession(t, "admin@example.com") // the other requests need theirs
		if !sessions {
			svc.err = errDBDown
		}
		router := NewRouter(Deps{
			Logger: slog.New(telemetry.LogHandler(slog.NewJSONHandler(logs, nil))),
			DB:     fakePinger{err: errDBDown}, Hotels: &fakeSearcher{err: errDBDown}, Auth: brokenSummary{svc},
			Holds: &fakeHolds{err: errDBDown}, Bookings: &fakeBookings{err: errDBDown},
			Experiments: &fakeExperiments{err: errDBDown},
			Now:         func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) },
			Telemetry:   telemetry.HTTPRequests(prometheus.NewRegistry(), sdktrace.NewTracerProvider()),
		}).(chi.Router)
		router.Get("/panic", func(http.ResponseWriter, *http.Request) { panic("boom") })

		// ownFailure: the route logs its own failure even while sessions work.
		requests := map[string]struct {
			q          req
			ownFailure bool
		}{
			"GET /healthz":               {req{method: "GET", path: "/healthz"}, false},
			"GET /readyz":                {req{method: "GET", path: "/readyz"}, true},
			"GET /panic":                 {req{method: "GET", path: "/panic"}, true},
			"GET /hotels":                {req{method: "GET", path: search}, true},
			"GET /hotels/{id}":           {req{method: "GET", path: "/hotels/7"}, true},
			"POST /auth/signup":          {req{method: "POST", path: "/auth/signup", body: creds}, false}, // 409 with working sessions
			"POST /auth/login":           {req{method: "POST", path: "/auth/login", body: creds}, false},
			"POST /auth/logout":          {authed("POST", "/auth/logout", signedOut), false},
			"GET /auth/me":               {authed("GET", "/auth/me", token), false},
			"GET /admin/summary":         {authed("GET", "/admin/summary", token), true},
			"POST /holds/":               {postHold(token, holdBody, key("k")), true},
			"GET /holds/{id}":            {authed("GET", "/holds/11", token), true},
			"POST /holds/{id}/release":   {authed("POST", "/holds/11/release", token), true},
			"POST /bookings/":            {postBooking(token, bookingBody, key("k")), true},
			"GET /bookings/":             {authed("GET", "/bookings", token), true},
			"GET /bookings/{id}":         {authed("GET", "/bookings/11", token), true},
			"POST /bookings/{id}/cancel": {authed("POST", "/bookings/11/cancel", token), true},

			"GET /experiments/assignments":         {assignments(testVisitor), true},
			"DELETE /experiments/visitor":          {unlink(testVisitor), true},
			"POST /experiments/{key}/exposures":    {expose("price-display", testVisitor), true},
			"POST /admin/experiments":              {postExperiment(token, experimentBody), true},
			"POST /admin/experiments/plan":         {postPlan(token, experimentBody), false}, // it asks the database for nothing
			"GET /admin/experiments":               {authed("GET", "/admin/experiments", token), true},
			"POST /admin/experiments/{key}/stop":   {authed("POST", "/admin/experiments/price-display/stop", token), true},
			"GET /admin/experiments/{key}/results": {authed("GET", "/admin/experiments/price-display/results", token), true},
		}
		if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			route = method + " " + route
			c, ok := requests[route]
			if !ok {
				t.Errorf("no request for the route %s: add one", route)
				return nil
			}
			if c.q.header == nil {
				c.q.header = http.Header{}
			}
			c.q.header.Set("Traceparent", traceparent)
			before := len(logs.String())
			c.q.do(router)
			lines := logLines(t, logs.String()[before:])

			want := 1 // the request line
			if c.ownFailure || (!sessions && route != "GET /healthz") {
				want = 2
			}
			if len(lines) != want {
				t.Errorf("%s, sessions work: %v: %d log lines, want %d: %v", route, sessions, len(lines), want, lines)
			}
			for _, line := range lines {
				id, _ := line["request_id"].(string)
				if strings.HasSuffix(route, "z") { // health checks belong to no trace, so they get an ID of their own
					if !requestID.MatchString(id) || id == callerTrace {
						t.Errorf("%s: request_id %q, want a new one", route, id)
					}
				} else if id != callerTrace {
					t.Errorf("%s, sessions work: %v: line %q has request_id %q, want the caller's", route, sessions, line["msg"], id)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// Spec 014 R7: a valid traceparent is continued; a missing or bad one gives the
// request a new ID and changes nothing else.
func TestTrace_R7_BadTraceparentStartsNew(t *testing.T) {
	for _, c := range []struct {
		name  string
		sent  []string
		valid bool
	}{
		{"valid", []string{traceparent}, true},
		{"missing", nil, false},
		{"empty", []string{""}, false},
		{"malformed", []string{strings.Replace(traceparent, "0af", "xyz", 1)}, false},
		{"all zeros", []string{"00-" + strings.Repeat("0", 32) + "-" + callerSpan + "-01"}, false},
		{"repeated", []string{traceparent, traceparent}, false},
		{"too long", []string{"01" + traceparent[2:] + "-" + strings.Repeat("a", 4000)}, false}, // a later version may add fields
	} {
		t.Run(c.name, func(t *testing.T) {
			logs, spans := &lockedBuffer{}, tracetest.NewSpanRecorder()
			h := NewRouter(Deps{
				Logger: slog.New(telemetry.LogHandler(slog.NewJSONHandler(logs, nil))),
				DB:     fakePinger{}, Hotels: &fakeSearcher{},
				Telemetry: telemetry.HTTPRequests(prometheus.NewRegistry(),
					sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))),
			})
			for range 2 {
				rec := req{method: "GET", path: "/hotels/7", header: http.Header{"Traceparent": c.sent}}.do(h)
				if rec.Code != http.StatusOK {
					t.Errorf("status %d, want 200", rec.Code)
				}
			}
			lines, ended := logLines(t, logs.String()), spans.Ended()
			if len(lines) != 2 || len(ended) != 2 {
				t.Fatalf("%d lines and %d spans, want 2 and 2", len(lines), len(ended))
			}
			for i, span := range ended {
				id, _ := lines[i]["request_id"].(string)
				if id != span.SpanContext().TraceID().String() {
					t.Errorf("request_id %q isn't the trace ID %s", id, span.SpanContext().TraceID())
				}
				if span.Name() != "GET /hotels/{id}" {
					t.Errorf("span %q, want GET /hotels/{id}", span.Name())
				}
				if c.valid && (id != callerTrace || span.Parent().SpanID().String() != callerSpan) {
					t.Errorf("trace %s under span %s, want the caller's", id, span.Parent().SpanID())
				}
				if !c.valid && (!requestID.MatchString(id) || id == callerTrace || span.Parent().IsValid()) {
					t.Errorf("trace %q under span %s, want a new trace", id, span.Parent().SpanID())
				}
			}
			if !c.valid && lines[0]["request_id"] == lines[1]["request_id"] {
				t.Error("two requests share one ID")
			}
		})
	}
}

// Spec 014 R7: a panic is one log line with its stack, not text on stderr.
func TestLogs_R7_PanicIsOneLine(t *testing.T) {
	logs := &lockedBuffer{}
	r := NewRouter(Deps{Logger: slog.New(slog.NewJSONHandler(logs, nil)), DB: fakePinger{}}).(chi.Router)
	r.Get("/panic", func(http.ResponseWriter, *http.Request) { panic(errors.New("boom")) })
	if rec := get(t, r, "/panic"); rec.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", rec.Code)
	}
	line := logLines(t, logs.String())[0]
	stack, _ := line["stack"].(string)
	if line["msg"] != "panic" || line["level"] != "ERROR" || line["err"] != "boom" || !strings.Contains(stack, "tracing_test.go") {
		t.Errorf("first line %v, want the panic and where it happened", line)
	}
}
