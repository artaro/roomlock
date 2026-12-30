package outbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/payment"
)

// These tests need a migrated Postgres. They run in CI and are skipped
// locally unless TEST_DATABASE_URL is set. They follow spec 012 section 8:
// the catalog test lock held shared (they add a hotel), the relay test lock
// held exclusively (a relay publishes every unpublished row in the
// database, including other packages' events), their own lock key and
// topic, and assertions only on their own bookings' outbox rows.

// catalogTestLock: same value in cmd/seed, internal/hotel, internal/hold and
// internal/booking.
const catalogTestLock = 20091

// relayTestLock is held exclusively by every test that runs a Relay.
const relayTestLock = 20093

// day0 is the first night used by fixtures; far ahead of any real date.
var day0 = time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)

var seq atomic.Int64

func uniq() string { return fmt.Sprintf("%d-%d", time.Now().UnixNano(), seq.Add(1)) }

type fixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	tag    string
	hotel  int64
	rt     int64
	userID int64
	email  string
	svc    *booking.Service
	holds  *hold.Repository
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	lockConn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lockConn.Close(ctx) })
	if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, catalogTestLock); err != nil {
		t.Fatal(err)
	}
	if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock($1)`, relayTestLock); err != nil {
		t.Fatal(err)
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

	f := &fixture{t: t, pool: pool, tag: strings.NewReplacer("/", "-", " ", "-").Replace(t.Name()) + "-" + uniq()}
	f.email = "u-" + strings.ToLower(f.tag) + "@outbox.test"
	f.must(pool.QueryRow(ctx, `INSERT INTO hotels (name, city, stars) VALUES ('Outbox Test Hotel', $1, 3) RETURNING id`,
		"TestCity-"+f.tag).Scan(&f.hotel))
	t.Cleanup(f.cleanup)
	f.must(pool.QueryRow(ctx, `INSERT INTO room_types (hotel_id, name, capacity, base_price, free_cancellation)
		VALUES ($1, 'Outbox room', 2, 1000, true) RETURNING id`, f.hotel).Scan(&f.rt))
	_, err = pool.Exec(ctx, `INSERT INTO inventory (room_type_id, night, total, price)
		SELECT $1, d::date, 50, 1000 FROM generate_series($2::date, $2::date + 29, interval '1 day') d`, f.rt, day0)
	f.must(err)
	f.must(pool.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ($1, 'outbox-test-hash') RETURNING id`,
		f.email).Scan(&f.userID))
	f.holds = hold.NewRepository(pool)
	f.svc = booking.NewService(pool, payment.NewFake(pool), booking.PaymentTimeout) // no test here needs a payment to time out
	return f
}

func (f *fixture) cleanup() {
	ctx := context.Background()
	for _, s := range []struct{ name, sql string }{
		{"refunds", `DELETE FROM fake_provider_refunds WHERE idempotency_key IN
			(SELECT 'refund-' || payment_key FROM bookings WHERE user_id = $1)`},
		{"charges", `DELETE FROM fake_provider_charges WHERE idempotency_key IN
			(SELECT 'booking-' || payment_key FROM bookings WHERE user_id = $1)`},
		{"bookings", `DELETE FROM bookings WHERE user_id = $1`}, // cascades to outbox_events
		{"holds", `DELETE FROM holds WHERE user_id = $1`},
		{"users", `DELETE FROM users WHERE id = $1`},
	} {
		if _, err := f.pool.Exec(ctx, s.sql, f.userID); err != nil {
			f.t.Errorf("cleanup %s: %v", s.name, err)
		}
	}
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

// sqlBookings inserts n confirmed bookings directly, for tests that only
// need outbox rows to point at something.
func (f *fixture) sqlBookings(n int) []int64 {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `
		WITH h AS (
			INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status,
			                   idempotency_key, created_at, expires_at)
			SELECT $1, $2, $3::date, $3::date + 2, 1, 2000, 'booked', $4 || g, now(), now() + interval '10 minutes'
			FROM generate_series(1, $5) g
			RETURNING id, idempotency_key)
		INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation,
		                      idempotency_key, charge_ref, created_at, confirmed_at)
		SELECT $1, id, 'confirmed', 'pm_card_ok', 2000, true, idempotency_key, 'ch_' || idempotency_key, now(), now()
		FROM h ORDER BY id
		RETURNING id`, f.userID, f.rt, day0, "sql-"+uniq()+"-", n)
	f.must(err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	f.must(err)
	if len(ids) != n {
		f.t.Fatalf("sqlBookings: %d rows, want %d", len(ids), n)
	}
	return ids
}

// event is one of the test's own outbox rows.
type event struct {
	id        int64
	eventID   string
	bookingID int64
	typ       string
}

// addEvents inserts one outbox row of type typ per booking, in that order,
// with an empty payload: the relay doesn't look inside it.
func (f *fixture) addEvents(typ string, bookingIDs ...int64) []event {
	f.t.Helper()
	var out []event
	for _, b := range bookingIDs {
		e := event{bookingID: b, typ: typ}
		f.must(f.pool.QueryRow(context.Background(), `
			INSERT INTO outbox_events (event_type, booking_id, payload) VALUES ($1, $2, '{}')
			RETURNING id, event_id::text`, typ, b).Scan(&e.id, &e.eventID))
		out = append(out, e)
	}
	return out
}

// realBooking books and, when cancel is set, cancels through the booking
// service, so the outbox rows are written by spec 012 PR 1's code.
func (f *fixture) realBooking(nightOffset int, cancel bool) booking.Booking {
	f.t.Helper()
	ctx := context.Background()
	now := time.Now()
	in := day0.AddDate(0, 0, nightOffset)
	h, err := f.holds.CreateHold(ctx, hold.CreateInput{
		UserID: f.userID, RoomTypeID: f.rt, CheckIn: in, CheckOut: in.AddDate(0, 0, 2), Guests: 1, IdempotencyKey: "hold-" + uniq(),
	}, now)
	f.must(err)
	res, err := f.svc.Book(ctx, booking.BookInput{
		UserID: f.userID, HoldID: h.Hold.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: "book-" + uniq(),
	}, now)
	f.must(err)
	b := res.Booking
	if b.Status != booking.StatusConfirmed {
		f.t.Fatalf("booking %d is %s, want confirmed", b.ID, b.Status)
	}
	if cancel {
		b, err = f.svc.Cancel(ctx, b.ID, f.userID, time.Now())
		f.must(err)
		if b.Status != booking.StatusCancelled {
			f.t.Fatalf("booking %d is %s after cancel, want cancelled", b.ID, b.Status)
		}
	}
	return b
}

// eventsOf returns the outbox rows of the given bookings in id order.
func (f *fixture) eventsOf(bookingIDs ...int64) []event {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `
		SELECT id, event_id::text, booking_id, event_type FROM outbox_events
		WHERE booking_id = ANY($1) ORDER BY id`, bookingIDs)
	f.must(err)
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (event, error) {
		var e event
		err := r.Scan(&e.id, &e.eventID, &e.bookingID, &e.typ)
		return e, err
	})
	f.must(err)
	return out
}

// unpublished counts the given outbox rows that have no published_at.
func (f *fixture) unpublished(evs []event) int {
	f.t.Helper()
	var n int
	f.must(f.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM outbox_events WHERE id = ANY($1) AND published_at IS NULL`, ids(evs)).Scan(&n))
	return n
}

// waitPublished waits until every given row has published_at set.
func (f *fixture) waitPublished(evs []event, within time.Duration) time.Duration {
	f.t.Helper()
	start := time.Now()
	for f.unpublished(evs) > 0 {
		if time.Since(start) > within {
			f.t.Fatalf("%d of %d events still unpublished after %s", f.unpublished(evs), len(evs), within)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return time.Since(start)
}

// lockHolders returns the backends holding a relay's advisory lock.
func (f *fixture) lockHolders(key string) []int32 {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `
		SELECT pid FROM pg_locks
		WHERE locktype = 'advisory' AND granted AND objsubid = 1
		  AND ((classid::bigint << 32) | objid::bigint) = hashtextextended($1, 0)`, key)
	f.must(err)
	pids, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	f.must(err)
	return pids
}

func ids(evs []event) []int64 {
	out := make([]int64, len(evs))
	for i, e := range evs {
		out[i] = e.id
	}
	return out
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

func newPublisher(t *testing.T, addrs []string, topic string, logger *slog.Logger) *KafkaPublisher {
	t.Helper()
	p, err := NewKafkaPublisher(addrs, topic, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// readTopic consumes topic from the start of every partition until done
// accepts what was read, or fails after within.
func readTopic(t *testing.T, addrs []string, topic string, within time.Duration, done func([]*kgo.Record) bool) []*kgo.Record {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(addrs...), kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	var recs []*kgo.Record
	for !done(recs) {
		fs := cl.PollFetches(ctx)
		if ctx.Err() != nil {
			t.Fatalf("read %s: %d records after %s, not done", topic, len(recs), within)
		}
		fs.EachRecord(func(r *kgo.Record) { recs = append(recs, r) })
	}
	return recs
}

// startRelay runs r until the test ends or stop is called.
func startRelay(t *testing.T, r *Relay) (stop func()) {
	t.Helper()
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
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("relay did not stop within 10 s")
			}
		})
	}
	t.Cleanup(stop)
	return stop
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

// funcPublisher lets a test wrap or replace a Publisher's calls.
type funcPublisher struct {
	ensure  func(ctx context.Context) error
	publish func(ctx context.Context, msgs []Message) error
}

func (p funcPublisher) EnsureTopic(ctx context.Context) error { return p.ensure(ctx) }
func (p funcPublisher) Publish(ctx context.Context, msgs []Message) error {
	return p.publish(ctx, msgs)
}

var errInjected = errors.New("injected publish failure")
