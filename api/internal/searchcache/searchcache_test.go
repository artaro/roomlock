package searchcache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/httpapi"
)

type pingOK struct{}

func (pingOK) Ping(context.Context) error { return nil }

func router(hotels Hotels) http.Handler {
	return httpapi.NewRouter(httpapi.Deps{Logger: slog.New(slog.DiscardHandler), DB: pingOK{}, Hotels: hotels})
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// countingHotels counts the searches that reach Postgres.
type countingHotels struct {
	*hotel.Repository
	n int // the test searches one at a time
}

func (c *countingHotels) Search(ctx context.Context, p hotel.SearchParams) ([]hotel.Result, error) {
	c.n++
	return c.Repository.Search(ctx, p)
}

// catalogTestLock keeps cmd/seed's TRUNCATE tests away (same value there).
const catalogTestLock = 20091

// Spec 013 R1: every page of every sort is byte for byte the same with and
// without the cache, both when it is stored and when it is read back.
func TestSearchCache_R1_SameBodyAsPostgres(t *testing.T) {
	addr := redisAddr(t)
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, catalogTestLock); err != nil {
		t.Fatal(err)
	}
	tx, err := conn.Begin(ctx) // never committed: closing the connection rolls it back
	if err != nil {
		t.Fatal(err)
	}

	city := randomCity()
	for i, h := range []struct{ rating, photo any }{
		{nil, nil}, {0, "sea-1"}, {8.5, nil}, {8.5, "sea-2"}, {nil, "sea-3"},
	} {
		if _, err := tx.Exec(ctx, `
			WITH h AS (
				INSERT INTO hotels (name, city, stars, rating, photo_key)
				VALUES ($1, $2, 4, $3::text::numeric, $4) RETURNING id
			), rt AS (
				INSERT INTO room_types (hotel_id, name, capacity, base_price)
				SELECT id, 'Standard', 2, 100 FROM h RETURNING id
			)
			INSERT INTO inventory (room_type_id, night, total, price)
			SELECT rt.id, night, 1, 100.50 + $5::int
			FROM rt, generate_series(date '2031-03-01', date '2031-03-02', '1 day') night`,
			fmt.Sprintf("Hotel <%d> & Sons", i), city, textOrNil(h.rating), h.photo, i); err != nil {
			t.Fatal(err)
		}
	}

	repo := hotel.NewRepository(tx)
	counting := &countingHotels{Repository: repo}
	cache, _ := testCache(t, addr, counting, slow)
	plain, cached := router(repo), router(cache)

	for _, sort := range []string{"rating", "price_asc", "price_desc"} {
		for pass := 1; pass <= 2; pass++ {
			counting.n = 0
			cursor, pages, hotels := "", 0, 0
			for {
				path := "/hotels?" + url.Values{
					"city": {city}, "checkIn": {"2031-03-01"}, "checkOut": {"2031-03-03"},
					"guests": {"2"}, "limit": {"2"}, "sort": {sort}, "cursor": {cursor},
				}.Encode()
				want, got := get(plain, path), get(cached, path)
				if want.Code != http.StatusOK {
					t.Fatalf("%s page %d without the cache: %d %s", sort, pages+1, want.Code, want.Body)
				}
				if got.Code != want.Code || got.Body.String() != want.Body.String() {
					t.Fatalf("%s pass %d page %d:\n got %d %s\nwant %d %s", sort, pass, pages+1, got.Code, got.Body, want.Code, want.Body)
				}
				var body struct {
					Data []json.RawMessage
					Meta struct{ NextCursor *string }
				}
				if err := json.Unmarshal(want.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				pages++
				hotels += len(body.Data)
				if body.Meta.NextCursor == nil {
					break
				}
				cursor = *body.Meta.NextCursor
			}
			if pages != 3 || hotels != 5 {
				t.Fatalf("%s: %d hotels on %d pages, want 5 on 3", sort, hotels, pages)
			}
			// The first pass fills the cache, the second is answered from it.
			if want := map[int]int{1: 3, 2: 0}[pass]; counting.n != want {
				t.Errorf("%s pass %d ran %d queries, want %d", sort, pass, counting.n, want)
			}
		}
	}
}

func textOrNil(v any) any {
	if v == nil {
		return nil
	}
	return fmt.Sprint(v)
}

// Spec 013 R2: a page is shared exactly when every field is equal after
// normalization.
func TestSearchCache_R2_KeySeparatesSearches(t *testing.T) {
	today := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	key := func(change func(*hotel.RawQuery)) string {
		t.Helper()
		raw := hotel.RawQuery{
			City: "Bangkok", CheckIn: "2031-03-01", CheckOut: "2031-03-04", Guests: "2",
			MinPrice: "1000", MaxPrice: "4000", Stars: "4,5", MinRating: "8", Sort: "price_asc", Limit: "10",
		}
		change(&raw)
		p, err := hotel.ParseSearchParams(raw, today)
		if err != nil {
			t.Fatal(err)
		}
		return keyOf(t, p)
	}
	// after sends the cursor that the changed search itself would get.
	after := func(c hotel.Cursor) func(*hotel.RawQuery) {
		return func(r *hotel.RawQuery) {
			p, err := hotel.ParseSearchParams(*r, today)
			if err != nil {
				t.Fatal(err)
			}
			r.Cursor = hotel.EncodeCursor(c, p)
		}
	}
	base := key(func(*hotel.RawQuery) {})

	seen := map[string]string{base: "the base search"}
	for name, change := range map[string]func(*hotel.RawQuery){
		"city":           func(r *hotel.RawQuery) { r.City = "Phuket" },
		"checkIn":        func(r *hotel.RawQuery) { r.CheckIn = "2031-03-02" },
		"checkOut":       func(r *hotel.RawQuery) { r.CheckOut = "2031-03-05" },
		"guests":         func(r *hotel.RawQuery) { r.Guests = "3" },
		"minPrice":       func(r *hotel.RawQuery) { r.MinPrice = "1000.01" },
		"no minPrice":    func(r *hotel.RawQuery) { r.MinPrice = "" },
		"maxPrice":       func(r *hotel.RawQuery) { r.MaxPrice = "4000.01" },
		"no maxPrice":    func(r *hotel.RawQuery) { r.MaxPrice = "" },
		"stars":          func(r *hotel.RawQuery) { r.Stars = "4" },
		"no stars":       func(r *hotel.RawQuery) { r.Stars = "" },
		"minRating":      func(r *hotel.RawQuery) { r.MinRating = "8.1" },
		"no minRating":   func(r *hotel.RawQuery) { r.MinRating = "" },
		"sort":           func(r *hotel.RawQuery) { r.Sort = "price_desc" },
		"limit":          func(r *hotel.RawQuery) { r.Limit = "11" },
		"cursor":         after(hotel.Cursor{Key: "1500.00", ID: 7}),
		"cursor's key":   after(hotel.Cursor{Key: "1500.01", ID: 7}),
		"cursor's hotel": after(hotel.Cursor{Key: "1500.00", ID: 8}),
	} {
		k := key(change)
		if other, ok := seen[k]; ok {
			t.Errorf("changing %s gives the same page as %s", name, other)
		}
		seen[k] = "changing " + name
	}

	for name, change := range map[string]func(*hotel.RawQuery){
		"city case and spaces": func(r *hotel.RawQuery) { r.City = "  BANGkok " },
		"price decimals":       func(r *hotel.RawQuery) { r.MinPrice, r.MaxPrice = "1000.0", "4000.00" },
		"stars order":          func(r *hotel.RawQuery) { r.Stars = "5,4,4" },
		"rating decimal":       func(r *hotel.RawQuery) { r.MinRating = "8.0" },
	} {
		if key(change) != base {
			t.Errorf("%s: an equal search gets its own page", name)
		}
	}
	// An omitted parameter equals its default.
	defaults := key(func(r *hotel.RawQuery) { r.Guests, r.Sort, r.Limit = "1", "rating", "20" })
	if key(func(r *hotel.RawQuery) { r.Guests, r.Sort, r.Limit = "", "", "" }) != defaults {
		t.Error("omitted guests, sort and limit don't share the page of their defaults")
	}
}

// Spec 013 R2: cities that Go and Postgres could lowercase differently, and
// very long ones, never touch Redis.
func TestSearchCache_R2_OddCitiesBypassRedis(t *testing.T) {
	addr := redisAddr(t)
	fake := &fakeHotels{search: alwaysOneHotel}
	c, _ := testCache(t, addr, fake, slow)
	commands := &commandLog{}
	c.rdb.AddHook(commands)

	unique := randomCity()
	long := unique + strings.Repeat("x", 100-len(unique)) // the longest cached city
	for i, city := range []string{"Bang\u212Ao\u212A", "\u00D6rebro", "Bangkok\xff", long + "x"} {
		for range 2 {
			mustSearch(t, c, search(city))
		}
		if got, want := fake.queries(), 2*(i+1); got != want {
			t.Errorf("%q: %d queries so far, want %d (one per search)", city, got, want)
		}
	}
	if n := commands.count(""); n != 0 {
		t.Errorf("odd cities sent %d Redis commands, want 0", n)
	}

	before := fake.queries()
	for range 2 {
		mustSearch(t, c, search(long))
	}
	if got := fake.queries() - before; got != 1 {
		t.Errorf("a city of 100 bytes ran %d queries for 2 searches, want 1", got)
	}
}

// Spec 013 R3: a result, empty or not, is stored for at most 60 seconds; an
// error is not stored.
func TestSearchCache_R3_StoresOnlySuccess(t *testing.T) {
	addr := redisAddr(t)
	ctx := context.Background()
	for name, rows := range map[string][]hotel.Result{"one hotel": oneHotel(), "no hotels": {}, "nil": nil} {
		fake := &fakeHotels{search: func(context.Context, int) ([]hotel.Result, error) { return rows, nil }}
		c, _ := testCache(t, addr, fake, slow)
		p := search(randomCity())
		mustSearch(t, c, p)
		ttl, err := c.rdb.PTTL(ctx, keyOf(t, p)).Result()
		if err != nil {
			t.Fatal(err)
		}
		if ttl <= 30*time.Second || ttl > 60*time.Second {
			t.Errorf("%s: the page's TTL is %v, want 60 s", name, ttl)
		}
		if got := mustSearch(t, c, p); got == nil || len(got) != len(rows) {
			t.Errorf("%s: from the cache: %#v", name, got)
		}
		if n := fake.queries(); n != 1 {
			t.Errorf("%s: %d queries for 2 searches, want 1", name, n)
		}
	}

	broken := errors.New("query failed")
	fake := &fakeHotels{search: func(context.Context, int) ([]hotel.Result, error) { return nil, broken }}
	c, _ := testCache(t, addr, fake, slow)
	p := search(randomCity())
	if _, err := c.Search(ctx, p); !errors.Is(err, broken) {
		t.Errorf("a failing query returned %v, want its error", err)
	}
	if n := c.rdb.Exists(ctx, keyOf(t, p)).Val(); n != 0 {
		t.Error("a failed search was stored")
	}
}

type searchResult struct {
	rows []hotel.Result
	err  error
}

func searchAsync(ctx context.Context, c *Cache, p hotel.SearchParams) <-chan searchResult {
	done := make(chan searchResult, 1)
	go func() {
		rows, err := c.Search(ctx, p)
		done <- searchResult{rows, err}
	}()
	return done
}

func wait(t *testing.T, done <-chan searchResult) []hotel.Result {
	t.Helper()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.rows
	case <-time.After(3 * time.Second): // under queryTimeout, which would end a paused query
		t.Fatal("the search is still waiting")
		return nil
	}
}

// pausedFirst reads one free hotel, then waits for release before returning
// it. Every later query sees the hotel taken.
func pausedFirst() (fake *fakeHotels, reading, release chan struct{}) {
	reading, release = make(chan struct{}), make(chan struct{})
	return &fakeHotels{search: func(_ context.Context, n int) ([]hotel.Result, error) {
		if n > 1 {
			return []hotel.Result{}, nil
		}
		close(reading)
		<-release
		return oneHotel(), nil
	}}, reading, release
}

// Spec 013 R5, section 6.2's three steps: a search that read before the change
// and stores after it doesn't bring the old rooms back.
func TestSearchCache_R5_SlowSearchCantStoreOldRooms(t *testing.T) {
	addr := redisAddr(t)
	fake, reading, release := pausedFirst()
	c, _ := testCache(t, addr, fake, slow)
	city := randomCity()

	slowSearch := searchAsync(context.Background(), c, search(city))
	<-reading
	c.SearchChanged(context.Background(), []string{city})
	close(release)
	if rows := wait(t, slowSearch); len(rows) != 1 {
		t.Fatalf("the slow search shows %d hotels, want the 1 it read", len(rows))
	}
	if rows := mustSearch(t, c, search(city)); len(rows) != 0 {
		t.Error("a search after the change shows the old rooms")
	}
}

// Spec 013 R5: a search that starts after the change doesn't wait for, or
// share, a query that started before it.
func TestSearchCache_R5_NewSearchDoesNotJoinOldQuery(t *testing.T) {
	addr := redisAddr(t)
	fake, reading, release := pausedFirst()
	c, _ := testCache(t, addr, fake, slow)
	city := randomCity()

	old := searchAsync(context.Background(), c, search(city))
	<-reading
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()
	c.SearchChanged(context.Background(), []string{city})
	if rows := wait(t, searchAsync(context.Background(), c, search(city))); len(rows) != 0 {
		t.Error("the new search shows the old rooms")
	}
	releaseOnce()
	wait(t, old)
}

// Spec 013 R5: a page stored before the change is not served after it, by the
// first read or by the second one inside the flight.
func TestSearchCache_R5_OldPageIsNotServed(t *testing.T) {
	addr := redisAddr(t)
	fake := &fakeHotels{search: func(_ context.Context, n int) ([]hotel.Result, error) {
		return oneHotel()[:2-n], nil // free, then taken
	}}
	c, _ := testCache(t, addr, fake, slow)
	city := randomCity()
	if rows := mustSearch(t, c, search(city)); len(rows) != 1 {
		t.Fatalf("%d hotels before the change, want 1", len(rows))
	}
	// Reported as the hotel's own spelling, searched in another.
	c.SearchChanged(context.Background(), []string{strings.ToUpper(city)})
	if rows := mustSearch(t, c, search(city)); len(rows) != 0 {
		t.Error("the old page was served after the change")
	}
	if n := fake.queries(); n != 2 {
		t.Errorf("%d queries, want 2", n)
	}
}

// Spec 013 R7: 200 identical searches at once run one query.
func TestSearchCache_R7_HerdRunsOneQuery(t *testing.T) {
	addr := redisAddr(t)
	const herds, size = 50, 200
	for herd := range herds {
		fake := &fakeHotels{search: func(context.Context, int) ([]hotel.Result, error) {
			time.Sleep(time.Millisecond)
			return oneHotel(), nil
		}}
		c, _ := testCache(t, addr, fake, slow)
		p := search(randomCity())
		start := make(chan struct{})
		errs := make(chan error, size)
		for range size {
			go func() {
				<-start
				rows, err := c.Search(context.Background(), p)
				if err == nil && len(rows) != 1 {
					err = fmt.Errorf("%d hotels, want 1", len(rows))
				}
				errs <- err
			}()
		}
		close(start)
		for range size {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		if n := fake.queries(); n != 1 {
			t.Fatalf("herd %d ran %d queries, want 1", herd, n)
		}
		_ = c.Close()
	}
}

// Spec 013 R7: when the client whose request started the query leaves, the
// others still get their answer from it.
func TestSearchCache_R7_FirstClientLeaves(t *testing.T) {
	addr := redisAddr(t)
	reading, release := make(chan struct{}), make(chan struct{})
	fake := &fakeHotels{}
	fake.search = func(ctx context.Context, n int) ([]hotel.Result, error) {
		if n == 1 {
			close(reading)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return oneHotel(), nil
		}
	}
	c, _ := testCache(t, addr, fake, slow)
	commands := &commandLog{}
	c.rdb.AddHook(commands)
	p := search(randomCity())

	firstCtx, leave := context.WithCancel(context.Background())
	first := searchAsync(firstCtx, c, p)
	<-reading
	const others = 10
	var waiting []<-chan searchResult
	for range others {
		waiting = append(waiting, searchAsync(context.Background(), c, p))
	}
	waitFor(t, "the others to miss", func() bool { return commands.count("mget") == 1+others })
	time.Sleep(50 * time.Millisecond) // from the miss into the flight
	leave()
	time.Sleep(50 * time.Millisecond) // a query on the client's context ends here
	close(release)
	for _, done := range waiting {
		if rows := wait(t, done); len(rows) != 1 {
			t.Errorf("%d hotels, want 1", len(rows))
		}
	}
	<-first
	if n := fake.queries(); n != 1 {
		t.Errorf("%d queries, want 1", n)
	}
}

// Spec 013 R8: whatever Redis does, search, holds and bookings answer as they
// would without a cache, at most 150 ms later, and /readyz doesn't notice.
func TestSearchCache_R8_RedisDown(t *testing.T) {
	fake := &fakeHotels{search: alwaysOneHotel}
	path := "/hotels?city=Bangkok&checkIn=2031-03-01&checkOut=2031-03-03&guests=2"
	want := get(router(fake), path)
	if want.Code != http.StatusOK {
		t.Fatalf("without a cache: %d %s", want.Code, want.Body)
	}
	const failed = "-ERR broken\r\n"
	missThen := func(rest string) func(string) string {
		return func(name string) string {
			switch name {
			case "mget":
				return "*2\r\n$-1\r\n$-1\r\n" // no version, no page
			case "get", "set":
				return rest
			}
			return failed // the handshake; the client carries on without it
		}
	}
	for name, addr := range map[string]string{
		"refuses connections":          closedPort(t),
		"never answers":                brokenRedis(t, func(string) string { return "" }),
		"returns errors":               brokenRedis(t, func(string) string { return failed }),
		"stops answering after a miss": brokenRedis(t, missThen("")),
		"fails after a miss":           brokenRedis(t, missThen(failed)),
	} {
		t.Run(name, func(t *testing.T) {
			c, logs := testCache(t, addr, fake, opTimeout)
			h := router(c)
			// The best of 3, so a pause of the test machine isn't blamed on Redis.
			best := time.Hour
			for range 3 {
				start := time.Now()
				got := get(h, path)
				best = min(best, time.Since(start))
				if got.Code != want.Code || got.Body.String() != want.Body.String() {
					t.Fatalf("got %d %s, want %d %s", got.Code, got.Body, want.Code, want.Body)
				}
			}
			if best > 150*time.Millisecond {
				t.Errorf("a search took %v, want at most 150 ms", best)
			}
			if got := get(h, "/readyz"); got.Code != http.StatusOK {
				t.Errorf("/readyz: %d %s", got.Code, got.Body)
			}
			if !slices.Contains(logs.levels(t), "WARN") {
				t.Error("no warning: the test's Redis didn't fail")
			}
			t.Run("holds and bookings", func(t *testing.T) { writesWithRedisDown(t, addr) })
		})
	}
}

// Spec 013 R8: a version change that never reached Redis is forgotten with the
// page's TTL, and the cache is used again within 5 seconds of Redis' return.
func TestSearchCache_R8_LostChangeAndRecovery(t *testing.T) {
	p := newProxy(t)
	fake := &fakeHotels{search: alwaysOneHotel}
	c, _ := testCache(t, p.addr, fake, opTimeout)
	params := search(randomCity())
	key := keyOf(t, params)
	direct, _ := testCache(t, p.target, fake, slow) // reads Redis past the proxy
	stored := func() bool { return direct.rdb.Exists(context.Background(), key).Val() == 1 }

	// A 50 ms limit can be missed on a slow machine, so try until it is stored.
	waitFor(t, "the page to be stored", func() bool { mustSearch(t, c, params); return stored() })

	p.down()
	for range 50 { // enough failed dials for the client to stop dialling each time
		c.SearchChanged(context.Background(), []string{params.City})
	}
	if n := direct.rdb.Exists(context.Background(), cityPrefix+strings.ToLower(params.City)).Val(); n != 0 {
		t.Fatal("the version change wasn't lost")
	}
	if ttl := direct.rdb.PTTL(context.Background(), key).Val(); ttl <= 0 || ttl > 60*time.Second {
		t.Errorf("the old page's TTL is %v, want at most 60 s", ttl)
	}
	before := fake.queries()
	mustSearch(t, c, params)
	if fake.queries() != before+1 {
		t.Error("a search with Redis down didn't go to Postgres")
	}

	p.up()
	back := time.Now()
	for {
		before := fake.queries()
		mustSearch(t, c, params)
		if fake.queries() == before {
			break // answered from Redis
		}
		if time.Since(back) > 5*time.Second {
			t.Fatal("the cache isn't used 5 s after Redis came back")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Spec 013 R9: a broken page counts as missing and is replaced. The city has no
// version, so a page without one matches it.
func TestSearchCache_R9_BrokenPageIsReplaced(t *testing.T) {
	addr := redisAddr(t)
	ctx := context.Background()
	for _, broken := range []string{"{", "null", "{}", `{"version":"","rows":null}`, ""} {
		fake := &fakeHotels{search: alwaysOneHotel}
		c, _ := testCache(t, addr, fake, slow)
		p := search(randomCity())
		if err := c.rdb.Set(ctx, keyOf(t, p), broken, time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			if rows := mustSearch(t, c, p); len(rows) != 1 {
				t.Errorf("page %q, search %d: %d hotels, want 1", broken, i+1, len(rows))
			}
		}
		if n := fake.queries(); n != 1 {
			t.Errorf("page %q: %d queries for 2 searches, want 1 (the page replaced)", broken, n)
		}
	}
}

// Spec 013 R10: one warning when Redis starts failing, one info line when it
// works again, and nothing for a client that leaves.
func TestSearchCache_R10_LogsChangesOfState(t *testing.T) {
	p := newProxy(t)
	fake := &fakeHotels{search: alwaysOneHotel}
	c, logs := testCache(t, p.addr, fake, opTimeout)
	c.quietTime = 200 * time.Millisecond // so the test needn't wait 5 s
	p.down()
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { _, _ = c.Search(context.Background(), search(randomCity())) })
	}
	wg.Wait()
	if got := logs.levels(t); !slices.Equal(got, []string{"WARN"}) {
		t.Fatalf("50 searches with Redis down logged %q, want one WARN", got)
	}
	p.up()
	waitFor(t, "Redis to work again", func() bool {
		mustSearch(t, c, search(randomCity()))
		return len(logs.levels(t)) > 1
	})
	if got := logs.levels(t); !slices.Equal(got, []string{"WARN", "INFO"}) {
		t.Errorf("after Redis came back the log is %q, want WARN then INFO", got)
	}

	// Redis answers reads and refuses writes, as when its memory is full.
	halfBroken := brokenRedis(t, func(name string) string {
		switch name {
		case "mget":
			return "*2\r\n$-1\r\n$-1\r\n"
		case "get":
			return "$-1\r\n"
		}
		return "-OOM command not allowed\r\n"
	})
	c, logs = testCache(t, halfBroken, fake, slow)
	// Searching for longer than quietTime shows that each failure restarts it.
	c.quietTime = 2 * time.Second
	for start := time.Now(); time.Since(start) < c.quietTime+500*time.Millisecond; time.Sleep(10 * time.Millisecond) {
		mustSearch(t, c, search(randomCity()))
	}
	if got := logs.levels(t); !slices.Equal(got, []string{"WARN"}) {
		t.Errorf("steady searches with only writes failing logged %q, want one WARN", got)
	}

	silent := brokenRedis(t, func(string) string { return "" })
	c, logs = testCache(t, silent, fake, opTimeout)
	ctx, leave := context.WithCancel(context.Background())
	done := searchAsync(ctx, c, search(randomCity()))
	time.Sleep(10 * time.Millisecond) // during MGET
	leave()
	<-done
	if got := logs.levels(t); len(got) != 0 {
		t.Errorf("a client that left logged %q, want nothing", got)
	}
}
