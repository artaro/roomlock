package booking

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/payment"
)

// These tests need a migrated Postgres. They run in CI and are skipped
// locally unless TEST_DATABASE_URL is set. They follow spec 009's rules for
// committed fixtures (spec 010, section 8): their own hotel in a unique
// city, their own users, the catalog test lock held shared, cleanup in
// foreign-key order, and the expiry test lock held exclusively by any test
// that sweeps or reconciles with the pinned 2020 clock.

// catalogTestLock: same value in cmd/seed, internal/hotel and internal/hold.
const catalogTestLock = 20091

// expiryTestLock: same value in internal/hold and internal/httpapi.
const expiryTestLock = 20092

// pinned is the clock of tests that call ExpireHolds or Reconcile, so they
// never touch another test's real-clock rows.
var pinned = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// day0 is the first night used by fixtures; far ahead of any real date.
var day0 = time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)

func day(n int) time.Time { return day0.AddDate(0, 0, n) }

// testTimeout keeps pm_card_timeout fast, yet leaves room for a real charge
// (a fake-ledger write) on a busy CI runner: 50 ms turned some into pending.
const testTimeout = 500 * time.Millisecond

func dbURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	return url
}

// lockExpiry takes the expiry test lock until the test ends. Call it before
// newFixture so the lock is released after the fixture's cleanup.
func lockExpiry(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dbURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, expiryTestLock); err != nil {
		t.Fatal(err)
	}
}

func testPool(t *testing.T) *pgxpool.Pool { return lockedPool(t, `SELECT pg_advisory_lock_shared($1)`) }

// exclusivePool is for a test that takes table-wide locks (the down
// migration): it holds the catalog test lock exclusively, as cmd/seed does,
// so no other package's catalog test runs beside it.
func exclusivePool(t *testing.T) *pgxpool.Pool { return lockedPool(t, `SELECT pg_advisory_lock($1)`) }

func lockedPool(t *testing.T, lockSQL string) *pgxpool.Pool {
	t.Helper()
	url := dbURL(t)
	ctx := context.Background()
	lockConn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockConn.Exec(ctx, lockSQL, catalogTestLock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lockConn.Close(ctx) })
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 24
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type fixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	holds  *hold.Repository
	fake   *payment.Fake
	svc    *Service
	city   string
	domain string
	hotel  int64

	mu      sync.Mutex
	userIDs []int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testPool(t)
	tag := fmt.Sprintf("%s-%d", strings.NewReplacer("/", "-", " ", "-").Replace(t.Name()), time.Now().UnixNano())
	f := &fixture{
		t: t, pool: pool, holds: hold.NewRepository(pool), fake: payment.NewFake(pool),
		city:   "TestCity-" + tag,
		domain: strings.ToLower(tag) + ".bookings.test",
	}
	f.svc = NewService(pool, f.fake, testTimeout)
	f.must(pool.QueryRow(context.Background(),
		`INSERT INTO hotels (name, city, stars, rating) VALUES ('Booking Test Hotel', $1, 4, 8.5) RETURNING id`,
		f.city).Scan(&f.hotel))
	t.Cleanup(f.cleanup)
	return f
}

func (f *fixture) cleanup() {
	ctx := context.Background()
	f.mu.Lock()
	ids := f.userIDs
	f.mu.Unlock()
	steps := []struct{ name, sql string }{
		// The fake's ledger has no foreign keys to bookings: match by key.
		{"refunds", `DELETE FROM fake_provider_refunds WHERE idempotency_key IN
			(SELECT 'refund-' || payment_key FROM bookings WHERE user_id = ANY($1))`},
		{"charges", `DELETE FROM fake_provider_charges WHERE idempotency_key IN
			(SELECT 'booking-' || payment_key FROM bookings WHERE user_id = ANY($1))`},
		// An outbox relay in another package's test updates every booking's events, and this
		// deletes them: wait for that test (its lock 20093), or the two can deadlock.
		{"bookings", `WITH l AS MATERIALIZED (SELECT pg_advisory_xact_lock_shared(20093))
			DELETE FROM bookings USING l WHERE user_id = ANY($1)`},
		{"holds", `DELETE FROM holds WHERE user_id = ANY($1)`},
		{"users", `DELETE FROM users WHERE id = ANY($1)`},
	}
	for _, s := range steps {
		if _, err := f.pool.Exec(ctx, s.sql, ids); err != nil {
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

// roomType adds a room type with `total` rooms on nights [from, to) at a
// fixed nightly price.
func (f *fixture) roomType(total int, from, to time.Time, nightly string, freeCancellation bool) int64 {
	f.t.Helper()
	ctx := context.Background()
	var id int64
	f.must(f.pool.QueryRow(ctx, `
		INSERT INTO room_types (hotel_id, name, capacity, base_price, free_cancellation)
		VALUES ($1, 'Test room', 2, 1000, $2) RETURNING id`, f.hotel, freeCancellation).Scan(&id))
	_, err := f.pool.Exec(ctx, `
		INSERT INTO inventory (room_type_id, night, total, price)
		SELECT $1, d::date, $4, $5::numeric FROM generate_series($2::date, $3::date - 1, interval '1 day') d`,
		id, from, to, total, nightly)
	f.must(err)
	return id
}

func (f *fixture) users(n int) []int64 {
	f.t.Helper()
	ctx := context.Background()
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]int64, n)
	for i := range ids {
		f.must(f.pool.QueryRow(ctx,
			`INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id`,
			fmt.Sprintf("u%d@%s", len(f.userIDs), f.domain)).Scan(&ids[i]))
		f.userIDs = append(f.userIDs, ids[i])
	}
	return ids
}

func (f *fixture) user() int64 { return f.users(1)[0] }

// hold creates an active hold on [day(0), day(3)) for user at clock now.
func (f *fixture) hold(user, rt int64, now time.Time) hold.Hold {
	f.t.Helper()
	return f.holdStay(user, rt, day(0), day(3), now)
}

func (f *fixture) holdStay(user, rt int64, in, out time.Time, now time.Time) hold.Hold {
	f.t.Helper()
	res, err := f.holds.CreateHold(context.Background(), hold.CreateInput{
		UserID: user, RoomTypeID: rt, CheckIn: in, CheckOut: out, Guests: 2, IdempotencyKey: newKey(),
	}, now)
	f.must(err)
	return res.Hold
}

func (f *fixture) book(user, holdID int64, method string, now time.Time) BookResult {
	f.t.Helper()
	res, err := f.svc.Book(context.Background(), BookInput{
		UserID: user, HoldID: holdID, PaymentMethod: method, IdempotencyKey: newKey(),
	}, now)
	f.must(err)
	return res
}

// nights returns (held, booked) per night of [from, to) for a room type.
func (f *fixture) nights(rt int64, from, to time.Time) (held, booked []int) {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `
		SELECT held, booked FROM inventory
		WHERE room_type_id = $1 AND night >= $2 AND night < $3 ORDER BY night`, rt, from, to)
	f.must(err)
	defer rows.Close()
	for rows.Next() {
		var h, b int
		f.must(rows.Scan(&h, &b))
		held, booked = append(held, h), append(booked, b)
	}
	f.must(rows.Err())
	return held, booked
}

// expectNights fails unless every night of [day(0), day(3)) has want held
// and booked rooms.
func (f *fixture) expectNights(rt int64, wantHeld, wantBooked int) {
	f.t.Helper()
	held, booked := f.nights(rt, day(0), day(3))
	if len(held) != 3 || !allEqual(held, wantHeld) || !allEqual(booked, wantBooked) {
		f.t.Errorf("room type %d: held %v booked %v, want %d and %d on 3 nights", rt, held, booked, wantHeld, wantBooked)
	}
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	f.must(f.pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

// charges counts the fake's charges for a booking.
func (f *fixture) charges(bookingID int64) int {
	f.t.Helper()
	return f.count(`SELECT COUNT(*)::int FROM fake_provider_charges c JOIN bookings b
		ON c.idempotency_key = 'booking-' || b.payment_key WHERE b.id = $1`, bookingID)
}

func (f *fixture) refunds(bookingID int64) int {
	f.t.Helper()
	return f.count(`SELECT COUNT(*)::int FROM fake_provider_refunds r JOIN bookings b
		ON r.idempotency_key = 'refund-' || b.payment_key WHERE b.id = $1`, bookingID)
}

func (f *fixture) holdStatus(id int64) hold.Status {
	f.t.Helper()
	var s string
	f.must(f.pool.QueryRow(context.Background(), `SELECT status FROM holds WHERE id = $1`, id).Scan(&s))
	return hold.Status(s)
}

// invariantSQL is section 6.6's ledger check: every held and booked room is
// explained by exactly one hold or booking. Fixture nights start at 0.
const invariantSQL = `
SELECT i.room_type_id, i.night, i.held, i.booked,
       (SELECT COUNT(*)::int FROM holds h
        WHERE h.room_type_id = i.room_type_id AND i.night >= h.check_in AND i.night < h.check_out
          AND (h.status = 'active'
               OR (h.status = 'booked' AND EXISTS (
                     SELECT 1 FROM bookings b WHERE b.hold_id = h.id AND b.status = 'pending')))) AS want_held,
       (SELECT COUNT(*)::int FROM bookings b JOIN holds h ON h.id = b.hold_id
        WHERE h.room_type_id = i.room_type_id AND i.night >= h.check_in AND i.night < h.check_out
          AND b.status = 'confirmed') AS want_booked
FROM inventory i
WHERE i.room_type_id = ANY($1)
ORDER BY i.room_type_id, i.night`

func (f *fixture) checkInvariant(rts ...int64) {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), invariantSQL, rts)
	f.must(err)
	defer rows.Close()
	n := 0
	for rows.Next() {
		var rt int64
		var night time.Time
		var held, booked, wantHeld, wantBooked int
		f.must(rows.Scan(&rt, &night, &held, &booked, &wantHeld, &wantBooked))
		n++
		if held != wantHeld || booked != wantBooked {
			f.t.Errorf("invariant: room type %d night %s: held %d booked %d, want %d and %d",
				rt, night.Format(time.DateOnly), held, booked, wantHeld, wantBooked)
		}
	}
	f.must(rows.Err())
	if n == 0 {
		f.t.Error("invariant: no inventory rows checked")
	}
}

// stubProvider wraps the fake, replacing calls that are set.
type stubProvider struct {
	payment.Provider
	charge func(ctx context.Context, req payment.ChargeRequest) (payment.Charge, error)
	refund func(ctx context.Context, req payment.RefundRequest) (payment.Refund, error)
}

func (s stubProvider) Charge(ctx context.Context, req payment.ChargeRequest) (payment.Charge, error) {
	if s.charge != nil {
		return s.charge(ctx, req)
	}
	return s.Provider.Charge(ctx, req)
}

func (s stubProvider) Refund(ctx context.Context, req payment.RefundRequest) (payment.Refund, error) {
	if s.refund != nil {
		return s.refund(ctx, req)
	}
	return s.Provider.Refund(ctx, req)
}

var errProviderDown = errors.New("stub: provider down")

// concurrently runs fn(i) for i in [0, n) on n goroutines released together
// by a barrier.
func concurrently(n int, fn func(i int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			fn(i)
		}(i)
	}
	close(start)
	wg.Wait()
}

func allEqual(got []int, want int) bool {
	for _, g := range got {
		if g != want {
			return false
		}
	}
	return true
}

var keySeq atomic.Int64

// newKey returns an Idempotency-Key no other call in this run returns.
func newKey() string { return fmt.Sprintf("k-%d-%d", time.Now().UnixNano(), keySeq.Add(1)) }

func isDeadlock(err error) bool { return err != nil && strings.Contains(err.Error(), "40P01") }
