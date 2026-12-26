package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

// measuredAPI runs the whole API with a metrics port on a migrated database of
// its own, and returns its URL and the function that scrapes it.
func measuredAPI(t *testing.T, databaseURL string) (baseURL string, scrape func() telemetrytest.Samples) {
	t.Helper()
	port := freePort(t)
	t.Setenv("METRICS_PORT", port)
	baseURL, _ = startAPI(t, databaseURL, "127.0.0.1:"+freePort(t)) // no Redis there
	return baseURL, func() telemetrytest.Samples {
		t.Helper()
		res, err := http.Get("http://127.0.0.1:" + port + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("/metrics on its own port: %d, want 200", res.StatusCode)
		}
		return telemetrytest.Parse(t, res.Body)
	}
}

func status(t *testing.T, url string) int {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

// Spec 014 R1: the API serves /metrics on METRICS_PORT and not on its own port,
// and what it does moves the metrics there.
func TestAPI_R1_MetricsOnTheirOwnPort(t *testing.T) {
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	baseURL, scrape := measuredAPI(t, databaseURL)

	const (
		lookupFailed = `roomlock_search_cache_lookups_total{result="error"}`
		found        = `roomlock_http_request_duration_seconds_count{code="200",method="GET",route="/hotels"}`
	)
	scrape().Want(t, telemetrytest.Samples{ // before anything happened (R4)
		`roomlock_search_cache_lookups_total{result="hit"}`: 0, lookupFailed: 0,
		"roomlock_outbox_unpublished_events":             0,
		"roomlock_outbox_oldest_unpublished_age_seconds": 0,
	})
	if got := status(t, baseURL+"/metrics"); got != http.StatusNotFound {
		t.Errorf("/metrics on the API's port: %d, want 404", got)
	}
	in := time.Now().UTC().AddDate(0, 0, 7)
	search := baseURL + "/hotels?city=Bangkok&guests=2&checkIn=" + in.Format(time.DateOnly) + "&checkOut=" + in.AddDate(0, 0, 2).Format(time.DateOnly)
	if got := status(t, search); got != http.StatusOK {
		t.Fatalf("search: %d, want 200", got)
	}
	// The client can have its answer just before the middleware counts it.
	got := scrape()
	for deadline := time.Now().Add(5 * time.Second); got[found] == 0 && time.Now().Before(deadline); got = scrape() {
		time.Sleep(5 * time.Millisecond)
	}
	got.Want(t, telemetrytest.Samples{found: 1, lookupFailed: 1})
	if got["roomlock_db_pool_connections{state=\"max\"}"] == 0 {
		t.Error("the pool isn't reported")
	}
}

// Spec 014 R4: how many events wait in the outbox, and since when.
func TestMetrics_R4_Outbox(t *testing.T) {
	conn, databaseURL := ownDatabase(t)
	migrate(t, conn)
	_, scrape := measuredAPI(t, databaseURL)
	const (
		waiting = "roomlock_outbox_unpublished_events"
		age     = "roomlock_outbox_oldest_unpublished_age_seconds"
	)
	scrape().Want(t, telemetrytest.Samples{waiting: 0, age: 0})
	// No bookings behind these rows, so the foreign key is switched off.
	if _, err := conn.Exec(context.Background(), `
		SET session_replication_role = replica;
		INSERT INTO outbox_events (event_type, booking_id, payload, created_at, published_at) VALUES
			('booking.confirmed', 1, '{}', now() - interval '1 hour', now()),
			('booking.confirmed', 2, '{}', now() - interval '10 minutes', NULL),
			('booking.confirmed', 3, '{}', now(), NULL)`); err != nil {
		t.Fatal(err)
	}
	got := scrape()
	got.Want(t, telemetrytest.Samples{waiting: 2})
	if got[age] < 600 || got[age] > 660 {
		t.Errorf("oldest event: %v s, want about 600", got[age])
	}
}

// Spec 014 R4: a sweep without an error moves its own task's time; a sweep that
// fails leaves the time at the start.
func TestMetrics_R4_Tasks(t *testing.T) {
	const (
		expiry     = `roomlock_task_last_success_timestamp_seconds{task="hold-expiry"}`
		reconciler = `roomlock_task_last_success_timestamp_seconds{task="booking-reconciler"}`
	)
	for _, c := range []struct{ broken, works, fails string }{
		{"bookings", expiry, reconciler},
		{"holds", reconciler, expiry},
	} {
		t.Run(c.broken+" missing", func(t *testing.T) {
			conn, databaseURL := ownDatabase(t)
			migrate(t, conn)
			if _, err := conn.Exec(context.Background(), "ALTER TABLE "+c.broken+" RENAME TO gone"); err != nil {
				t.Fatal(err)
			}
			started := float64(time.Now().UnixMicro()) / 1e6
			_, scrape := measuredAPI(t, databaseURL)
			// Both start together, within less than a sweep's queries take.
			const apart = 0.0002
			got := scrape()
			for deadline := time.Now().Add(10 * time.Second); got[c.works]-got[c.fails] < apart; got = scrape() {
				if time.Now().After(deadline) {
					t.Fatalf("%s never moved past %s: %v, %v", c.works, c.fails, got[c.works], got[c.fails])
				}
				time.Sleep(10 * time.Millisecond)
			}
			if now := float64(time.Now().UnixMicro()) / 1e6; got[c.fails] < started || got[c.works] > now {
				t.Errorf("times %v and %v are outside the test, %v to %v", got[c.fails], got[c.works], started, now)
			}
		})
	}
}
