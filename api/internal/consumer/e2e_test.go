package consumer

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/artaro/roomlock/api/internal/config"
	"github.com/artaro/roomlock/api/internal/outbox"
)

// startRelay runs an outbox relay with production settings, on its own lock
// key and topic, until the test ends or stop is called.
func startRelay(t *testing.T, pool *pgxpool.Pool, brokers []string, topic string, logger *slog.Logger) (stop func()) {
	t.Helper()
	pub, err := outbox.NewKafkaPublisher(brokers, topic, logger)
	if err != nil {
		t.Fatal(err)
	}
	r := &outbox.Relay{Pool: pool, Publisher: pub, LockKey: "outbox:relay:test:" + topic, Logger: logger}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Run(ctx)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			<-done
			pub.Close()
		})
	}
	t.Cleanup(stop)
	return stop
}

// Spec 012 R19: against a real Redpanda broker, booking to email takes
// p95 < 2 s, and every booking gets one email and one stats increment.
func TestEndToEnd_R19_BookingToEmailLatency(t *testing.T) {
	raw := os.Getenv("TEST_KAFKA_BROKERS")
	if raw == "" {
		if os.Getenv("KAFKA_REQUIRED") == "1" {
			t.Fatal("KAFKA_REQUIRED=1 but TEST_KAFKA_BROKERS is not set")
		}
		t.Skip("TEST_KAFKA_BROKERS not set")
	}
	brokers, err := config.ParseKafkaBrokers(raw)
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	in := today.AddDate(0, 0, 20)
	f := newFixture(t, fixtureOpts{exclusiveCatalog: true, relay: true, stayStart: in, nights: 2, total: 100})
	topic, tag := "r19-"+uniq(), uniq()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	startRelay(t, f.pool, brokers, topic, logger)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	var clients []*kgo.Client
	t.Cleanup(func() {
		cancel()
		wg.Wait()
		for _, cl := range clients { // only once no consumer uses them
			cl.Close()
		}
	})
	for _, c := range []*Consumer{emailConsumer(), analyticsConsumer()} {
		cl, err := NewClient(brokers, topic, "r19-"+c.Name+"-"+tag) // production settings
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, cl)
		c.Client, c.Pool, c.Logger = cl, f.pool, logger
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Run(ctx)
		}()
	}

	users := make([]int64, 6)
	for i := range users {
		users[i], _ = f.user()
	}
	bookN := func(start, n int) []int64 {
		ids := make([]int64, n)
		for i := range ids {
			ids[i] = f.book(users[(start+i)%len(users)], in, time.Now(), nil).ID
		}
		return ids
	}
	warm := f.messages(bookN(0, 5)...)
	f.waitProcessed(NameEmail, eventIDs(warm), 60*time.Second)
	f.waitProcessed(NameAnalytics, eventIDs(warm), 60*time.Second)

	measured := bookN(5, 50)
	ms := f.messages(measured...)
	f.waitProcessed(NameEmail, eventIDs(ms), 60*time.Second)
	f.waitProcessed(NameAnalytics, eventIDs(ms), 60*time.Second)

	var delays []float64
	rows, err := f.pool.Query(context.Background(), `
		SELECT o.booking_id, count(e.id)::int, coalesce(extract(epoch FROM min(e.created_at) - o.created_at)::float8, -1)
		FROM outbox_events o LEFT JOIN sent_emails e ON e.event_id = o.event_id
		WHERE o.booking_id = ANY($1)
		GROUP BY o.booking_id, o.created_at`, measured)
	f.must(err)
	for rows.Next() {
		var id int64
		var n int
		var d float64
		f.must(rows.Scan(&id, &n, &d))
		if n != 1 {
			t.Errorf("booking %d has %d emails, want 1", id, n)
		}
		delays = append(delays, d)
	}
	f.must(rows.Err())
	if len(delays) != 50 {
		t.Fatalf("%d measured events, want 50", len(delays))
	}
	var confirmed int
	f.must(f.pool.QueryRow(context.Background(),
		`SELECT coalesce(sum(confirmed), 0)::int FROM booking_daily_stats WHERE hotel_id = $1`, f.hotel).Scan(&confirmed))
	if confirmed != 55 {
		t.Errorf("stats count %d confirmed bookings, want 55 (5 warm-up + 50)", confirmed)
	}
	slices.Sort(delays)
	rank := func(p float64) float64 { return delays[int(p*float64(len(delays))+0.999999)-1] } // nearest rank
	p50, p95, worst := rank(0.50), rank(0.95), delays[len(delays)-1]
	line := fmt.Sprintf("R19 booking-to-email delay over %d events: p50 %.0f ms, p95 %.0f ms, max %.0f ms",
		len(delays), p50*1000, p95*1000, worst*1000)
	t.Log(line)
	// go test hides a passing test's log; CI keeps the numbers in the job summary.
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		if sf, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0); err == nil {
			_, _ = fmt.Fprintf(sf, "- %s\n", line)
			_ = sf.Close()
		}
	}
	if p95 >= 2 {
		t.Errorf("p95 %.3f s, want < 2 s", p95)
	}
}
