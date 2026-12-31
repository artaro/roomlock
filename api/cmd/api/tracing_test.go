package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

const (
	callerTrace = "0af7651916cd43dd8448eb211c80319c"
	callerSpan  = "b7ad6b7169203331"
	traceparent = "00-" + callerTrace + "-" + callerSpan + "-01"
)

// redisAddr is the test Redis, or skips the test.
func redisAddr(t *testing.T) string {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		if os.Getenv("REDIS_REQUIRED") == "1" {
			t.Fatal("REDIS_REQUIRED=1 but TEST_REDIS_ADDR is not set")
		}
		t.Skip("TEST_REDIS_ADDR not set")
	}
	return addr
}

// addRoom creates a hotel with one room type that is free for a year from
// today, and returns the room type's ID.
func addRoom(t *testing.T, conn *pgx.Conn, hotel, city string) (roomType int64) {
	t.Helper()
	if err := conn.QueryRow(context.Background(), `
		WITH h AS (
			INSERT INTO hotels (name, city, stars) VALUES ($1, $2, 4) RETURNING id
		), rt AS (
			INSERT INTO room_types (hotel_id, name, capacity, base_price)
			SELECT id, 'Room', 2, 100 FROM h RETURNING id
		), nights AS (
			INSERT INTO inventory (room_type_id, night, total, price)
			SELECT rt.id, current_date + n, 5, 100 FROM rt, generate_series(0, 365) n
		)
		SELECT id FROM rt`, hotel, city).Scan(&roomType); err != nil {
		t.Fatal(err)
	}
	return roomType
}

// visitor sends requests to an API with one session.
type visitor struct {
	t      *testing.T
	api    *apiProcess
	header http.Header // sent with every request
	cookie *http.Cookie

	answers strings.Builder // every response's headers and body
}

func (v *visitor) send(method, path, body string) (status int, answer string) {
	v.t.Helper()
	r, err := http.NewRequest(method, v.api.url+path, strings.NewReader(body))
	if err != nil {
		v.t.Fatal(err)
	}
	for name, values := range v.header {
		r.Header[name] = values
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if v.cookie != nil {
		r.AddCookie(v.cookie)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		v.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		v.t.Fatal(err)
	}
	for _, c := range res.Cookies() {
		v.cookie = c
	}
	fmt.Fprintln(&v.answers, res.Header, string(b))
	return res.StatusCode, string(b)
}

// create sends a POST that must work and returns the new row's ID.
func (v *visitor) create(path, body string) int64 {
	v.t.Helper()
	status, answer := v.send(http.MethodPost, path, body)
	var got struct{ Data struct{ ID int64 } }
	if err := json.Unmarshal([]byte(answer), &got); err != nil || status != http.StatusCreated {
		v.t.Fatalf("POST %s: %d %s", path, status, answer)
	}
	return got.Data.ID
}

func night(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }

func searchPath(city string) string {
	return "/hotels?guests=2&checkIn=" + night(7) + "&checkOut=" + night(9) + "&city=" + city
}

// waitFor waits until the query, which returns a boolean, says true.
func waitFor(t *testing.T, conn *pgx.Conn, what, query string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var done bool
		if err := conn.QueryRow(context.Background(), query).Scan(&done); err != nil {
			t.Fatal(err)
		}
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not after 20 s: %s", what)
		}
	}
}

// Spec 014 R11: health checks, a scrape, every sweep and the relay make no
// spans, with Redis on. A request does, down to Redis and Postgres.
func TestTrace_R11_BackgroundWorkMakesNoTraces(t *testing.T) {
	redis := redisAddr(t)
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	city := "city-" + strings.ToLower(rand.Text())
	roomType := addRoom(t, conn, "Hotel", city)
	// Work for each task: an ended session, a hold to expire (its city is then
	// told to Redis), and a payment to finish, whose event the relay publishes.
	if _, err := conn.Exec(context.Background(), `
		WITH u AS (
			INSERT INTO users (email, password_hash) VALUES ('guest@trace.test', 'x') RETURNING id
		), s AS (
			INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
			SELECT decode(repeat('ab', 32), 'hex'), id, now() - interval '2 days', now() - interval '1 day' FROM u
		), h AS (
			INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
			SELECT u.id, $1::bigint, current_date + 20, current_date + 21, 2, 100, v.status, v.status, now() - interval '1 hour', now() - interval '30 minutes'
			FROM u, (VALUES ('active'), ('booked')) v (status) RETURNING id, user_id, status
		)
		INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation, idempotency_key, next_attempt_at, created_at)
		SELECT user_id, id, 'pending', 'pm_card_ok', 100, false, 'k', now() - interval '1 minute', now() - interval '1 hour'
		FROM h WHERE status = 'booked'`, roomType); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(context.Background(),
		`UPDATE inventory SET held = 2 WHERE room_type_id = $1 AND night = current_date + 20`, roomType); err != nil {
		t.Fatal(err)
	}
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, events.Topic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)

	tempo, metricsPort := telemetrytest.NewReceiver(t), freePort(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", tempo.URL)
	t.Setenv("METRICS_PORT", metricsPort)
	api := runAPI(t, databaseURL, redis, strings.Join(cluster.ListenAddrs(), ","))
	waitFor(t, conn, "every task did its work", `
		SELECT NOT EXISTS (SELECT 1 FROM sessions)
			AND NOT EXISTS (SELECT 1 FROM holds WHERE status = 'active')
			AND EXISTS (SELECT 1 FROM outbox_events WHERE published_at IS NOT NULL AND traceparent IS NULL)`)
	for _, url := range []string{api.url + "/healthz", api.url + "/readyz", "http://127.0.0.1:" + metricsPort + "/metrics"} {
		if got := status(t, url); got != http.StatusOK {
			t.Errorf("%s: %d, want 200", url, got)
		}
	}
	v := &visitor{t: t, api: api, header: http.Header{"Traceparent": {traceparent}}}
	if code, answer := v.send(http.MethodGet, searchPath(city), ""); code != http.StatusOK {
		t.Fatalf("search: %d %s", code, answer)
	}
	api.stop() // sends every span that is left

	parents := map[string]string{} // by span name
	var request string
	for _, s := range tempo.Spans() {
		if s.TraceID != callerTrace {
			t.Errorf("span %q belongs to no request", s.Name)
		}
		if s.Service != "api" {
			t.Errorf("span %q is from service %q, want api", s.Name, s.Service)
		}
		parents[s.Name] = s.ParentID
		if s.Name == "GET /hotels" {
			request = s.ID
		}
	}
	if request == "" || parents["GET /hotels"] != callerSpan {
		t.Errorf("the request's span is %q under %q, want one under the caller's", request, parents["GET /hotels"])
	}
	for _, name := range []string{"mget", "WITH"} {
		if parent, ok := parents[name]; !ok || parent != request {
			t.Errorf("span %q: present %v, under %q; want it under the request", name, ok, parent)
		}
	}
}

// Spec 014 R7: the search cache logs a failure with the ID of the request that
// met it, also when no traces are sent.
func TestLogs_R7_SearchCacheLines(t *testing.T) {
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	api := runAPI(t, databaseURL, "127.0.0.1:"+freePort(t), "") // no Redis there
	v := &visitor{t: t, api: api, header: http.Header{"Traceparent": {traceparent}}}
	if code, answer := v.send(http.MethodGet, searchPath("Bangkok"), ""); code != http.StatusOK {
		t.Fatalf("search: %d %s", code, answer)
	}
	api.stop()
	for _, msg := range []string{"search cache failing, searching Postgres instead", "request"} {
		if lines := api.logs.lines(t, msg); len(lines) != 1 || lines[0].RequestID != callerTrace {
			t.Errorf("%q: %+v, want one line with the caller's trace ID", msg, lines)
		}
	}
}

// Spec 014 R12: no log line, metric or span holds a private value. Spec 015
// R18 adds the visitor ID, which no event or response holds either.
func TestTelemetry_R12_NoPrivateValues(t *testing.T) {
	redis := redisAddr(t)
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	const (
		email    = "very.private@secret-mail.test"
		password = "correct horse battery"
		address  = "203.0.113.77"
		method   = "pm_card_ok"
		person   = "7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34" // the visitor ID
	)
	hotel, city := "hotel-"+rand.Text(), "city-"+strings.ToLower(rand.Text())
	roomType := addRoom(t, conn, hotel, city)
	tempo, metricsPort := telemetrytest.NewReceiver(t), freePort(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", tempo.URL)
	t.Setenv("METRICS_PORT", metricsPort)
	api := runAPI(t, databaseURL, redis, "")
	v := &visitor{t: t, api: api, header: http.Header{"X-Real-Ip": {address}, "X-Visitor-Id": {person}}}

	account := fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)
	v.create("/auth/signup", account)
	secrets := []string{email, "secret-mail", password, address, method, hotel, city, "roomlock_session", v.cookie.Value, person}
	for _, c := range []struct {
		path, body string
		want       int
	}{
		{"/auth/signup", account, http.StatusConflict}, // Postgres names the value it refuses
		{"/auth/login", strings.Replace(account, password, password+"!", 1), http.StatusUnauthorized},
		{"/auth/login", account, http.StatusOK},
	} {
		if code, answer := v.send(http.MethodPost, c.path, c.body); code != c.want {
			t.Fatalf("POST %s: %d %s, want %d", c.path, code, answer, c.want)
		}
	}
	secrets = append(secrets, v.cookie.Value)
	key := func() {
		k := rand.Text()
		v.header.Set("Idempotency-Key", k)
		secrets = append(secrets, k)
	}
	key()
	hold := v.create("/holds", fmt.Sprintf(`{"roomTypeId":%d,"checkIn":%q,"checkOut":%q,"guests":2}`, roomType, night(7), night(9)))
	key()
	booking := v.create("/bookings", fmt.Sprintf(`{"holdId":%d,"paymentMethod":%q}`, hold, method))
	for range 2 { // the first stores the page in Redis, the second reads it
		if code, answer := v.send(http.MethodGet, searchPath(city), ""); code != http.StatusOK || !strings.Contains(answer, hotel) {
			t.Fatalf("search: %d %s", code, answer)
		}
	}
	if code, answer := v.send(http.MethodPost, fmt.Sprintf("/bookings/%d/cancel", booking), ""); code != http.StatusOK {
		t.Fatalf("cancel: %d %s", code, answer)
	}
	// Spec 015: every new call, each with a success and a refusal.
	if _, err := conn.Exec(context.Background(), `UPDATE users SET role = 'admin'`); err != nil {
		t.Fatal(err)
	}
	const experiment = `{"key":"price-display","description":"d","treatmentPercent":50,"baselineBps":1000,"minimumEffectBps":200}`
	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "/admin/experiments", experiment, http.StatusCreated},
		{http.MethodPost, "/admin/experiments", experiment, http.StatusConflict},
		{http.MethodGet, "/experiments/assignments", "", http.StatusOK},
		{http.MethodPost, "/experiments/price-display/exposures", "", http.StatusNoContent},
		{http.MethodPost, "/experiments/price-display/exposures", "", http.StatusNoContent}, // Postgres meets the ID again
		{http.MethodPost, "/experiments/unknown/exposures", "", http.StatusNotFound},
		{http.MethodGet, "/admin/experiments", "", http.StatusOK},
		{http.MethodGet, "/admin/experiments/price-display/results", "", http.StatusOK},
		{http.MethodGet, "/admin/experiments/unknown/results", "", http.StatusNotFound},
		{http.MethodPost, "/admin/experiments/price-display/stop", "", http.StatusOK},
		{http.MethodPost, "/experiments/price-display/exposures", "", http.StatusConflict},
	} {
		if code, answer := v.send(c.method, c.path, c.body); code != c.want {
			t.Fatalf("%s %s: %d %s, want %d", c.method, c.path, code, answer, c.want)
		}
	}
	v.header.Set("X-Visitor-Id", person+" ,"+person) // refused, and not repeated in the answer
	if code, answer := v.send(http.MethodGet, "/experiments/assignments", ""); code != http.StatusBadRequest {
		t.Fatalf("two visitors: %d %s", code, answer)
	}
	var stored int
	var eventText string
	if err := conn.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM bookings WHERE visitor_id = $1) + (SELECT count(*) FROM experiment_exposures WHERE visitor_id = $1),
		       (SELECT string_agg(o::text, ' ') FROM outbox_events o)`, person).Scan(&stored, &eventText); err != nil {
		t.Fatal(err)
	}
	if stored != 2 {
		t.Errorf("the visitor ID is in %d rows, want a booking and an exposure, or this test checks nothing", stored)
	}
	if code, answer := v.send(http.MethodDelete, "/experiments/visitor", ""); code != http.StatusBadRequest { // spec 017 R24
		t.Fatalf("unlink two visitors: %d %s", code, answer)
	}
	v.header.Set("X-Visitor-Id", person)
	if code, answer := v.send(http.MethodDelete, "/experiments/visitor", ""); code != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", code, answer)
	}
	for name, text := range map[string]string{"events": eventText, "responses": v.answers.String()} {
		if text == "" || strings.Contains(text, person) {
			t.Errorf("the %s are empty or contain the visitor ID", name)
		}
	}

	var passwordHash, paymentKey, chargeRef string
	if err := conn.QueryRow(context.Background(), `
		SELECT u.password_hash, b.payment_key::text, b.charge_ref FROM bookings b JOIN users u ON u.id = b.user_id`).
		Scan(&passwordHash, &paymentKey, &chargeRef); err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, passwordHash, paymentKey, chargeRef)

	res, err := http.Get("http://127.0.0.1:" + metricsPort + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	api.stop()
	for name, out := range map[string]struct{ text, present string }{
		"logs":    {api.logs.String(), `"path":"/bookings"`},
		"metrics": {string(metrics), `route="/bookings"`},
		"spans":   {tempo.Raw(), "INSERT INTO experiment_exposures"},
	} {
		if !strings.Contains(out.text, out.present) {
			t.Errorf("the %s have no %s, so this test checks nothing", name, out.present)
		}
		for _, secret := range secrets {
			if strings.Contains(out.text, secret) {
				t.Errorf("the %s contain %q", name, secret)
			}
		}
	}
	names := map[string]bool{}
	for _, s := range tempo.Spans() {
		names[s.Name] = true
	}
	if !names["mget"] || !names["set"] {
		t.Errorf("spans %v: want Redis's mget and set, or this test checks no Redis value", names)
	}
}

// silentServer accepts connections and never answers.
func silentServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0") // the kernel accepts, up to its backlog
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return "http://" + ln.Addr().String()
}

// Spec 014 R13: with Tempo closed, hanging or refusing, every request gets the
// same answer as with Tempo up, just as fast, and one line says that traces
// aren't sent.
func TestTelemetry_R13_TempoDown(t *testing.T) {
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	addRoom(t, conn, "Hotel", "Bangkok")
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(refusing.Close)
	// Send every 10 ms and wait 500 ms, not 5 s and 10 s, so that sending fails
	// more than once during the test. A request that waited for its three spans
	// or more to be sent would take over a second.
	t.Setenv("OTEL_BSP_SCHEDULE_DELAY", "10")
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "500")

	var healthy string
	for _, c := range []struct {
		name, endpoint string
		warnings       int
	}{
		{"up", telemetrytest.NewReceiver(t).URL, 0},
		{"closed", "http://127.0.0.1:" + freePort(t), 1},
		{"hanging", silentServer(t), 1},
		{"refusing", refusing.URL, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", c.endpoint)
			api := runAPI(t, databaseURL, "", "")
			var answers strings.Builder
			for i := range 20 {
				v := &visitor{t: t, api: api}
				for _, path := range []string{searchPath("Bangkok"), "/hotels/1", "/hotels/999", "/bookings"} {
					start := time.Now()
					code, answer := v.send(http.MethodGet, path, "")
					if took := time.Since(start); took > time.Second {
						t.Errorf("GET %s took %v", path, took)
					}
					fmt.Fprintln(&answers, i, path, code, answer)
				}
				time.Sleep(60 * time.Millisecond) // 1.2 s in all: at least two tries to send
			}
			if healthy == "" {
				healthy = answers.String()
			}
			if answers.String() != healthy {
				t.Errorf("answers differ from those with Tempo up:\n%s", answers.String())
			}
			api.stop()
			lines := api.logs.lines(t, "traces not sent")
			if len(lines) != c.warnings {
				t.Errorf("%d lines about Tempo, want %d", len(lines), c.warnings)
			}
			for _, l := range lines {
				if l.Level != "WARN" {
					t.Errorf("level %s, want WARN", l.Level)
				}
			}
		})
	}
}

// Spec 014 R13: when the process is told to stop, spans that wait are still
// sent, and a Tempo that hangs holds the exit up for 2 seconds at most.
func TestTelemetry_R13_FlushAfterCancel(t *testing.T) {
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	// The API's span waits: the SDK sends every 5 seconds.
	exit := func(endpoint string) (*apiProcess, time.Duration) {
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", endpoint)
		api := runAPI(t, databaseURL, "", "")
		v := &visitor{t: t, api: api, header: http.Header{"Traceparent": {traceparent}}}
		if code, answer := v.send(http.MethodGet, "/hotels/999", ""); code != http.StatusNotFound {
			t.Fatalf("detail: %d %s", code, answer)
		}
		start := time.Now()
		api.stop()
		return api, time.Since(start)
	}
	tempo := telemetrytest.NewReceiver(t)
	_, normal := exit(tempo.URL)
	found := false
	for _, s := range tempo.Spans() {
		found = found || s.Name == "GET /hotels/{id}" && s.TraceID == callerTrace
	}
	if !found {
		t.Errorf("the last request's span wasn't sent: %v", tempo.Spans())
	}

	api, hanging := exit(silentServer(t))
	if extra := hanging - normal; extra < time.Second || extra > 2500*time.Millisecond {
		t.Errorf("a hanging Tempo held the exit up for %v, want about 2 s", extra)
	}
	if n := len(api.logs.lines(t, "traces not sent")); n != 1 {
		t.Errorf("%d lines about the lost spans, want 1", n)
	}
}
