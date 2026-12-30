package searchcache

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/artaro/roomlock/api/internal/auth"
	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/httpapi"
	"github.com/artaro/roomlock/api/internal/payment"
)

// These tests commit real holds and bookings, so they follow spec 009 section
// 8: their own hotels and users, removed at the end, and the catalog test lock
// held shared. Every search and hold is for the two nights of search().

// expiryTestLock is held by every test that calls ExpireHolds (same value in
// internal/hold, internal/booking and internal/httpapi).
const expiryTestLock = 20092

// pinned is the clock of a test that calls ExpireHolds, so that it never
// expires another test's holds.
var pinned = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

type database struct {
	t      *testing.T
	pool   *pgxpool.Pool
	hotels []int64
	users  []int64
}

// newDatabase connects to Postgres. sweeps says the test calls ExpireHolds.
func newDatabase(t *testing.T, sweeps bool) *database {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	lock := func(sql string, key int) {
		conn, err := pgx.Connect(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close(ctx) }) // after the rows are gone
		if _, err := conn.Exec(ctx, sql, key); err != nil {
			t.Fatal(err)
		}
	}
	if sweeps {
		lock(`SELECT pg_advisory_lock($1)`, expiryTestLock)
	}
	lock(`SELECT pg_advisory_lock_shared($1)`, catalogTestLock)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	d := &database{t: t, pool: pool}
	t.Cleanup(d.cleanup)
	return d
}

func (d *database) cleanup() {
	for _, s := range []struct {
		sql string
		ids []int64
	}{
		{`DELETE FROM fake_provider_refunds WHERE idempotency_key IN
			(SELECT 'refund-' || payment_key FROM bookings WHERE user_id = ANY($1))`, d.users},
		{`DELETE FROM fake_provider_charges WHERE idempotency_key IN
			(SELECT 'booking-' || payment_key FROM bookings WHERE user_id = ANY($1))`, d.users},
		// An outbox relay in another package's test updates every booking's events, and this
		// deletes them: wait for that test (its lock 20093), or the two can deadlock.
		{`WITH l AS MATERIALIZED (SELECT pg_advisory_xact_lock_shared(20093))
			DELETE FROM bookings USING l WHERE user_id = ANY($1)`, d.users},
		{`DELETE FROM holds WHERE user_id = ANY($1)`, d.users},
		{`DELETE FROM users WHERE id = ANY($1)`, d.users},
		{`DELETE FROM hotels WHERE id = ANY($1)`, d.hotels},
	} {
		if _, err := d.pool.Exec(context.Background(), s.sql, s.ids); err != nil {
			d.t.Errorf("cleanup: %v", err)
		}
	}
}

func (d *database) must(err error) {
	d.t.Helper()
	if err != nil {
		d.t.Fatal(err)
	}
}

// roomType adds a hotel in city with one room type for 2 guests, which has
// free[i] free rooms on night i.
func (d *database) roomType(city string, free ...int) int64 {
	d.t.Helper()
	ctx := context.Background()
	var hotelID, id int64
	d.must(d.pool.QueryRow(ctx,
		`INSERT INTO hotels (name, city, stars) VALUES ('Cache Test Hotel', $1, 4) RETURNING id`, city).Scan(&hotelID))
	d.hotels = append(d.hotels, hotelID)
	d.must(d.pool.QueryRow(ctx, `
		INSERT INTO room_types (hotel_id, name, capacity, base_price, free_cancellation)
		VALUES ($1, 'Room', 2, 100, true) RETURNING id`, hotelID).Scan(&id))
	for i, n := range free {
		_, err := d.pool.Exec(ctx, `INSERT INTO inventory (room_type_id, night, total, price) VALUES ($1, $2, $3, 100)`,
			id, search("").CheckIn.AddDate(0, 0, i), n)
		d.must(err)
	}
	return id
}

// user adds a signed-in guest and returns its ID and session cookie.
func (d *database) user() (int64, string) {
	d.t.Helper()
	ctx := context.Background()
	token, hash, err := auth.NewToken()
	d.must(err)
	var id int64
	d.must(d.pool.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id`,
		strings.ToLower(rand.Text())+"@cache.test").Scan(&id))
	d.users = append(d.users, id)
	_, err = d.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, '2019-01-01', '2040-01-01')`, hash, id)
	d.must(err)
	return id, token
}

// guest makes the real holds and bookings of one user at one time.
type guest struct {
	t     *testing.T
	id    int64
	now   time.Time
	holds *hold.Repository
	books *booking.Service
}

// guest reports its writes to changed. db is d.pool or a wrapper of it.
func (d *database) guest(db booking.DB, provider payment.Provider, now time.Time, changed func(context.Context, []string)) *guest {
	d.t.Helper()
	id, _ := d.user()
	g := &guest{t: d.t, id: id, now: now, holds: hold.NewRepository(db), books: booking.NewService(db, provider, 0)}
	g.holds.SearchChanged, g.books.SearchChanged = changed, changed
	return g
}

func (g *guest) input(roomType int64) hold.CreateInput {
	p := search("")
	return hold.CreateInput{UserID: g.id, RoomTypeID: roomType, CheckIn: p.CheckIn, CheckOut: p.CheckOut, Guests: 2, IdempotencyKey: rand.Text()}
}

func (g *guest) hold(roomType int64) int64 {
	g.t.Helper()
	res, err := g.holds.CreateHold(context.Background(), g.input(roomType), g.now)
	if err != nil {
		g.t.Fatal(err)
	}
	return res.Hold.ID
}

func (g *guest) release(holdID int64) {
	g.t.Helper()
	if _, err := g.holds.ReleaseHold(context.Background(), holdID, g.id, g.now); err != nil {
		g.t.Fatal(err)
	}
}

// expire expires the holds made at g.now and expects want of them.
func (g *guest) expire(want int) {
	g.t.Helper()
	n, err := g.holds.ExpireHolds(context.Background(), g.now.Add(hold.HoldTTL), 0)
	if err != nil || n != want {
		g.t.Fatalf("expired %d holds, %v; want %d", n, err, want)
	}
}

func (g *guest) book(holdID int64, method string, want booking.Outcome) int64 {
	g.t.Helper()
	in := booking.BookInput{UserID: g.id, HoldID: holdID, PaymentMethod: method, IdempotencyKey: fmt.Sprint(holdID, method)}
	res, err := g.books.Book(context.Background(), in, g.now)
	if err != nil || res.Outcome != want {
		g.t.Fatalf("booking with %s: outcome %d, %v; want %d", method, res.Outcome, err, want)
	}
	return res.Booking.ID
}

func (g *guest) cancel(bookingID int64) {
	g.t.Helper()
	if _, err := g.books.Cancel(context.Background(), bookingID, g.id, g.now); err != nil {
		g.t.Fatal(err)
	}
}

// refundHook runs before each refund.
type refundHook struct {
	payment.Provider
	before func()
}

func (h refundHook) Refund(ctx context.Context, r payment.RefundRequest) (payment.Refund, error) {
	h.before()
	return h.Provider.Refund(ctx, r)
}

// Spec 013 R4: each write that takes a night's last room, or gives it back,
// shows in the next search.
func TestSearchCache_R4_NextSearchShowsTheWrite(t *testing.T) {
	addr := redisAddr(t)
	d := newDatabase(t, true)
	counting := &countingHotels{Repository: hotel.NewRepository(d.pool)}
	c, _ := testCache(t, addr, counting, slow)
	// shows fails unless a search of city lists want hotels. It leaves that page
	// stored, so the next write has an old page to make stale.
	shows := func(step, city string, want int) {
		t.Helper()
		if rows := mustSearch(t, c, search(city)); len(rows) != want {
			t.Errorf("%s: search shows %d hotels, want %d", step, len(rows), want)
		}
		before := counting.n
		if mustSearch(t, c, search(city)); counting.n != before {
			t.Fatalf("%s: the page wasn't stored", step)
		}
	}

	city := randomCity()
	last := d.roomType(city, 2, 1) // full as soon as one of its nights is
	refunds := 0
	g := d.guest(d.pool, refundHook{payment.NewFake(d.pool), func() {
		refunds++
		if rows := mustSearch(t, c, search(city)); len(rows) != 1 {
			t.Error("the cancelled room isn't in search while its refund runs")
		}
	}}, pinned, c.SearchChanged)

	shows("before", city, 1)
	id := g.hold(last)
	shows("held", city, 0)
	g.release(id)
	shows("released", city, 1)
	g.hold(last)
	shows("held again", city, 0)
	g.expire(1)
	shows("expired", city, 1)
	bookingID := g.book(g.hold(last), "pm_card_ok", booking.Confirmed)
	shows("booked", city, 0)
	g.cancel(bookingID)
	shows("cancelled", city, 1)
	if refunds != 1 {
		t.Errorf("%d refunds, want 1", refunds)
	}

	// One sweep that frees two cities, one of them by two holds at once.
	two := randomCity()
	both := d.roomType(two, 2, 2)
	g.hold(last)
	g.hold(both)
	g.hold(both)
	shows("one room held", city, 0)
	shows("two rooms held", two, 0)
	g.expire(3)
	shows("one hold expired", city, 1)
	shows("two holds expired", two, 1)
}

// commitHooks is the pool, with hooks around COMMIT when they are set.
type commitHooks struct {
	*pgxpool.Pool
	before func()       // runs as COMMIT starts
	after  func() error // runs once it worked, and gives the caller its error
	err    error        // what the last real COMMIT returned
	timed  bool         // whether that COMMIT had a time limit
}

func (db *commitHooks) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := db.Pool.Begin(ctx)
	return committedTx{tx, db}, err
}

type committedTx struct {
	pgx.Tx
	db *commitHooks
}

func (tx committedTx) Commit(ctx context.Context) error {
	if tx.db.before != nil {
		tx.db.before()
	}
	_, tx.db.timed = ctx.Deadline()
	if tx.db.err = tx.Tx.Commit(ctx); tx.db.err != nil || tx.db.after == nil {
		return tx.db.err
	}
	return tx.db.after()
}

// Spec 013 R4: the version changes when the client leaves right after the
// commit, and when COMMIT worked but its answer was lost. When the client
// leaves during COMMIT, the write waits for it to finish. Otherwise the version
// would change first, and a search in between would store the old rooms under it.
func TestSearchCache_R4_VersionChangesWhateverHappensToTheCall(t *testing.T) {
	addr := redisAddr(t)
	d := newDatabase(t, true)
	c, _ := testCache(t, addr, hotel.NewRepository(d.pool), slow)
	db := &commitHooks{Pool: d.pool}
	g := d.guest(db, payment.NewFake(d.pool), pinned, c.SearchChanged)
	lost := errors.New("connection lost")

	for name, prepare := range map[string]func(roomType int64) func(context.Context) error{
		"hold": func(rt int64) func(context.Context) error {
			return func(ctx context.Context) error {
				_, err := g.holds.CreateHold(ctx, g.input(rt), g.now)
				return err
			}
		},
		"release": func(rt int64) func(context.Context) error {
			id := g.hold(rt)
			return func(ctx context.Context) error {
				_, err := g.holds.ReleaseHold(ctx, id, g.id, g.now)
				return err
			}
		},
		"expiry": func(rt int64) func(context.Context) error {
			g.hold(rt)
			return func(ctx context.Context) error {
				_, err := g.holds.ExpireHolds(ctx, g.now.Add(hold.HoldTTL), 0)
				return err
			}
		},
		"cancellation": func(rt int64) func(context.Context) error {
			id := g.book(g.hold(rt), "pm_card_ok", booking.Confirmed)
			return func(ctx context.Context) error {
				_, err := g.books.Cancel(ctx, id, g.id, g.now)
				return err
			}
		},
	} {
		for _, event := range []string{"client leaves during COMMIT", "client leaves after COMMIT", "answer lost"} {
			t.Run(name+", "+event, func(t *testing.T) {
				city := randomCity()
				write := prepare(d.roomType(city, 1, 1))
				before := version(t, c, city)
				ctx, leave := context.WithCancel(context.Background())
				defer leave()
				switch event {
				case "client leaves during COMMIT":
					db.before = leave
				case "client leaves after COMMIT":
					db.after = func() error { leave(); return nil }
				case "answer lost":
					db.after = func() error { return lost }
				}
				err := write(ctx)
				db.before, db.after = nil, nil
				if event == "answer lost" && !errors.Is(err, lost) {
					t.Errorf("the write returned %v, want the lost COMMIT", err)
				}
				if db.err != nil {
					t.Errorf("COMMIT stopped with the client: %v", db.err)
				}
				if !db.timed {
					t.Error("COMMIT has no time limit")
				}
				if version(t, c, city) == before {
					t.Error("the city kept its version")
				}
				g.expireAll(d) // the user may have only 5 holds
			})
		}
	}
}

// expireAll expires what the test's holds left active.
func (g *guest) expireAll(d *database) {
	g.t.Helper()
	_, err := d.pool.Exec(context.Background(), `UPDATE holds SET status = 'expired' WHERE user_id = $1 AND status = 'active'`, g.id)
	d.must(err)
}

func version(t *testing.T, c *Cache, city string) string {
	t.Helper()
	v, _, err := c.read(context.Background(), strings.ToLower(city), "search:page:none")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Spec 013 R4 and R5, section 6.2's race: 8 readers search all the time while a
// hotel's only room is held and released 300 times. Every search that starts
// after a write shows it, and still does 10 ms later.
func TestSearchCache_R4_RacingSearches(t *testing.T) {
	addr := redisAddr(t)
	d := newDatabase(t, false)
	c, _ := testCache(t, addr, hotel.NewRepository(d.pool), slow)
	city := randomCity()
	rt := d.roomType(city, 1, 1)
	g := d.guest(d.pool, payment.NewFake(d.pool), time.Now(), c.SearchChanged)

	ctx, stop := context.WithCancel(context.Background())
	const readers = 8
	done := make(chan error, readers)
	var searches atomic.Int64
	for range readers {
		go func() {
			for ctx.Err() == nil {
				if _, err := c.Search(context.Background(), search(city)); err != nil {
					done <- err
					return
				}
				searches.Add(1)
			}
			done <- nil
		}()
	}
	wrong, stillWrong := 0, 0
	check := func(i, want int) {
		if len(mustSearch(t, c, search(city))) != want {
			wrong++
		}
		if i%2 == 0 {
			time.Sleep(10 * time.Millisecond)
			if len(mustSearch(t, c, search(city))) != want {
				stillWrong++
			}
		}
	}
	for i := range 300 {
		id := g.hold(rt)
		check(i, 0)
		g.release(id)
		check(i, 1)
	}
	stop()
	for range readers {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if wrong+stillWrong > 0 {
		t.Errorf("%d of 600 searches right after a write were wrong, and %d of 300 were 10 ms later", wrong, stillWrong)
	}
	t.Logf("%d searches raced the 600 writes", searches.Load())
}

// Spec 013 R6: a write that leaves every night free, or full, as it was doesn't
// change the version.
func TestSearchCache_R6_VersionStaysTheSame(t *testing.T) {
	addr := redisAddr(t)
	d := newDatabase(t, true)
	c, _ := testCache(t, addr, hotel.NewRepository(d.pool), slow)
	g := d.guest(d.pool, payment.NewFake(d.pool), pinned, c.SearchChanged)
	ctx := context.Background()
	city := randomCity()
	c.SearchChanged(ctx, []string{city})
	last := version(t, c, city)
	if last == "" {
		t.Fatal("the city has no version")
	}
	same := func(step string) {
		t.Helper()
		now := version(t, c, city)
		if now != last {
			t.Errorf("%s changed the version", step)
		}
		last = now
	}
	refused := func(step string, in hold.CreateInput, want error) {
		t.Helper()
		if _, err := g.holds.CreateHold(ctx, in, g.now); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", step, err, want)
		}
		same(step)
	}

	two := d.roomType(city, 2, 2)
	in := g.input(two)
	res, err := g.holds.CreateHold(ctx, in, g.now)
	d.must(err)
	same("a hold that leaves a room")
	replay, err := g.holds.CreateHold(ctx, in, g.now)
	if err != nil || replay.Created {
		t.Fatalf("replayed hold: created %v, %v", replay.Created, err)
	}
	same("a replayed hold")
	in.Guests = 1
	refused("a key used for another hold", in, hold.ErrIdempotencyConflict)
	g.release(res.Hold.ID)
	same("a release where a room was free")
	g.release(res.Hold.ID)
	same("a repeated release")
	g.hold(two)
	g.expire(1)
	same("an expiry where a room was free")
	g.expire(0)
	same("an empty sweep")

	// With 2 rooms, a confirmation leaves 1 free: the number that counts
	// elsewhere.
	holdID := g.hold(two)
	g.book(holdID, "pm_card_declined", booking.Declined)
	same("a declined payment")
	bookingID := g.book(holdID, "pm_card_ok", booking.Confirmed)
	same("a confirmation")
	g.book(holdID, "pm_card_ok", booking.Replayed)
	same("a replayed booking")
	g.cancel(bookingID)
	same("a cancellation where a room was free")
	g.cancel(bookingID)
	same("a repeated cancellation")

	refused("a stay with nights [1, 0]", g.input(d.roomType(city, 1, 0)), hold.ErrNoAvailability)
	refused("a stay with a missing night", g.input(d.roomType(city, 1)), hold.ErrNoAvailability)
	one := d.roomType(city, 1, 1)
	in = g.input(one)
	in.Guests = 3
	refused("too many guests", in, hold.ErrCapacityExceeded)

	holdID = g.hold(one)
	if last = version(t, c, city); last == "" {
		t.Fatal("the city has no version")
	}
	g.book(holdID, "pm_card_ok", booking.Confirmed)
	same("a confirmation of the last room")
}

// step is one answer of the API, without the IDs that differ between runs.
type step struct {
	name, answer string
	took         time.Duration
}

var ids = regexp.MustCompile(`"(id|holdId)":\d+`)

// guestJourney holds, releases, books and cancels the only room of a hotel over
// HTTP, searching after each.
func guestJourney(t *testing.T, h http.Handler, token, city string, roomType int64) []step {
	t.Helper()
	var steps []step
	send := func(name, method, path, body string) int64 {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", rand.Text())
		r.AddCookie(&http.Cookie{Name: "roomlock_session", Value: token})
		rec := httptest.NewRecorder()
		start := time.Now()
		h.ServeHTTP(rec, r)
		took := time.Since(start)
		if rec.Code >= 300 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		steps = append(steps, step{name, fmt.Sprint(rec.Code, " ", ids.ReplaceAllString(rec.Body.String(), `"$1":0`)), took})
		if method == http.MethodGet {
			return 0
		}
		var got struct{ Data struct{ ID int64 } }
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got.Data.ID
	}
	find := func(name string) {
		t.Helper()
		send(name, "GET", "/hotels?city="+city+"&checkIn=2031-03-01&checkOut=2031-03-03&guests=2", "")
	}
	stay := fmt.Sprintf(`{"roomTypeId":%d,"checkIn":"2031-03-01","checkOut":"2031-03-03","guests":2}`, roomType)

	find("search")
	id := send("hold", "POST", "/holds", stay)
	find("search after the hold")
	send("release", "POST", fmt.Sprintf("/holds/%d/release", id), "")
	find("search after the release")
	id = send("second hold", "POST", "/holds", stay)
	id = send("booking", "POST", "/bookings", fmt.Sprintf(`{"holdId":%d,"paymentMethod":"pm_card_ok"}`, id))
	find("search after the booking")
	send("cancellation", "POST", fmt.Sprintf("/bookings/%d/cancel", id), "")
	find("search after the cancellation")
	return steps
}

// writesWithRedisDown is R8 for holds and bookings: with the Redis at addr, the
// API answers as it does without a cache, and each request takes at most 150 ms
// longer.
func writesWithRedisDown(t *testing.T, addr string) {
	d := newDatabase(t, false)
	repo := hotel.NewRepository(d.pool)
	c, logs := testCache(t, addr, repo, opTimeout)
	city := randomCity()
	rt := d.roomType(city, 1, 1)
	now := time.Now()
	_, token := d.user()
	app := func(hotels Hotels, changed func(context.Context, []string)) http.Handler {
		g := d.guest(d.pool, payment.NewFake(d.pool), now, changed)
		return httpapi.NewRouter(httpapi.Deps{
			Logger: slog.New(slog.DiscardHandler), DB: d.pool, Hotels: hotels, Now: func() time.Time { return now },
			Auth: auth.Service{Repository: auth.NewRepository(d.pool)}, Holds: g.holds, Bookings: g.books,
		})
	}
	plain, cached := app(repo, nil), app(c, c.SearchChanged)

	// The best of 3, so a pause of the test machine isn't blamed on Redis.
	want := guestJourney(t, plain, token, city, rt)
	best := make([]time.Duration, len(want))
	for run := range 3 {
		for i, got := range guestJourney(t, cached, token, city, rt) {
			if got.answer != want[i].answer {
				t.Errorf("%s:\n got %s\nwant %s", got.name, got.answer, want[i].answer)
			}
			if run == 0 || got.took < best[i] {
				best[i] = got.took
			}
		}
	}
	for i, took := range best {
		if extra := took - want[i].took; extra > 150*time.Millisecond {
			t.Errorf("%s took %v longer than without a cache", want[i].name, extra)
		}
	}
	if !slices.Contains(logs.levels(t), "WARN") {
		t.Error("no warning: the test's Redis didn't fail")
	}
}

// Spec 013 R8 and rule P12: when a sweep frees rooms in two cities and Redis
// stores only one of the new versions, that city is right at once and the loss
// of the other is logged.
func TestSearchCache_R8_OneOfTwoVersionsLost(t *testing.T) {
	var sets atomic.Int64
	half := brokenRedis(t, func(name string) string {
		if name == "set" && sets.Add(1) == 2 {
			return "+OK\r\n"
		}
		return "-OOM command not allowed\r\n"
	})
	c, logs := testCache(t, half, &fakeHotels{search: alwaysOneHotel}, slow)
	c.SearchChanged(context.Background(), []string{randomCity(), randomCity()})
	if n := sets.Load(); n != 2 {
		t.Errorf("%d versions sent, want 2: the first failure stopped the second", n)
	}
	if got := logs.levels(t); !slices.Equal(got, []string{"WARN"}) {
		t.Errorf("a half lost change logged %q, want one WARN", got)
	}
}
