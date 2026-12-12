package hold

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// These tests need a migrated Postgres. They run in CI and are skipped
// locally unless TEST_DATABASE_URL is set.
//
// Concurrency tests need several connections to see each other's commits,
// so unlike the rolled-back transactions elsewhere they commit real rows.
// To stay safe next to other packages running in parallel on the same
// database (spec 009, section 8):
//   - each test makes its own hotel in a unique city and users with a unique
//     email domain;
//   - t.Cleanup deletes holds, then users (holds.user_id is ON DELETE
//     RESTRICT), then the hotel (cascades to room types and inventory);
//   - each test holds the catalog test lock shared, so cmd/seed's TRUNCATE
//     tests (which hold it exclusively) never run alongside it;
//   - ExpireHolds runs only with a pinned 2020 clock, so it can never sweep
//     another test's real-clock holds, and only while the test holds the
//     expiry test lock exclusively, so two sweeping tests (here and in
//     internal/httpapi) never expire each other's pinned holds.

// catalogTestLock: see testPool (same value in cmd/seed and internal/hotel).
const catalogTestLock = 20091

// expiryTestLock is held exclusively by every test that calls ExpireHolds
// (same value in internal/httpapi).
const expiryTestLock = 20092

// lockExpiry takes the expiry test lock until the test ends. Call it before
// newFixture so the lock is released after the fixture's cleanup.
func lockExpiry(t *testing.T) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, expiryTestLock); err != nil {
		t.Fatal(err)
	}
}

// pinned is the clock for tests that call ExpireHolds.
var pinned = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// day0 is the first night used by fixtures; far ahead of any real date.
var day0 = time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)

func day(n int) time.Time { return day0.AddDate(0, 0, n) }

func testPool(t *testing.T) *pgxpool.Pool {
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
	if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, catalogTestLock); err != nil {
		t.Fatal(err)
	}
	// Registered first, so it runs last: after the fixture's cleanup deletes.
	t.Cleanup(func() { _ = lockConn.Close(ctx) })
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 20 // enough for real lock contention, well under max_connections
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// testTx is a transaction that is always rolled back, for tests that need
// no second connection.
func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	return tx
}

// fixture is one committed hotel with room types, plus users, all removed
// by t.Cleanup.
type fixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	repo   *Repository
	city   string
	domain string
	hotel  int64

	mu      sync.Mutex
	userIDs []int64 // every user made so far; its length numbers the next email
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testPool(t)
	tag := fmt.Sprintf("%s-%d", strings.NewReplacer("/", "-", " ", "-").Replace(t.Name()), time.Now().UnixNano())
	f := &fixture{
		t: t, pool: pool, repo: NewRepository(pool),
		city:   "TestCity-" + tag,
		domain: strings.ToLower(tag) + ".holds.test",
	}
	f.must(pool.QueryRow(context.Background(),
		`INSERT INTO hotels (name, city, stars, rating) VALUES ('Hold Test Hotel', $1, 4, 8.5) RETURNING id`,
		f.city).Scan(&f.hotel))
	t.Cleanup(f.cleanup)
	return f
}

func (f *fixture) cleanup() {
	ctx := context.Background()
	f.mu.Lock()
	ids := f.userIDs
	f.mu.Unlock()
	// Foreign-key-safe order: holds, then users, then the hotel.
	if _, err := f.pool.Exec(ctx, `
		DELETE FROM holds WHERE user_id = ANY($1)
		   OR room_type_id IN (SELECT id FROM room_types WHERE hotel_id = $2)`, ids, f.hotel); err != nil {
		f.t.Errorf("cleanup holds: %v", err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, ids); err != nil {
		f.t.Errorf("cleanup users: %v", err)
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

// roomType adds a room type with inventory rows for nights [from, to).
// price(n) gives night n's price; total is the same every night.
func (f *fixture) roomType(capacity, total int, from, to time.Time, price func(time.Time) string) int64 {
	f.t.Helper()
	ctx := context.Background()
	var id int64
	f.must(f.pool.QueryRow(ctx,
		`INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, 'Test room', $2, 1000) RETURNING id`,
		f.hotel, capacity).Scan(&id))
	for d := from; d.Before(to); d = d.AddDate(0, 0, 1) {
		_, err := f.pool.Exec(ctx,
			`INSERT INTO inventory (room_type_id, night, total, price) VALUES ($1, $2, $3, $4::numeric)`,
			id, d, total, price(d))
		f.must(err)
	}
	return id
}

func price(p string) func(time.Time) string { return func(time.Time) string { return p } }

// users adds n guests and returns their IDs.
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

func (f *fixture) setInventory(roomType int64, night time.Time, total, held, booked int) {
	f.t.Helper()
	_, err := f.pool.Exec(context.Background(),
		`UPDATE inventory SET total = $3, held = $4, booked = $5 WHERE room_type_id = $1 AND night = $2`,
		roomType, night, total, held, booked)
	f.must(err)
}

// held returns inventory.held per night of [from, to) for a room type.
func (f *fixture) held(roomType int64, from, to time.Time) []int {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(),
		`SELECT held FROM inventory WHERE room_type_id = $1 AND night >= $2 AND night < $3 ORDER BY night`,
		roomType, from, to)
	f.must(err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[int])
	f.must(err)
	return got
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	f.must(f.pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

func (f *fixture) input(user, roomType int64, in, out time.Time, guests int, key string) CreateInput {
	return CreateInput{UserID: user, RoomTypeID: roomType, CheckIn: in, CheckOut: out, Guests: guests, IdempotencyKey: key}
}

// concurrently runs fn(i) for i in [0, n) on n goroutines released together
// by a barrier, and returns each call's error.
func concurrently(n int, fn func(i int) error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = fn(i)
		}(i)
	}
	close(start)
	wg.Wait()
	return errs
}

func allEqual(got []int, want int) bool {
	for _, g := range got {
		if g != want {
			return false
		}
	}
	return true
}
