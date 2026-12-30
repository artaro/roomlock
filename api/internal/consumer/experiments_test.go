package consumer

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/artaro/roomlock/api/internal/telemetry"
	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

const (
	testVisitor  = "7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34"
	otherVisitor = "0b5e8c1a-3d2f-4a67-9e10-c4d7f2a86b95"
)

// visitorBookings returns the test's visitor_bookings rows as "event visitor
// time", sorted.
func (f *fixture) visitorBookings() []string {
	f.t.Helper()
	f.mu.Lock()
	evs := slices.Clone(f.events)
	f.mu.Unlock()
	rows, err := f.pool.Query(context.Background(), `
		SELECT event_id::text, visitor_id::text, occurred_at FROM visitor_bookings WHERE event_id::text = ANY($1)`, evs)
	f.must(err)
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
		var event, visitor string
		var at time.Time
		err := r.Scan(&event, &visitor, &at)
		return visitorRow(event, visitor, at), err
	})
	f.must(err)
	slices.Sort(out)
	return out
}

func visitorRow(event, visitor string, at time.Time) string {
	return event + " " + visitor + " " + at.UTC().Format(time.RFC3339Nano)
}

// Spec 015 R6: a booking's visitor travels through Postgres, the relay and
// Kafka into one visitor_bookings row, also when every event comes twice. A
// cancellation, or a booking without a visitor, stores nothing.
func TestExperiments_R6_BookingReachesTheVisitor(t *testing.T) {
	f := newFixture(t, fixtureOpts{exclusiveCatalog: true, relay: true}) // no other package's events reach its relay
	topic := "x6-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(3, topic))
	logger, _ := newLogger()
	stopRelay := startRelay(t, f.pool, cluster.ListenAddrs(), topic, logger)
	group := "g-" + uniq()
	f.startConsumer(experimentsConsumer(), cluster.ListenAddrs(), topic, group)

	user, _ := f.user()
	at := time.Date(2031, 2, 1, 10, 0, 0, 700e6, time.UTC) // stored cut to the second
	f.visitor = strp(testVisitor)
	kept := f.book(user, day0, at, nil)
	next := at.Add(time.Minute)
	cancelled := f.book(user, day0, next, &next) // both of its events have the same time
	f.visitor = nil
	unknown := f.book(user, day0, at, nil)

	ms := f.messages(kept.ID, cancelled.ID, unknown.ID)
	if len(ms) != 4 {
		t.Fatalf("%d events, want 3 confirmations and a cancellation", len(ms))
	}
	f.waitProcessed(NameExperiments, eventIDs(ms), 15*time.Second)
	stopRelay()
	produce(t, cluster.ListenAddrs(), topic, ms...) // each a second time
	waitCaughtUp(t, cluster.ListenAddrs(), topic, 15*time.Second, group)

	var want []string
	for id, confirmed := range map[int64]time.Time{kept.ID: at.Truncate(time.Second), cancelled.ID: next.Truncate(time.Second)} {
		want = append(want, visitorRow(f.messages(id)[0].eventID, testVisitor, confirmed))
	}
	slices.Sort(want)
	if got := f.visitorBookings(); !slices.Equal(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
}

// Spec 015 R6: seed -reset uses booking IDs again, so an old event may name a
// booking that is now another visitor's. It stores nothing.
func TestExperiments_R6_ReusedBookingID(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	topic := "x6r-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(1, topic))
	user, _ := f.user()
	at := time.Date(2031, 2, 1, 10, 0, 0, 0, time.UTC)
	f.visitor = strp(otherVisitor)
	current := f.messages(f.book(user, day0, at, nil).ID)[0]
	// The event of the booking that had this ID before the reset.
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(current.value)))
	dec.UseNumber()
	f.must(dec.Decode(&m))
	old := msg{eventID: fmt.Sprintf("00000000-0000-4000-b000-%012d", time.Now().UnixNano()%1e12), key: current.key}
	m["eventId"], m["occurredAt"] = old.eventID, at.Add(-time.Second).Format(time.RFC3339)
	var err error
	old.value, err = json.Marshal(m)
	f.must(err)
	f.track(old)

	produce(t, cluster.ListenAddrs(), topic, old, current)
	f.startConsumer(experimentsConsumer(), cluster.ListenAddrs(), topic, "g-"+uniq())
	f.waitProcessed(NameExperiments, []string{old.eventID, current.eventID}, 15*time.Second)
	if got, want := f.visitorBookings(), []string{visitorRow(current.eventID, otherVisitor, at)}; !slices.Equal(got, want) {
		t.Errorf("stored %v, want only the current booking's: %v", got, want)
	}
}

// Spec 015 R18: the consumer's log lines, spans and metrics hold no visitor
// ID, also when Postgres refuses a row that has one.
func TestConsumer_R18_NoVisitorID(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	topic := "x18-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(1, topic))
	user, _ := f.user()
	f.visitor = strp(testVisitor)
	ev := f.messages(f.book(user, day0, time.Now(), nil).ID)[0]
	ctx := context.Background()
	// The row is there already, so the first attempt fails on the primary key.
	_, err := f.pool.Exec(ctx, `INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at) VALUES ($1, $2, now())`, ev.eventID, testVisitor)
	f.must(err)

	tempo := telemetrytest.NewReceiver(t)
	plain, logs := newLogger()
	logger := slog.New(telemetry.LogHandler(plain.Handler()))
	tracing, flush, err := telemetry.StartTracing("worker", tempo.URL, logger)
	f.must(err)
	reg := prometheus.NewRegistry()
	c := experimentsConsumer()
	c.Logger, c.Tracing, c.Pool = logger, tracing, f.tracedPool(tracing)
	c.OnEvent = telemetry.ConsumerEvents(reg, NameExperiments)
	c.after = func(time.Duration) <-chan time.Time {
		if _, err := f.pool.Exec(ctx, `DELETE FROM visitor_bookings WHERE event_id = $1`, ev.eventID); err != nil {
			t.Error(err) // on the consumer's goroutine: no Fatal
		}
		return time.After(time.Millisecond)
	}
	produce(t, cluster.ListenAddrs(), topic, ev)
	stop := f.startConsumer(c, cluster.ListenAddrs(), topic, "g-"+uniq())
	f.waitProcessed(NameExperiments, []string{ev.eventID}, 15*time.Second)
	stop()
	flush(ctx)
	if got := f.visitorBookings(); len(got) != 1 || !strings.Contains(got[0], testVisitor) {
		t.Fatalf("stored %v, want the visitor, or this test checks nothing", got)
	}

	rec := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	for name, out := range map[string]struct {
		text    string
		present []string
	}{
		"logs":    {logs.String(), []string{"consumer failed to apply an event", "23505", "consumer applied an event"}},
		"spans":   {tempo.Raw(), []string{"INSERT INTO visitor_bookings", "experiments consumer"}},
		"metrics": {rec.Body.String(), []string{`{consumer="experiments",result="failed"} 1`, `{consumer="experiments",result="applied"} 1`}},
	} {
		for _, present := range out.present {
			if !strings.Contains(out.text, present) {
				t.Errorf("the %s have no %s, so this test checks nothing:\n%s", name, present, out.text)
			}
		}
		if strings.Contains(out.text, testVisitor) {
			t.Errorf("the %s contain the visitor ID", name)
		}
	}
}
