package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func smallOptions() options {
	return options{
		HotelsPerCity: 3,
		Days:          5,
		Seed:          7,
		Reset:         true,
		Today:         time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC),
		Cities:        cities[:2],
	}
}

// checksum is an md5 over every seeded row, in a fixed order.
const checksumSQL = `
SELECT md5(
  (SELECT string_agg(concat_ws('|', id, name, city, stars, rating, lat, lng, description), ',' ORDER BY id) FROM hotels) ||
  (SELECT string_agg(concat_ws('|', id, hotel_id, name, capacity, base_price), ',' ORDER BY id) FROM room_types) ||
  (SELECT string_agg(concat_ws('|', room_type_id, night, total, held, booked, price), ',' ORDER BY room_type_id, night) FROM inventory)
)`

// seedAndChecksum seeds inside a transaction that is always rolled back,
// so the test leaves the database as it found it.
func seedAndChecksum(t *testing.T, pool *pgxpool.Pool, opts options) (string, counts) {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	c, err := seedTx(ctx, tx, opts)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	var sum string
	if err := tx.QueryRow(ctx, checksumSQL).Scan(&sum); err != nil {
		t.Fatal(err)
	}
	return sum, c
}

// Spec 002 R13: the same options always produce exactly the same data.
func TestSeed_R13_Deterministic(t *testing.T) {
	pool := testPool(t)

	first, c := seedAndChecksum(t, pool, smallOptions())
	second, _ := seedAndChecksum(t, pool, smallOptions())

	if first != second {
		t.Fatalf("two runs with the same seed differ: %s vs %s", first, second)
	}
	if c.hotels != 6 {
		t.Errorf("hotels = %d, want 6 (3 per city x 2 cities)", c.hotels)
	}
	if c.roomTypes < 12 || c.roomTypes > 24 {
		t.Errorf("room types = %d, want 2 to 4 per hotel", c.roomTypes)
	}
	if c.inventory != c.roomTypes*5 {
		t.Errorf("inventory rows = %d, want room types x 5 days = %d", c.inventory, c.roomTypes*5)
	}

	other := smallOptions()
	other.Seed = 8
	if different, _ := seedAndChecksum(t, pool, other); different == first {
		t.Error("a different seed produced identical data")
	}
}

// Spec 002 R13: the default size is 500 hotels across 10 cities.
func TestSeed_R13_DefaultSizeIsFiveHundredHotels(t *testing.T) {
	if got := len(cities) * 50; got != 500 {
		t.Fatalf("10 cities x 50 hotels = %d, want 500", got)
	}
}

// Spec 002 R14: if the seed fails partway, nothing it wrote is kept.
// A base price too large for NUMERIC(12,2) makes the room type insert fail
// right after the first hotel was already inserted.
func TestSeed_R14_AllOrNothing(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	countHotels := func() int64 {
		var n int64
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM hotels`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := countHotels()

	opts := smallOptions()
	opts.Reset = false // never wipe real data, even if the test is wrong
	opts.Cities = []city{{name: "Overflow City", basePrice: 1e15}}
	if _, err := seedDB(ctx, pool, opts); err == nil {
		t.Fatal("seed succeeded, want it to fail on the oversized price")
	}

	if after := countHotels(); after != before {
		t.Fatalf("hotels before = %d, after failed seed = %d; want unchanged", before, after)
	}
}

// Spec 007 R24: -if-empty writes nothing when hotels already exist.
func TestSeed_R24_IfEmptySkipsWhenHotelsExist(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := seedTx(ctx, tx, smallOptions()); err != nil {
		t.Fatalf("first seed: %v", err)
	}
	var before string
	if err := tx.QueryRow(ctx, checksumSQL).Scan(&before); err != nil {
		t.Fatal(err)
	}

	opts := smallOptions()
	opts.Reset, opts.IfEmpty, opts.Seed = false, true, 99 // a different seed would change the data
	c, err := seedTx(ctx, tx, opts)
	if err != nil {
		t.Fatalf("if-empty seed: %v", err)
	}
	if !c.skipped || c.hotels != 0 {
		t.Errorf("counts = %+v, want skipped with no hotels written", c)
	}
	var after string
	if err := tx.QueryRow(ctx, checksumSQL).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Errorf("data changed: checksum %s, then %s", before, after)
	}
}

// Spec 007 R24: -if-empty seeds an empty database exactly like a normal seed.
func TestSeed_R24_IfEmptySeedsAnEmptyDatabase(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	want, _ := seedAndChecksum(t, pool, smallOptions()) // before our transaction locks the table
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `TRUNCATE hotels RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	opts := smallOptions()
	opts.Reset, opts.IfEmpty = false, true
	c, err := seedTx(ctx, tx, opts)
	if err != nil {
		t.Fatalf("if-empty seed: %v", err)
	}
	if c.skipped || c.hotels != 6 {
		t.Errorf("counts = %+v, want 6 hotels seeded", c)
	}
	var got string
	if err := tx.QueryRow(ctx, checksumSQL).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("if-empty seed differs from a normal seed: %s vs %s", got, want)
	}
}
