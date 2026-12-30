package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/artaro/roomlock/api/internal/auth"
	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/experiment"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/payment"
)

// These tests run the real router on real Postgres. Like internal/hold's
// concurrency tests they commit rows, so they follow spec 009 section 8:
// each test has its own hotel (unique city) and users (unique email
// domain), and t.Cleanup deletes holds, then users, then the hotel. They
// hold the catalog test lock shared (cmd/seed holds it exclusively while
// it TRUNCATEs), and a test that calls ExpireHolds also holds the expiry
// test lock and uses the pinned 2020 clock. Same keys as internal/hold.
const (
	catalogTestLock = 20091
	expiryTestLock  = 20092
)

var pinnedNow = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// night0 is the first night fixtures use: far from any real date.
var night0 = time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)

func night(n int) time.Time { return night0.AddDate(0, 0, n) }
func date(n int) string     { return night(n).Format(time.DateOnly) }

type holdIntegration struct {
	t      *testing.T
	h      http.Handler
	pool   *pgxpool.Pool
	holds  *hold.Repository
	books  *booking.Service // spec 010; its provider can be swapped per test
	fake   *payment.Fake
	city   string
	domain string
	hotel  int64

	mu      sync.Mutex
	now     time.Time // zero means the real clock
	userIDs []int64
}

func (it *holdIntegration) clock() time.Time {
	it.mu.Lock()
	defer it.mu.Unlock()
	if it.now.IsZero() {
		return time.Now()
	}
	return it.now
}

func (it *holdIntegration) setNow(t time.Time) {
	it.mu.Lock()
	defer it.mu.Unlock()
	it.now = t
}

func advisoryLock(t *testing.T, url, sql string, key int) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) }) // runs after later cleanups
	if _, err := conn.Exec(ctx, sql, key); err != nil {
		t.Fatal(err)
	}
}

// newHoldIntegration builds the fixture. sweeps says the test will call
// ExpireHolds, so it takes the expiry test lock and pins the clock.
func newHoldIntegration(t *testing.T, sweeps bool) *holdIntegration {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	if sweeps {
		advisoryLock(t, url, `SELECT pg_advisory_lock($1)`, expiryTestLock)
	}
	advisoryLock(t, url, `SELECT pg_advisory_lock_shared($1)`, catalogTestLock)
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 20
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	tag := fmt.Sprintf("%s-%d", strings.NewReplacer("/", "-", " ", "-").Replace(t.Name()), time.Now().UnixNano())
	it := &holdIntegration{
		t: t, pool: pool, holds: hold.NewRepository(pool),
		city: "TestCity-" + tag, domain: strings.ToLower(tag) + ".holds-http.test",
	}
	if sweeps {
		it.now = pinnedNow
	}
	it.must(pool.QueryRow(ctx, `INSERT INTO hotels (name, city, stars, rating) VALUES ('HTTP Hold Hotel', $1, 4, 8.5) RETURNING id`, it.city).Scan(&it.hotel))
	t.Cleanup(it.cleanup)
	it.fake = payment.NewFake(pool)
	it.books = booking.NewService(pool, it.fake, 500*time.Millisecond) // as booking.testTimeout
	it.h = it.router(slog.New(slog.NewTextHandler(io.Discard, nil)), it.books)
	return it
}

// router builds the real router on the fixture's pool with a logger and a
// booking service of the test's choice.
func (it *holdIntegration) router(logger *slog.Logger, books BookingService) http.Handler {
	return NewRouter(Deps{
		Logger: logger, DB: it.pool, Hotels: hotel.NewRepository(it.pool),
		Now: it.clock, Auth: auth.Service{Repository: auth.NewRepository(it.pool)}, Holds: it.holds, Bookings: books,
		Experiments: experiment.NewRepository(it.pool),
	})
}

func (it *holdIntegration) cleanup() {
	ctx := context.Background()
	it.mu.Lock()
	ids := it.userIDs
	it.mu.Unlock()
	// Spec 010: the fake provider's rows of this test's bookings, then the
	// bookings go with their holds (ON DELETE CASCADE).
	for _, table := range []string{"fake_provider_refunds", "fake_provider_charges"} {
		if _, err := it.pool.Exec(ctx, `
			DELETE FROM `+table+` WHERE idempotency_key IN (
				SELECT p || b.payment_key::text FROM bookings b, (VALUES ('booking-'), ('refund-')) v(p)
				WHERE b.user_id = ANY($1))`, ids); err != nil {
			it.t.Errorf("cleanup %s: %v", table, err)
		}
	}
	// An outbox relay in another package's test updates every booking's events, and this deletes
	// them: wait for that test (its lock 20093), or the two can deadlock.
	if _, err := it.pool.Exec(ctx, `
		WITH l AS MATERIALIZED (SELECT pg_advisory_xact_lock_shared(20093))
		DELETE FROM holds USING l WHERE user_id = ANY($1)
		   OR room_type_id IN (SELECT id FROM room_types WHERE hotel_id = $2)`, ids, it.hotel); err != nil {
		it.t.Errorf("cleanup holds: %v", err)
	}
	if _, err := it.pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, ids); err != nil {
		it.t.Errorf("cleanup users: %v", err)
	}
	if _, err := it.pool.Exec(ctx, `DELETE FROM hotels WHERE id = $1`, it.hotel); err != nil {
		it.t.Errorf("cleanup hotel: %v", err)
	}
}

func (it *holdIntegration) must(err error) {
	it.t.Helper()
	if err != nil {
		it.t.Fatal(err)
	}
}

// roomType adds a room type with inventory rows for nights [0, nights).
func (it *holdIntegration) roomType(capacity, total, nights int, price string) int64 {
	it.t.Helper()
	ctx := context.Background()
	var id int64
	it.must(it.pool.QueryRow(ctx, `INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, 'Room', $2, 1000) RETURNING id`, it.hotel, capacity).Scan(&id))
	_, err := it.pool.Exec(ctx, `
		INSERT INTO inventory (room_type_id, night, total, price)
		SELECT $1, d::date, $2, $3::numeric FROM generate_series($4::date, $5::date, interval '1 day') AS d`,
		id, total, price, night(0), night(nights-1))
	it.must(err)
	return id
}

// user adds a guest (or admin) with an active session and returns its
// ID and cookie value. No Argon2id: the session row is written directly,
// valid from 2019 to 2040 so it works under every clock the tests set.
func (it *holdIntegration) user(role string) (int64, string) {
	it.t.Helper()
	ctx := context.Background()
	token, hash, err := auth.NewToken()
	it.must(err)
	it.mu.Lock()
	n := len(it.userIDs)
	it.mu.Unlock()
	var id int64
	it.must(it.pool.QueryRow(ctx, `INSERT INTO users (email, password_hash, role) VALUES ($1, 'x', $2) RETURNING id`,
		fmt.Sprintf("u%d@%s", n, it.domain), role).Scan(&id))
	it.mu.Lock()
	it.userIDs = append(it.userIDs, id)
	it.mu.Unlock()
	_, err = it.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, '2019-01-01', '2040-01-01')`, hash, id)
	it.must(err)
	return id, token
}

func (it *holdIntegration) held(roomType int64, nights int) []int {
	it.t.Helper()
	rows, err := it.pool.Query(context.Background(),
		`SELECT held FROM inventory WHERE room_type_id = $1 AND night >= $2 AND night < $3 ORDER BY night`,
		roomType, night(0), night(nights))
	it.must(err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[int])
	it.must(err)
	return got
}

func (it *holdIntegration) count(sql string, args ...any) int {
	it.t.Helper()
	var n int
	it.must(it.pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

func holdJSONBody(roomType int64, in, out, guests int) string {
	return fmt.Sprintf(`{"roomTypeId":%d,"checkIn":%q,"checkOut":%q,"guests":%d}`, roomType, date(in), date(out), guests)
}

type holdResp struct {
	Data holdJSON `json:"data"`
}

func decodeHold(t *testing.T, b []byte) holdJSON {
	t.Helper()
	var r holdResp
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("body %s: %v", b, err)
	}
	return r.Data
}

// raceHTTP sends n requests released together and returns their responses.
func raceHTTP(h http.Handler, n int, q func(i int) req) []*responseRecorder {
	out := make([]*responseRecorder, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := q(i)
			<-start
			rec := r.do(h)
			out[i] = &responseRecorder{code: rec.Code, body: rec.Body.String()}
		}(i)
	}
	close(start)
	wg.Wait()
	return out
}

type responseRecorder struct {
	code int
	body string
}

// codes counts responses by "status error-code".
func codes(rs []*responseRecorder) map[string]int {
	m := map[string]int{}
	for _, r := range rs {
		k := fmt.Sprint(r.code)
		if r.code >= 400 {
			var e errorBody
			_ = json.Unmarshal([]byte(r.body), &e)
			k += " " + e.Error
		}
		m[k]++
	}
	return m
}

// Spec 009 R3: 201, no-store, and the exact JSON shape.
func TestHTTPCreateHold_R3_Returns201AndNoStore(t *testing.T) {
	it := newHoldIntegration(t, false)
	rt := it.roomType(2, 5, 5, "1200.25")
	_, token := it.user("guest")
	rec := postHold(token, holdJSONBody(rt, 0, 3, 2), key("r3")).do(it.h)
	if rec.Code != http.StatusCreated || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, Cache-Control %q; body %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body)
	}
	var raw map[string]map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(raw["data"]))
	for k := range raw["data"] {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"checkIn", "checkOut", "createdAt", "expiresAt", "guests", "hotelId", "id", "nights", "roomTypeId", "status", "totalPrice"}; !slices.Equal(keys, want) {
		t.Errorf("fields = %v, want %v", keys, want)
	}
	h := decodeHold(t, rec.Body.Bytes())
	created, err1 := time.Parse(time.RFC3339, h.CreatedAt)
	expires, err2 := time.Parse(time.RFC3339, h.ExpiresAt)
	switch {
	case err1 != nil || err2 != nil || !strings.HasSuffix(h.CreatedAt, "Z") || !strings.HasSuffix(h.ExpiresAt, "Z"):
		t.Errorf("timestamps %q, %q: want RFC 3339 UTC with Z", h.CreatedAt, h.ExpiresAt)
	case expires.Sub(created) != 10*time.Minute:
		t.Errorf("expiresAt - createdAt = %v, want 10m", expires.Sub(created))
	case h.HotelID != it.hotel || h.RoomTypeID != rt || h.CheckIn != date(0) || h.CheckOut != date(3) || h.Nights != 3 || h.Guests != 2:
		t.Errorf("hold = %+v", h)
	case h.TotalPrice != "3600.75" || h.Status != "active":
		t.Errorf("totalPrice %s status %s, want 3600.75 active", h.TotalPrice, h.Status)
	}
	if got := it.held(rt, 5); !slices.Equal(got, []int{1, 1, 1, 0, 0}) {
		t.Errorf("held = %v", got)
	}
}

// Spec 009 R5: 200 on replay, 409 on a changed request, and R2 runs first.
func TestHTTPCreateHold_R5_IdempotencyHTTPStatusAndOrder(t *testing.T) {
	it := newHoldIntegration(t, false)
	rt := it.roomType(2, 1, 5, "100.00")
	_, a := it.user("guest")
	_, b := it.user("guest")
	today := time.Date(2031, 3, 1, 12, 0, 0, 0, time.UTC) // checkIn date(0) is "today"
	it.setNow(today)

	first := postHold(a, holdJSONBody(rt, 0, 2, 2), key("hold-1")).do(it.h)
	if first.Code != http.StatusCreated {
		t.Fatalf("first: %d %s", first.Code, first.Body)
	}
	replay := postHold(a, holdJSONBody(rt, 0, 2, 2), key("hold-1")).do(it.h)
	if replay.Code != http.StatusOK || decodeHold(t, replay.Body.Bytes()) != decodeHold(t, first.Body.Bytes()) {
		t.Errorf("replay: %d %s; want 200 and the same hold", replay.Code, replay.Body)
	}
	conflict := postHold(a, holdJSONBody(rt, 0, 3, 2), key("hold-1")).do(it.h)
	if e := decodeError(t, conflict.Body); conflict.Code != 409 || e.Error != "idempotency_conflict" || e.Details == nil || e.Details.Field != "Idempotency-Key" {
		t.Errorf("changed request: %d %s", conflict.Code, conflict.Body)
	}
	// An R2-invalid payload with a used key is a 400, not a conflict.
	if rec := postHold(a, holdJSONBody(rt, 0, 2, 11), key("hold-1")).do(it.h); rec.Code != 400 {
		t.Errorf("guests 11 with a used key: %d %s, want 400", rec.Code, rec.Body)
	}
	// User B's identical key is not user A's; the one room is taken, so 409.
	if rec := postHold(b, holdJSONBody(rt, 0, 2, 2), key("hold-1")).do(it.h); rec.Code != 409 || decodeError(t, rec.Body).Error != "no_availability" {
		t.Errorf("user B, same key: %d %s, want 409 no_availability", rec.Code, rec.Body)
	}
	// After UTC midnight checkIn is in the past: R2 answers 400 before R5.
	it.setNow(today.Add(13 * time.Hour))
	if rec := postHold(a, holdJSONBody(rt, 0, 2, 2), key("hold-1")).do(it.h); rec.Code != 400 || decodeError(t, rec.Body).Details.Field != "checkIn" {
		t.Errorf("replay after midnight: %d %s, want 400 on checkIn", rec.Code, rec.Body)
	}
	if got := it.held(rt, 2); !slices.Equal(got, []int{1, 1}) {
		t.Errorf("held = %v, want [1 1]", got)
	}
}

// Spec 009 R6: no oversell over HTTP.
func TestHTTPCreateHold_R6_NoOversellOverHTTP(t *testing.T) {
	for _, free := range []int{1, 3} {
		t.Run(fmt.Sprintf("%d free", free), func(t *testing.T) {
			it := newHoldIntegration(t, false)
			rt := it.roomType(2, 10, 3, "100.00")
			_, err := it.pool.Exec(context.Background(), `UPDATE inventory SET booked = $3 WHERE room_type_id = $1 AND night = $2`, rt, night(1), 10-free)
			it.must(err)
			tokens := make([]string, 100)
			for i := range tokens {
				_, tokens[i] = it.user("guest")
			}
			got := codes(raceHTTP(it.h, 100, func(i int) req {
				return postHold(tokens[i], holdJSONBody(rt, 0, 3, 2), key(fmt.Sprintf("k-%d", i)))
			}))
			if got["201"] != free || got["409 no_availability"] != 100-free || len(got) != 2 {
				t.Errorf("responses = %v, want %d x 201 and %d x 409 no_availability", got, free, 100-free)
			}
			if h := it.held(rt, 3); !slices.Equal(h, []int{free, free, free}) {
				t.Errorf("held = %v, want %d every night", h, free)
			}
			if n := it.count(`SELECT count(*) FROM holds WHERE room_type_id = $1 AND status = 'active'`, rt); n != free {
				t.Errorf("%d active holds, want %d", n, free)
			}
		})
	}
}

// Spec 009 R7: overlapping stays over HTTP, no deadlock.
func TestHTTPCreateHold_R7_OverlappingStaysOverHTTP(t *testing.T) {
	it := newHoldIntegration(t, false)
	rt := it.roomType(2, 100, 5, "100.00")
	stays := [][2]int{{0, 3}, {1, 4}, {2, 5}, {0, 5}}
	tokens := make([]string, 40)
	for i := range tokens {
		_, tokens[i] = it.user("guest")
	}
	got := codes(raceHTTP(it.h, 40, func(i int) req {
		s := stays[i%4]
		return postHold(tokens[i], holdJSONBody(rt, s[0], s[1], 1), key("k"))
	}))
	if got["201"] != 40 {
		t.Errorf("responses = %v, want 40 x 201", got)
	}
	want := make([]int, 5)
	for i := 0; i < 40; i++ {
		for n := stays[i%4][0]; n < stays[i%4][1]; n++ {
			want[n]++
		}
	}
	if h := it.held(rt, 5); !slices.Equal(h, want) {
		t.Errorf("held = %v, want %v", h, want)
	}
}

// Spec 009 R8: 50 identical retries on the last room over HTTP.
func TestHTTPCreateHold_R8_ConcurrentReplayOverHTTP(t *testing.T) {
	it := newHoldIntegration(t, false)
	rt := it.roomType(2, 1, 3, "100.00")
	_, token := it.user("guest")
	rs := raceHTTP(it.h, 50, func(int) req { return postHold(token, holdJSONBody(rt, 0, 3, 2), key("same-key")) })
	if got := codes(rs); got["201"] != 1 || got["200"] != 49 {
		t.Errorf("responses = %v, want 1 x 201 and 49 x 200", got)
	}
	first := decodeHold(t, []byte(rs[0].body))
	for _, r := range rs {
		if h := decodeHold(t, []byte(r.body)); h.ID != first.ID || h.TotalPrice != first.TotalPrice || h.CreatedAt != first.CreatedAt || h.ExpiresAt != first.ExpiresAt {
			t.Errorf("hold %+v differs from %+v", h, first)
		}
	}
	if h := it.held(rt, 3); !slices.Equal(h, []int{1, 1, 1}) {
		t.Errorf("held = %v", h)
	}
	if n := it.count(`SELECT count(*) FROM holds WHERE room_type_id = $1`, rt); n != 1 {
		t.Errorf("%d holds, want 1", n)
	}
}

// Spec 009 R9: auth, id validation before Postgres, owner only (not even an
// admin sees another user's hold), read-time expiry, and 500.
func TestHTTPGetHold_R9_ValidationAuthIDORAndNoStore(t *testing.T) {
	t.Run("bad ids skip the database; errors map", func(t *testing.T) {
		f := &fakeHolds{err: errDBDown}
		h, token := holdRouter(t, f, nil)
		for _, id := range []string{"0", "-1", "011", "+1", "abc", "1.5", "9223372036854775808"} {
			rec := req{method: "GET", path: "/holds/" + id, cookies: cookie(token)}.do(h)
			if e := decodeError(t, rec.Body); rec.Code != 400 || e.Details == nil || e.Details.Field != "id" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("id %q: %d %s", id, rec.Code, rec.Body)
			}
		}
		if f.gets != 0 {
			t.Errorf("GetHold called %d times for bad ids", f.gets)
		}
		if rec := (req{method: "GET", path: "/holds/9223372036854775807", cookies: cookie(token)}).do(h); rec.Code != 500 || decodeError(t, rec.Body).Error != "internal_error" {
			t.Errorf("database error: %d %s", rec.Code, rec.Body)
		}
		if rec := (req{method: "GET", path: "/holds/abc"}).do(h); rec.Code != 401 {
			t.Errorf("no cookie: %d, want 401 before id validation", rec.Code)
		}
	})

	t.Run("real database", func(t *testing.T) {
		it := newHoldIntegration(t, false)
		rt := it.roomType(2, 5, 3, "100.00")
		_, owner := it.user("guest")
		_, other := it.user("guest")
		_, admin := it.user("admin")
		created := postHold(owner, holdJSONBody(rt, 0, 3, 2), key("k")).do(it.h)
		if created.Code != 201 {
			t.Fatalf("create: %d %s", created.Code, created.Body)
		}
		h := decodeHold(t, created.Body.Bytes())
		path := fmt.Sprint("/holds/", h.ID)

		rec := req{method: "GET", path: path, cookies: cookie(owner)}.do(it.h)
		if rec.Code != 200 || decodeHold(t, rec.Body.Bytes()) != h || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("owner: %d %s", rec.Code, rec.Body)
		}
		for name, token := range map[string]string{"another guest": other, "an admin": admin} {
			if rec := (req{method: "GET", path: path, cookies: cookie(token)}).do(it.h); rec.Code != 404 || decodeError(t, rec.Body).Error != "not_found" {
				t.Errorf("%s: %d %s, want 404", name, rec.Code, rec.Body)
			}
		}
		if rec := (req{method: "GET", path: fmt.Sprint("/holds/", h.ID+1_000_000), cookies: cookie(owner)}).do(it.h); rec.Code != 404 {
			t.Errorf("unknown id: %d", rec.Code)
		}
		if rec := (req{method: "GET", path: path}).do(it.h); rec.Code != 401 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("no cookie: %d", rec.Code)
		}
		expires, _ := time.Parse(time.RFC3339, h.ExpiresAt)
		it.setNow(expires)
		if rec := (req{method: "GET", path: path, cookies: cookie(owner)}).do(it.h); rec.Code != 200 || decodeHold(t, rec.Body.Bytes()).Status != "expired" {
			t.Errorf("at expiresAt: %d %s, want status expired", rec.Code, rec.Body)
		}
		if n := it.count(`SELECT count(*) FROM holds WHERE id = $1 AND status = 'active'`, h.ID); n != 1 {
			t.Error("GET changed the hold row")
		}
	})
}

// Spec 009 R11: search and hotel detail over HTTP follow holds and expiry.
func TestHTTPHolds_R11_SearchAndDetailEndpointsReflectHolds(t *testing.T) {
	it := newHoldIntegration(t, true) // pinned clock: ExpireHolds runs below
	rt := it.roomType(2, 1, 3, "1500.00")
	_, a := it.user("guest")
	_, b := it.user("guest")
	query := fmt.Sprintf("checkIn=%s&checkOut=%s&guests=2", date(0), date(3))
	detail := func() hotel.Availability {
		t.Helper()
		rec := req{method: "GET", path: fmt.Sprintf("/hotels/%d?%s", it.hotel, query)}.do(it.h)
		var body struct {
			Data hotel.HotelDetail `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 || len(body.Data.RoomTypes) != 1 {
			t.Fatalf("detail: %d %s", rec.Code, rec.Body)
		}
		return *body.Data.RoomTypes[0].Availability
	}
	listed := func() bool {
		t.Helper()
		rec := req{method: "GET", path: "/hotels?city=" + it.city + "&" + query}.do(it.h)
		var body struct {
			Data []hotel.Result `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
			t.Fatalf("search: %d %s", rec.Code, rec.Body)
		}
		return len(body.Data) == 1
	}

	before := detail()
	if !before.Available || before.RoomsLeft != 1 || !listed() {
		t.Fatalf("before: %+v", before)
	}
	rec := postHold(a, holdJSONBody(rt, 0, 3, 2), key("a")).do(it.h)
	if rec.Code != 201 || decodeHold(t, rec.Body.Bytes()).TotalPrice != *before.TotalPrice {
		t.Fatalf("hold: %d %s; want totalPrice %s", rec.Code, rec.Body, *before.TotalPrice)
	}
	if after := detail(); after.Available || after.RoomsLeft != 0 || after.TotalPrice != nil {
		t.Errorf("after hold: %+v, want unavailable, 0 left, null price", after)
	}
	if listed() {
		t.Error("sold-out hotel still in search")
	}
	if n, err := it.holds.ExpireHolds(context.Background(), pinnedNow.Add(hold.HoldTTL), 100); err != nil || n != 1 {
		t.Fatalf("ExpireHolds = %d, %v", n, err)
	}
	if again := detail(); !again.Available || again.RoomsLeft != 1 || !listed() {
		t.Errorf("after expiry: %+v, listed %v", again, listed())
	}
	if rec := postHold(b, holdJSONBody(rt, 0, 3, 2), key("b")).do(it.h); rec.Code != 201 {
		t.Errorf("new hold after expiry: %d %s", rec.Code, rec.Body)
	}
}

// Spec 009 R15: the per-user cap over HTTP.
func TestHTTPCreateHold_R15_ActiveHoldCapOverHTTP(t *testing.T) {
	t.Run("sixth hold and replay", func(t *testing.T) {
		it := newHoldIntegration(t, false)
		rt := it.roomType(2, 20, 3, "100.00")
		_, token := it.user("guest")
		for i := 0; i < 5; i++ {
			if rec := postHold(token, holdJSONBody(rt, 0, 3, 1), key(fmt.Sprint("k-", i))).do(it.h); rec.Code != 201 {
				t.Fatalf("hold %d: %d %s", i+1, rec.Code, rec.Body)
			}
		}
		rec := postHold(token, holdJSONBody(rt, 0, 3, 1), key("k-6")).do(it.h)
		if e := decodeError(t, rec.Body); rec.Code != 409 || e.Error != "too_many_holds" || e.Details != nil || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("6th: %d %s", rec.Code, rec.Body)
		}
		if rec := postHold(token, holdJSONBody(rt, 0, 3, 1), key("k-0")).do(it.h); rec.Code != 200 {
			t.Errorf("replay at the cap: %d %s, want 200", rec.Code, rec.Body)
		}
	})
	t.Run("20 in parallel", func(t *testing.T) {
		it := newHoldIntegration(t, false)
		rt := it.roomType(2, 20, 3, "100.00")
		_, token := it.user("guest")
		got := codes(raceHTTP(it.h, 20, func(i int) req {
			return postHold(token, holdJSONBody(rt, 0, 3, 1), key(fmt.Sprint("k-", i)))
		}))
		if got["201"] != 5 || got["409 too_many_holds"] != 15 || len(got) != 2 {
			t.Errorf("responses = %v, want 5 x 201 and 15 x 409 too_many_holds", got)
		}
	})
}
