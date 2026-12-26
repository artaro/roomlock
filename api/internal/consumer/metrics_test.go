package consumer

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/artaro/roomlock/api/internal/telemetry"
	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

// Spec 014 R4: one count per event and result, and one per failed attempt.
func TestMetrics_R4_ConsumerEvents(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	topic := "m4-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(1, topic))
	reg := prometheus.NewRegistry()
	onEvent := telemetry.ConsumerEvents(reg, NameEmail, NameAnalytics)
	want := telemetrytest.Samples{}
	for _, name := range []string{NameEmail, NameAnalytics} {
		for _, result := range []string{"applied", "duplicate", "skipped", "failed"} {
			want[`roomlock_consumer_events_total{consumer="`+name+`",result="`+result+`"}`] = 0
		}
	}
	telemetrytest.Scrape(t, reg).Want(t, want)

	// Three failed attempts and then applied; the same event again; a second
	// event whose user is missing; and one that can't be read.
	ms := f.workload(1)
	if len(ms) != 2 {
		t.Fatalf("%d events, want 2", len(ms))
	}
	produce(t, cluster.ListenAddrs(), topic, ms[0], ms[0], ms[1], msg{key: "1", value: []byte("{")})
	c := emailConsumer()
	c.OnEvent = onEvent
	c.after = func(time.Duration) <-chan time.Time { return time.After(time.Millisecond) }
	attempts := 0
	c.Effect = func(_ context.Context, _ pgx.Tx, ev Event) error {
		if ev.EventID == ms[1].eventID {
			return errUserNotFound
		}
		if attempts++; attempts <= 3 {
			return errors.New("injected")
		}
		return nil
	}
	group := "g-" + uniq()
	stop := f.startConsumer(c, cluster.ListenAddrs(), topic, group)
	waitCaughtUp(t, cluster.ListenAddrs(), topic, 15*time.Second, group)
	stop()

	for result, n := range map[string]float64{"applied": 1, "duplicate": 1, "skipped": 2, "failed": 3} {
		want[`roomlock_consumer_events_total{consumer="email",result="`+result+`"}`] = n
	}
	telemetrytest.Scrape(t, reg).Want(t, want)
}

const validEvent = `{"eventId":"8f0d6c5e-2a7b-4c1e-9d43-0b6f5a1c2e77","type":"booking.confirmed","version":1,
	"occurredAt":"2026-12-18T10:48:21Z","bookingId":3,"userId":2,"hotelId":17,"hotelName":"Hotel","roomTypeId":49,
	"roomTypeName":"Room","checkIn":"2026-12-28","checkOut":"2026-12-30","nights":2,"guests":1,"totalPrice":"4284.00",
	"currency":"THB","freeCancellation":true,"refundAmount":null}`

// fakeClock is a clock that only the test moves.
type fakeClock struct{ passed atomic.Int64 }

func (c *fakeClock) now() time.Time {
	return time.Unix(1_900_000_000, 0).Add(time.Duration(c.passed.Load()))
}
func (c *fakeClock) advance(d time.Duration) { c.passed.Add(int64(d)) }

func healthz(h http.Handler) int {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	return rec.Code
}

func waitHealthy(t *testing.T, h http.Handler, what string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); healthz(h) != http.StatusOK; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: still 503 after 10 s", what)
		}
	}
}

func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	return ln.Addr().String()
}

// Spec 014 R6: /healthz is 503 once a loop hasn't moved for 60 seconds, and an
// idle topic, a broker outage, a Postgres outage or a long batch isn't that.
func TestWorker_R6_Healthz(t *testing.T) {
	run := func(t *testing.T, c *Consumer, clock *fakeClock, addrs []string, topic string) (http.Handler, *logBuffer) {
		t.Helper()
		logger, logs := newLogger()
		c.Logger, c.clock = logger, clock.now
		cl, err := NewClient(addrs, topic, "g-"+uniq(), groupOpts...)
		if err != nil {
			t.Fatal(err)
		}
		c.Client = cl
		h := Healthz(c)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			c.Run(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
			cl.Close()
		})
		return h, logs
	}

	for _, name := range []string{"idle topic", "no broker"} {
		t.Run(name, func(t *testing.T) {
			topic := "m6-" + uniq()
			addrs := []string{closedPort(t)}
			if name == "idle topic" {
				addrs = newCluster(t, kfake.SeedTopics(1, topic)).ListenAddrs()
			}
			clock := &fakeClock{}
			c := emailConsumer()
			c.pollLimit = 50 * time.Millisecond
			h, logs := run(t, c, clock, addrs, topic)
			for range 3 {
				clock.advance(2 * StallLimit)
				waitHealthy(t, h, name) // the next poll ends
			}
			if name == "idle topic" && strings.Contains(logs.String(), "consumer fetch failed") {
				t.Errorf("the poll limit was logged:\n%s", logs)
			}
		})
	}

	t.Run("no Postgres", func(t *testing.T) {
		topic := "m6-" + uniq()
		cluster := newCluster(t, kfake.SeedTopics(1, topic))
		produce(t, cluster.ListenAddrs(), topic, msg{key: "1", value: []byte(validEvent)})
		pool, err := pgxpool.New(context.Background(), "postgres://roomlock@"+closedPort(t)+"/roomlock?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		clock := &fakeClock{}
		c := emailConsumer()
		c.Pool = pool
		var h atomic.Pointer[http.Handler]
		enough, unhealthy := make(chan struct{}), atomic.Int32{}
		waits := 0
		c.after = func(d time.Duration) <-chan time.Time {
			clock.advance(d + AttemptGrace) // the back-off, and the next attempt at its slowest
			if hp := h.Load(); hp != nil && healthz(*hp) != http.StatusOK {
				unhealthy.Add(1)
			}
			if waits++; waits == 20 {
				close(enough)
			}
			return time.After(time.Millisecond)
		}
		handler, _ := run(t, c, clock, cluster.ListenAddrs(), topic)
		h.Store(&handler)
		select {
		case <-enough:
		case <-time.After(20 * time.Second):
			t.Fatal("the event wasn't tried 20 times in 20 s")
		}
		if n := unhealthy.Load(); n != 0 {
			t.Errorf("503 before %d of 20 attempts, want none", n)
		}
	})

	t.Run("long batch, then a stuck handler", func(t *testing.T) {
		f := newFixture(t, fixtureOpts{})
		topic := "m6-" + uniq()
		cluster := newCluster(t, kfake.SeedTopics(1, topic))
		ms := f.workload(2) // 3 events: two bookings, one cancelled
		if len(ms) != 3 {
			t.Fatalf("%d events, want 3", len(ms))
		}
		produce(t, cluster.ListenAddrs(), topic, ms...)
		clock := &fakeClock{}
		c := emailConsumer()
		c.Pool = f.pool
		stuck, release := make(chan struct{}), make(chan struct{})
		n := 0
		c.Effect = func(context.Context, pgx.Tx, Event) error {
			if n++; n < 3 {
				clock.advance(40 * time.Second) // each event is slow, but the loop moves
				return nil
			}
			close(stuck)
			<-release // ignores its context
			return nil
		}
		other := analyticsConsumer() // its loop always moves
		other.clock = clock.now
		run(t, c, clock, cluster.ListenAddrs(), topic)
		t.Cleanup(func() { close(release) }) // before run's own cleanup, which waits for the loop
		h := Healthz(other, c)
		<-stuck
		other.beat()
		if got := healthz(h); got != http.StatusOK {
			t.Errorf("after two events of 40 s: %d, want 200", got)
		}
		clock.advance(StallLimit)
		other.beat()
		if got := healthz(h); got != http.StatusOK {
			t.Errorf("60 s into the third event: %d, want 200", got)
		}
		clock.advance(time.Second)
		if got := healthz(h); got != http.StatusServiceUnavailable {
			t.Errorf("61 s into the third event: %d, want 503", got)
		}
	})
}
