package consumer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/payment"
)

// These tests need a migrated Postgres. They run in CI and are skipped
// locally unless TEST_DATABASE_URL is set. They follow spec 012 section 8:
// their own hotel in a unique test city and their own users, the catalog
// test lock held shared (exclusively for R19), the relay test lock held
// exclusively by any test that runs a relay, their own topic on their own
// kfake cluster, and cleanup of their own processed_events rows.

const (
	catalogTestLock = 20091 // same value in cmd/seed, internal/booking, internal/outbox ...
	relayTestLock   = 20093 // same value in internal/outbox
)

// day0 is the first night of fixture stays; far ahead of any real date.
var day0 = time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)

var seq atomic.Int64

func uniq() string { return fmt.Sprintf("%d-%d", time.Now().UnixNano(), seq.Add(1)) }

type fixtureOpts struct {
	exclusiveCatalog bool // R19: no other package's events reach its relay
	relay            bool // the test runs an outbox relay
	nights           int  // inventory nights from stayStart (default 30)
	stayStart        time.Time
	total            int // rooms per night (default 50)
}

type fixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	tag     string
	hotel   int64
	rt      int64
	svc     *booking.Service
	holds   *hold.Repository
	relay   bool    // the test holds the relay lock
	visitor *string // spec 015: the visitor of the bookings that book makes
	mu      sync.Mutex
	users   []int64
	events  []string // own eventIds, for cleanup of processed_events
}

func newFixture(t *testing.T, o fixtureOpts) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	if o.nights == 0 {
		o.nights = 30
	}
	if o.stayStart.IsZero() {
		o.stayStart = day0
	}
	if o.total == 0 {
		o.total = 50
	}
	ctx := context.Background()
	lockConn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lockConn.Close(ctx) })
	// Same order as internal/outbox: the catalog lock, then the relay lock.
	catalog := `SELECT pg_advisory_lock_shared($1)`
	if o.exclusiveCatalog {
		catalog = `SELECT pg_advisory_lock($1)`
	}
	if _, err := lockConn.Exec(ctx, catalog, catalogTestLock); err != nil {
		t.Fatal(err)
	}
	if o.relay {
		if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock($1)`, relayTestLock); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 16
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	f := &fixture{t: t, pool: pool, relay: o.relay, tag: strings.NewReplacer("/", "-", " ", "-").Replace(t.Name()) + "-" + uniq()}
	f.must(pool.QueryRow(ctx, `INSERT INTO hotels (name, city, stars) VALUES ('Consumer Test Hotel', $1, 3) RETURNING id`,
		"TestCity-"+f.tag).Scan(&f.hotel))
	t.Cleanup(f.cleanup)
	f.must(pool.QueryRow(ctx, `INSERT INTO room_types (hotel_id, name, capacity, base_price, free_cancellation)
		VALUES ($1, 'Consumer room', 2, 1000, true) RETURNING id`, f.hotel).Scan(&f.rt))
	_, err = pool.Exec(ctx, `INSERT INTO inventory (room_type_id, night, total, price)
		SELECT $1, d::date, $3, 1500 FROM generate_series($2::date, $2::date + ($4::int - 1), interval '1 day') d`,
		f.rt, o.stayStart, o.total, o.nights)
	f.must(err)
	f.holds = hold.NewRepository(pool)
	f.svc = booking.NewService(pool, payment.NewFake(pool), booking.PaymentTimeout) // no test here needs a payment to time out
	return f
}

func (f *fixture) cleanup() {
	ctx := context.Background()
	f.mu.Lock()
	users, evs := f.users, f.events
	f.mu.Unlock()
	// A relay in another package's test updates every booking's events, and this deletes them:
	// wait for that test, or the two can deadlock. A test with a relay holds that lock itself.
	bookings := `DELETE FROM bookings WHERE user_id = ANY($1)`
	if !f.relay {
		bookings = fmt.Sprintf(`WITH l AS MATERIALIZED (SELECT pg_advisory_xact_lock_shared(%d))
			DELETE FROM bookings USING l WHERE user_id = ANY($1)`, relayTestLock)
	}
	for _, s := range []struct {
		name, sql string
		arg       any
	}{
		{"processed", `DELETE FROM processed_events WHERE event_id::text = ANY($1)`, evs},
		{"visitor bookings", `DELETE FROM visitor_bookings WHERE event_id::text = ANY($1)`, evs},
		{"emails", `DELETE FROM sent_emails WHERE user_id = ANY($1)`, users},
		{"refunds", `DELETE FROM fake_provider_refunds WHERE idempotency_key IN
			(SELECT 'refund-' || payment_key FROM bookings WHERE user_id = ANY($1))`, users},
		{"charges", `DELETE FROM fake_provider_charges WHERE idempotency_key IN
			(SELECT 'booking-' || payment_key FROM bookings WHERE user_id = ANY($1))`, users},
		{"bookings", bookings, users},
		{"holds", `DELETE FROM holds WHERE user_id = ANY($1)`, users},
		{"users", `DELETE FROM users WHERE id = ANY($1)`, users},
	} {
		if _, err := f.pool.Exec(ctx, s.sql, s.arg); err != nil {
			f.t.Errorf("cleanup %s: %v", s.name, err)
		}
	}
	// Cascades to room types, inventory and booking_daily_stats.
	if _, err := f.pool.Exec(ctx, `DELETE FROM hotels WHERE id = $1`, f.hotel); err != nil {
		f.t.Errorf("cleanup hotel: %v", err)
	}
}

func (f *fixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) user() (int64, string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	email := fmt.Sprintf("u%d-%s@consumer.test", len(f.users), strings.ToLower(f.tag))
	var id int64
	f.must(f.pool.QueryRow(context.Background(),
		`INSERT INTO users (email, password_hash) VALUES ($1, 'consumer-test-hash') RETURNING id`, email).Scan(&id))
	f.users = append(f.users, id)
	return id, email
}

// book holds and books a 2-night stay from in for user at clock now, and
// cancels it at cancelAt when that is set.
func (f *fixture) book(user int64, in, now time.Time, cancelAt *time.Time) booking.Booking {
	f.t.Helper()
	ctx := context.Background()
	h, err := f.holds.CreateHold(ctx, hold.CreateInput{
		UserID: user, RoomTypeID: f.rt, CheckIn: in, CheckOut: in.AddDate(0, 0, 2), Guests: 1, IdempotencyKey: "hold-" + uniq(),
	}, now)
	f.must(err)
	res, err := f.svc.Book(ctx, booking.BookInput{
		UserID: user, HoldID: h.Hold.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: "book-" + uniq(), VisitorID: f.visitor,
	}, now)
	f.must(err)
	b := res.Booking
	if b.Status != booking.StatusConfirmed {
		f.t.Fatalf("booking %d is %s, want confirmed", b.ID, b.Status)
	}
	if cancelAt != nil {
		b, err = f.svc.Cancel(ctx, b.ID, user, *cancelAt)
		f.must(err)
	}
	return b
}

// msg is one Kafka message built from an outbox row exactly as the relay
// builds it.
type msg struct {
	eventID string
	key     string
	value   []byte
}

func (f *fixture) messages(bookingIDs ...int64) []msg {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `
		SELECT event_id::text, booking_id::text,
		       payload || jsonb_build_object('eventId', event_id, 'type', event_type, 'version', 1) AS message_json
		FROM outbox_events WHERE booking_id = ANY($1) ORDER BY id`, bookingIDs)
	f.must(err)
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (msg, error) {
		var m msg
		err := r.Scan(&m.eventID, &m.key, &m.value)
		return m, err
	})
	f.must(err)
	f.track(out...)
	return out
}

// track records eventIds whose processed_events rows the cleanup deletes.
func (f *fixture) track(ms ...msg) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range ms {
		f.events = append(f.events, m.eventID)
	}
}

func eventIDs(ms []msg) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.eventID
	}
	return out
}

// processed counts the given events in processed_events for consumer.
func (f *fixture) processed(consumer string, ids []string) int {
	f.t.Helper()
	var n int
	f.must(f.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM processed_events WHERE consumer = $1 AND event_id::text = ANY($2)`, consumer, ids).Scan(&n))
	return n
}

func (f *fixture) waitProcessed(consumer string, ids []string, within time.Duration) {
	f.t.Helper()
	deadline := time.Now().Add(within)
	for f.processed(consumer, ids) < len(ids) {
		if time.Now().After(deadline) {
			f.t.Fatalf("%s: %d of %d events processed after %s", consumer, f.processed(consumer, ids), len(ids), within)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// snapshot returns the test's sent_emails, booking_daily_stats and
// visitor_bookings rows as sorted text, for comparing two runs.
func (f *fixture) snapshot() []string {
	f.t.Helper()
	f.mu.Lock()
	users, evs := slices.Clone(f.users), slices.Clone(f.events)
	f.mu.Unlock()
	rows, err := f.pool.Query(context.Background(), `
		SELECT format('email %s %s %s %s %s %s %s', event_id, booking_id, user_id, to_address, kind, subject, body)
		FROM sent_emails WHERE user_id = ANY($1)
		UNION ALL
		SELECT format('stats %s %s %s %s %s %s', day, hotel_id, confirmed, confirmed_revenue, cancelled, refunds_owed)
		FROM booking_daily_stats WHERE hotel_id = $2
		UNION ALL
		SELECT format('visitor %s %s %s', event_id, visitor_id, occurred_at)
		FROM visitor_bookings WHERE event_id::text = ANY($3)`, users, f.hotel, evs)
	f.must(err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	f.must(err)
	slices.Sort(out)
	return out
}

// resetConsumed removes what the consumers wrote for the test.
func (f *fixture) resetConsumed() {
	f.t.Helper()
	ctx := context.Background()
	f.mu.Lock()
	users, evs := slices.Clone(f.users), slices.Clone(f.events)
	f.mu.Unlock()
	_, err := f.pool.Exec(ctx, `DELETE FROM processed_events WHERE event_id::text = ANY($1)`, evs)
	f.must(err)
	_, err = f.pool.Exec(ctx, `DELETE FROM visitor_bookings WHERE event_id::text = ANY($1)`, evs)
	f.must(err)
	_, err = f.pool.Exec(ctx, `DELETE FROM sent_emails WHERE user_id = ANY($1)`, users)
	f.must(err)
	_, err = f.pool.Exec(ctx, `DELETE FROM booking_daily_stats WHERE hotel_id = $1`, f.hotel)
	f.must(err)
}

// statsOracle is section 6.7 (c)'s query for the test's hotel: rows of the
// expected stats missing from the table, and rows in the table not expected.
func (f *fixture) statsOracle() (expected, missing, extra int) {
	f.t.Helper()
	f.must(f.pool.QueryRow(context.Background(), `
		WITH s AS (
		    SELECT b.*, rt.hotel_id FROM bookings b
		    JOIN holds h ON h.id = b.hold_id JOIN room_types rt ON rt.id = h.room_type_id
		    WHERE rt.hotel_id = $1),
		c AS (SELECT (confirmed_at AT TIME ZONE 'UTC')::date AS day, hotel_id,
		             count(*) AS confirmed, sum(total_price) AS confirmed_revenue
		      FROM s WHERE confirmed_at IS NOT NULL GROUP BY 1, 2),
		x AS (SELECT (cancelled_at AT TIME ZONE 'UTC')::date AS day, hotel_id,
		             count(*) AS cancelled, coalesce(sum(refund_amount), 0) AS refunds_owed
		      FROM s WHERE cancelled_at IS NOT NULL GROUP BY 1, 2),
		expected AS (
		    SELECT coalesce(c.day, x.day) AS day, coalesce(c.hotel_id, x.hotel_id) AS hotel_id,
		           coalesce(c.confirmed, 0)::int AS confirmed, coalesce(c.confirmed_revenue, 0) AS confirmed_revenue,
		           coalesce(x.cancelled, 0)::int AS cancelled, coalesce(x.refunds_owed, 0) AS refunds_owed
		    FROM c FULL JOIN x ON x.day = c.day AND x.hotel_id = c.hotel_id),
		actual AS (SELECT day, hotel_id, confirmed, confirmed_revenue, cancelled, refunds_owed
		           FROM booking_daily_stats WHERE hotel_id = $1)
		SELECT (SELECT count(*) FROM expected),
		       (SELECT count(*) FROM (SELECT * FROM expected EXCEPT SELECT * FROM actual) d),
		       (SELECT count(*) FROM (SELECT * FROM actual EXCEPT SELECT * FROM expected) d)`,
		f.hotel).Scan(&expected, &missing, &extra))
	return expected, missing, extra
}

// newCluster starts an in-process Kafka cluster with one broker.
func newCluster(t *testing.T, opts ...kfake.Opt) *kfake.Cluster {
	t.Helper()
	c, err := kfake.NewCluster(append([]kfake.Opt{kfake.NumBrokers(1)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// produce writes messages to topic in order, keyed like the relay.
func produce(t *testing.T, addrs []string, topic string, ms ...msg) {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(addrs...), kgo.DefaultProduceTopic(topic), kgo.AllowAutoTopicCreation())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	recs := make([]*kgo.Record, len(ms))
	for i, m := range ms {
		recs[i] = &kgo.Record{Key: []byte(m.key), Value: m.value}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cl.ProduceSync(ctx, recs...).FirstErr(); err != nil {
		t.Fatal(err)
	}
}

// waitCaughtUp waits until every group has committed up to the end of every
// partition of topic, so each produced record (duplicates and poison
// included) has been handled. Call it after the last record is produced.
func waitCaughtUp(t *testing.T, addrs []string, topic string, within time.Duration, groups ...string) {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(addrs...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	admin := kadm.NewClient(cl)
	ctx := context.Background()
	ends, err := admin.ListEndOffsets(ctx, topic)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(within)
	for _, g := range groups {
		for {
			behind := 0
			resp, err := admin.FetchOffsets(ctx, g)
			if err != nil && !errors.Is(err, kerr.GroupIDNotFound) { // not joined yet: keep waiting
				t.Fatal(err)
			}
			ends.Each(func(e kadm.ListedOffset) {
				if o, ok := resp.Lookup(topic, e.Partition); !ok || o.At < e.Offset {
					if e.Offset > 0 {
						behind++
					}
				}
			})
			if behind == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("group %s is behind on %d partitions of %s after %s", g, behind, topic, within)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// groupOpts make kfake groups settle quickly in tests.
var groupOpts = []kgo.Opt{
	kgo.SessionTimeout(6 * time.Second),
	kgo.HeartbeatInterval(500 * time.Millisecond),
	kgo.FetchMaxWait(200 * time.Millisecond),
}

// startConsumer runs a consumer until the test ends or stop is called.
func (f *fixture) startConsumer(c *Consumer, addrs []string, topic, group string, extra ...kgo.Opt) (stop func()) {
	f.t.Helper()
	cl, err := NewClient(addrs, topic, group, append(slices.Clone(groupOpts), extra...)...)
	f.must(err)
	c.Client = cl
	if c.Pool == nil {
		c.Pool = f.pool
	}
	if c.Logger == nil {
		c.Logger = slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				f.t.Error("consumer did not stop within 15 s")
			}
			cl.Close()
		})
	}
	f.t.Cleanup(stop)
	return stop
}

func emailConsumer() *Consumer {
	return &Consumer{Name: NameEmail, Effect: EmailEffect(PostgresMailer{})}
}

func analyticsConsumer() *Consumer {
	return &Consumer{Name: NameAnalytics, Effect: AnalyticsEffect}
}

func experimentsConsumer() *Consumer {
	return &Consumer{Name: NameExperiments, Effect: ExperimentsEffect}
}

// logBuffer collects JSON log lines safely from several goroutines.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newLogger() (*slog.Logger, *logBuffer) {
	b := &logBuffer{}
	return slog.New(slog.NewJSONHandler(b, nil)), b
}

func reversed[T any](s []T) []T {
	out := slices.Clone(s)
	slices.Reverse(out)
	return out
}
