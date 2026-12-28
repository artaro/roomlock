package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/artaro/roomlock/api/internal/payment"
)

// catalogTestLock: see testPool (same value in internal/hotel and internal/hold).
const catalogTestLock = 20091

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	// These tests TRUNCATE the catalog inside a transaction. TRUNCATE takes
	// table locks in its own order, so it can deadlock with another
	// package's test that reads or writes the same tables in a different
	// order. Holding the catalog test lock exclusively for the whole test
	// keeps internal/hotel and internal/hold tests (which hold it shared)
	// out of the way. Session-level: released when lockConn closes.
	lockConn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock($1)`, catalogTestLock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lockConn.Close(ctx) })
	pool, err := pgxpool.New(ctx, url)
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

// Spec 020 R1: photo_key accepts NULL and ^[a-z0-9-]{1,40}$, and rejects bad values
// on both hotels and room_types.
func TestMigration_R1_PhotoKeyCheck(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Valid hotel keys: NULL and "hotel-07".
	var hotelID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO hotels (name, city, stars, rating, photo_key)
		VALUES ('Check Hotel', 'Bangkok', 4, 8.5, 'hotel-07') RETURNING id`).Scan(&hotelID); err != nil {
		t.Fatalf("valid hotel photo_key rejected: %v", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO hotels (name, city, stars, rating, photo_key)
		VALUES ('Null Photo Hotel', 'Bangkok', 4, 8.5, NULL)`); err != nil {
		t.Fatalf("NULL hotel photo_key rejected: %v", err)
	}

	// Valid room_types keys: NULL and "room-family-suite-2"; perk defaults are false.
	var fc, bf bool
	if err := tx.QueryRow(ctx, `
		INSERT INTO room_types (hotel_id, name, capacity, base_price, photo_key)
		VALUES ($1, 'Family Suite', 4, 3000.00, 'room-family-suite-2')
		RETURNING free_cancellation, breakfast_included`, hotelID).Scan(&fc, &bf); err != nil {
		t.Fatalf("valid room_type photo_key rejected: %v", err)
	}
	if fc || bf {
		t.Errorf("default perks = (%v, %v), want (false, false)", fc, bf)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO room_types (hotel_id, name, capacity, base_price, photo_key)
		VALUES ($1, 'Single Room', 1, 1000.00, NULL)`, hotelID); err != nil {
		t.Fatalf("NULL room_type photo_key rejected: %v", err)
	}

	badKeys := []string{"../x", "Hotel 1", "", strings.Repeat("a", 41), "hotel_01"}
	for _, key := range badKeys {
		if _, err := tx.Exec(ctx, `SAVEPOINT sp`); err != nil {
			t.Fatal(err)
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO hotels (name, city, stars, rating, photo_key)
			VALUES ('Bad Hotel', 'Bangkok', 3, 7.0, $1)`, key)
		if err == nil {
			t.Errorf("hotels.photo_key accepted invalid key %q", key)
		}
		if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT sp`); err != nil {
			t.Fatal(err)
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO room_types (hotel_id, name, capacity, base_price, photo_key)
			VALUES ($1, 'Bad Room', 2, 1000.00, $2)`, hotelID, key)
		if err == nil {
			t.Errorf("room_types.photo_key accepted invalid key %q", key)
		}
		if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT sp`); err != nil {
			t.Fatal(err)
		}
	}
}

// sha256OldColumnsSQL hashes only the pre-020 columns of hotels, room_types and
// inventory in id order, matching the baseline recorded from main before spec 020.
const sha256OldColumnsSQL = `
SELECT encode(sha256(convert_to(
  (SELECT string_agg(concat_ws('|', id, name, city, stars, rating, lat, lng, description), ',' ORDER BY id) FROM hotels) ||
  (SELECT string_agg(concat_ws('|', id, hotel_id, name, capacity, base_price), ',' ORDER BY id) FROM room_types) ||
  (SELECT string_agg(concat_ws('|', room_type_id, night, total, held, booked, price), ',' ORDER BY room_type_id, night) FROM inventory),
  'UTF8')), 'hex')`

// Spec 020 R8: adding photo keys and perks via a second RNG stream leaves every
// pre-020 hotel, room type and inventory row byte-for-byte unchanged.
func TestSeed_R8_ExistingDataUnchanged(t *testing.T) {
	// Recorded on unmodified main (commit 63a7b6b) with HotelsPerCity=5, Days=10,
	// Seed=42, Today=2030-06-01, Cities=cities (50 hotels, 147 room types, 1470 inventory rows).
	const wantSHA256 = "9457062cf6ccbf0aba068532180a1c3b0417c32e4e1ac5115e90e9a2ef232c43"

	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	opts := options{
		HotelsPerCity: 5,
		Days:          10,
		Seed:          42,
		Reset:         true,
		Today:         time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC),
		Cities:        cities,
	}
	if _, err := seedTx(ctx, tx, opts); err != nil {
		t.Fatalf("seed: %v", err)
	}
	var got string
	if err := tx.QueryRow(ctx, sha256OldColumnsSQL).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != wantSHA256 {
		t.Fatalf("old columns SHA-256 = %s, want %s (pre-020 baseline)", got, wantSHA256)
	}
}

// Spec 020 R8: photo keys and perks are deterministic and match the target shares
// (~5% NULL hotel photos, ~60% free cancellation, ~40% breakfast included).
func TestSeed_R8_PhotosAndPerksDeterministic(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	const extraChecksumSQL = `
SELECT md5(
  (SELECT string_agg(concat_ws('|', id, coalesce(photo_key, '<NULL>')), ',' ORDER BY id) FROM hotels) ||
  (SELECT string_agg(concat_ws('|', id, coalesce(photo_key, '<NULL>'), free_cancellation, breakfast_included), ',' ORDER BY id) FROM room_types)
)`

	runExtra := func(opts options) (string, int, int, int, int, int) {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := seedTx(ctx, tx, opts); err != nil {
			t.Fatalf("seed: %v", err)
		}
		var sum string
		if err := tx.QueryRow(ctx, extraChecksumSQL).Scan(&sum); err != nil {
			t.Fatal(err)
		}

		// Verify every seeded hotel photo_key is NULL or in hotel-01..hotel-24.
		var badHotels int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM hotels
			WHERE photo_key IS NOT NULL AND NOT (photo_key = ANY($1))`, hotelPhotoKeys).Scan(&badHotels); err != nil {
			t.Fatal(err)
		}
		if badHotels != 0 {
			t.Fatalf("found %d hotels with unexpected photo_key", badHotels)
		}

		// Verify every seeded room_type photo_key matches room-<kind>-1 or -2 for its name.
		var badRooms int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM room_types
			WHERE photo_key IS NULL
			   OR photo_key NOT IN (
			       'room-' || replace(lower(name), ' ', '-') || '-1',
			       'room-' || replace(lower(name), ' ', '-') || '-2'
			   )`).Scan(&badRooms); err != nil {
			t.Fatal(err)
		}
		if badRooms != 0 {
			t.Fatalf("found %d room_types with photo_key not matching their name", badRooms)
		}

		var totalHotels, nullHotels, totalRooms, fcRooms, bfRooms int
		if err := tx.QueryRow(ctx, `
			SELECT count(*), count(*) FILTER (WHERE photo_key IS NULL) FROM hotels`).Scan(&totalHotels, &nullHotels); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(ctx, `
			SELECT count(*),
			       count(*) FILTER (WHERE free_cancellation),
			       count(*) FILTER (WHERE breakfast_included)
			FROM room_types`).Scan(&totalRooms, &fcRooms, &bfRooms); err != nil {
			t.Fatal(err)
		}
		return sum, totalHotels, nullHotels, totalRooms, fcRooms, bfRooms
	}

	// Default hotel count (500 hotels across 10 cities) with 1 day of inventory keeps the test fast.
	opts := options{
		HotelsPerCity: 50,
		Days:          1,
		Seed:          42,
		Reset:         true,
		Today:         time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC),
		Cities:        cities,
	}
	first, totalHotels, nullHotels, totalRooms, fcRooms, bfRooms := runExtra(opts)
	second, _, _, _, _, _ := runExtra(opts)
	if first != second {
		t.Fatalf("two runs produced different photo/perk checksums: %s vs %s", first, second)
	}

	other := opts
	other.Seed = 43
	if diff, _, _, _, _, _ := runExtra(other); diff == first {
		t.Error("a different seed produced identical photo/perk values")
	}

	nullShare := float64(nullHotels) / float64(totalHotels)
	fcShare := float64(fcRooms) / float64(totalRooms)
	bfShare := float64(bfRooms) / float64(totalRooms)
	if nullShare < 0.02 || nullShare > 0.10 {
		t.Errorf("null hotel photo share = %.3f (%d/%d), want close to 0.05", nullShare, nullHotels, totalHotels)
	}
	if fcShare < 0.54 || fcShare > 0.66 {
		t.Errorf("free_cancellation share = %.3f (%d/%d), want close to 0.60", fcShare, fcRooms, totalRooms)
	}
	if bfShare < 0.34 || bfShare > 0.46 {
		t.Errorf("breakfast_included share = %.3f (%d/%d), want close to 0.40", bfShare, bfRooms, totalRooms)
	}
}

// Spec 020 R9: every key the seed can write has both -1280.webp and -640.webp in
// web/public/photos/, and no other image file exists there.
func TestSeed_R9_EveryKeyHasFiles(t *testing.T) {
	if len(photoKeys) != 34 {
		t.Fatalf("photoKeys has %d entries, want 34 (24 hotel + 10 room)", len(photoKeys))
	}

	photosDir := filepath.Join("..", "..", "..", "web", "public", "photos")
	entries, err := os.ReadDir(photosDir)
	if err != nil {
		t.Fatalf("read %s: %v", photosDir, err)
	}

	wantFiles := make(map[string]bool, len(photoKeys)*2)
	for _, key := range photoKeys {
		wantFiles[key+"-1280.webp"] = true
		wantFiles[key+"-640.webp"] = true
	}

	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		name := e.Name()
		if name == "CREDITS.md" {
			continue
		}
		if e.IsDir() {
			t.Errorf("unexpected subdirectory in %s: %s", photosDir, name)
			continue
		}
		if !wantFiles[name] {
			t.Errorf("unexpected file in %s (does not belong to any seed photoKey): %s", photosDir, name)
		}
		seen[name] = true
	}

	var missing []string
	for name := range wantFiles {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	if len(missing) > 0 {
		t.Errorf("missing photo files in %s: %v", photosDir, missing)
	}
}

// Spec 008 R13: seed -reset truncates hotels and everything that hangs off
// them, but never users or sessions.
func TestSeed_R13_ResetPreservesUsersAndSessions(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID int64
	if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('seed-check@example.com', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
		VALUES (sha256('seed-check'::bytea), $1, now(), now() + interval '7 days')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := seedTx(ctx, tx, smallOptions()); err != nil { // smallOptions has Reset: true
		t.Fatalf("seed -reset: %v", err)
	}
	var users, sessions int
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM users WHERE id = $1),
		       (SELECT count(*) FROM sessions WHERE user_id = $1)`, userID).Scan(&users, &sessions); err != nil {
		t.Fatal(err)
	}
	if users != 1 || sessions != 1 {
		t.Errorf("after seed -reset: %d users and %d sessions, want 1 and 1", users, sessions)
	}
}

// Spec 009 R11: seed -reset clears holds with the catalog (TRUNCATE ...
// CASCADE through room_types) and keeps users and sessions.
func TestSeed_R11_ResetClearsHoldsAndPreservesUsers(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID, roomTypeID int64
	if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('seed-holds@example.com', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
		VALUES (sha256('seed-holds'::bytea), $1, now(), now() + interval '7 days')`, userID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `
		WITH h AS (INSERT INTO hotels (name, city, stars) VALUES ('Seed hold', 'TestCity-seed', 3) RETURNING id)
		INSERT INTO room_types (hotel_id, name, capacity, base_price) SELECT id, 'Room', 2, 100 FROM h RETURNING id`).Scan(&roomTypeID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, idempotency_key, created_at, expires_at)
		VALUES ($1, $2, '2031-03-01', '2031-03-03', 2, 200, 'seed-k', now(), now() + interval '10 minutes')`, userID, roomTypeID); err != nil {
		t.Fatal(err)
	}
	if _, err := seedTx(ctx, tx, smallOptions()); err != nil { // smallOptions has Reset: true
		t.Fatalf("seed -reset: %v", err)
	}
	var holds, users, sessions int
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM holds),
		       (SELECT count(*) FROM users WHERE id = $1),
		       (SELECT count(*) FROM sessions WHERE user_id = $1)`, userID).Scan(&holds, &users, &sessions); err != nil {
		t.Fatal(err)
	}
	if holds != 0 || users != 1 || sessions != 1 {
		t.Errorf("after seed -reset: %d holds, %d users, %d sessions; want 0, 1, 1", holds, users, sessions)
	}
}

// Spec 010 R1: seed -reset clears bookings with holds and restarts their
// ids, but keeps users and the fake provider's ledger. Provider keys come
// from payment_key, so the first booking after a reset (id 1 again) is
// charged fresh instead of being handed the old id 1's charge.
func TestSeed_R1_ResetClearsBookingsKeepsUsersAndLedger(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	fake := payment.NewFake(tx)

	var userID int64
	if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('seed-bookings@example.com', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	// book adds a hold and a pending booking on the first seeded room type,
	// charges it through the fake, and returns the booking's id, its
	// payment_key and the charge's ref.
	book := func(key string) (id int64, paymentKey, ref string) {
		t.Helper()
		if err := tx.QueryRow(ctx, `
			WITH h AS (
				INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
				SELECT $1, min(id), '2031-03-01', '2031-03-03', 2, 200, 'booked', $2, now(), now() + interval '10 minutes'
				FROM room_types
				RETURNING id)
			INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation, idempotency_key, next_attempt_at, created_at)
			SELECT $1, id, 'pending', 'pm_card_ok', 200, true, $2, now(), now() FROM h
			RETURNING id, payment_key::text AS payment_key_text`, userID, key).Scan(&id, &paymentKey); err != nil {
			t.Fatal(err)
		}
		c, err := fake.Charge(ctx, payment.ChargeRequest{
			IdempotencyKey: "booking-" + paymentKey, PaymentMethod: payment.TokenOK, Amount: "200.00", Currency: "THB",
		})
		if err != nil {
			t.Fatal(err)
		}
		return id, paymentKey, c.Ref
	}

	if _, err := seedTx(ctx, tx, smallOptions()); err != nil { // smallOptions has Reset: true
		t.Fatalf("seed -reset: %v", err)
	}
	firstID, firstKey, firstRef := book("before")
	if firstID != 1 {
		t.Fatalf("first booking after a reset has id %d, want 1", firstID)
	}
	if _, err := seedTx(ctx, tx, smallOptions()); err != nil {
		t.Fatalf("second seed -reset: %v", err)
	}
	var bookings, users, ledger int
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM bookings),
		       (SELECT count(*) FROM users WHERE id = $1),
		       (SELECT count(*) FROM fake_provider_charges WHERE idempotency_key = 'booking-' || $2)`,
		userID, firstKey).Scan(&bookings, &users, &ledger); err != nil {
		t.Fatal(err)
	}
	if bookings != 0 || users != 1 || ledger != 1 {
		t.Errorf("after seed -reset: %d bookings, %d users, %d ledger rows; want 0, 1, 1", bookings, users, ledger)
	}

	secondID, secondKey, secondRef := book("after")
	if secondID != 1 || secondKey == firstKey || secondRef == firstRef {
		t.Errorf("booking after the reset: id %d, key %s, ref %s; before: key %s, ref %s",
			secondID, secondKey, secondRef, firstKey, firstRef)
	}
}

// Spec 012 R1: seed -reset clears the outbox, the fake mailbox and the
// stats with the bookings and hotels, and keeps processed_events and users.
func TestSeed_R1_ResetClearsEventsKeepsProcessed(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := seedTx(ctx, tx, smallOptions()); err != nil {
		t.Fatalf("seed -reset: %v", err)
	}
	var userID int64
	var eventID string
	if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('seed-events@example.com', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `
		WITH h AS (
			INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
			SELECT $1, min(id), '2031-03-01', '2031-03-03', 2, 200, 'booked', 'k', now(), now() + interval '10 minutes'
			FROM room_types RETURNING id),
		b AS (
			INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation,
			                      idempotency_key, charge_ref, created_at, confirmed_at)
			SELECT $1, id, 'confirmed', 'pm_card_ok', 200, true, 'k', 'ch_fake_seed', now(), now() FROM h RETURNING id),
		e AS (
			INSERT INTO outbox_events (event_type, booking_id, payload)
			SELECT 'booking.confirmed', id, '{}' FROM b RETURNING event_id, booking_id),
		m AS (
			INSERT INTO sent_emails (event_id, booking_id, user_id, to_address, kind, subject, body)
			SELECT event_id, booking_id, $1, 'seed-events@example.com', 'booking_confirmed', 's', 'b' FROM e RETURNING event_id),
		p AS (
			INSERT INTO processed_events (consumer, event_id) SELECT 'email', event_id FROM m RETURNING event_id),
		s AS (
			INSERT INTO booking_daily_stats (day, hotel_id, confirmed, confirmed_revenue)
			SELECT '2031-03-01', min(id), 1, 200 FROM hotels RETURNING day)
		SELECT event_id::text FROM p, s`, userID).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	if _, err := seedTx(ctx, tx, smallOptions()); err != nil {
		t.Fatalf("second seed -reset: %v", err)
	}
	var outbox, mails, stats, processed, users int
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM outbox_events), (SELECT count(*) FROM sent_emails),
		       (SELECT count(*) FROM booking_daily_stats),
		       (SELECT count(*) FROM processed_events WHERE event_id = $1::uuid),
		       (SELECT count(*) FROM users WHERE id = $2)`, eventID, userID).Scan(&outbox, &mails, &stats, &processed, &users); err != nil {
		t.Fatal(err)
	}
	if outbox != 0 || mails != 0 || stats != 0 || processed != 1 || users != 1 {
		t.Errorf("after seed -reset: %d events, %d emails, %d stats, %d processed, %d users; want 0, 0, 0, 1, 1",
			outbox, mails, stats, processed, users)
	}
}

// Spec 015 R1: seed -reset clears the bookings, and leaves experiments,
// exposures and visitors' bookings exactly as they were.
func TestSeed_R1_ResetKeepsExperiments(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := seedTx(ctx, tx, smallOptions()); err != nil {
		t.Fatalf("seed -reset: %v", err)
	}
	const visitor = "7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34"
	if _, err := tx.Exec(ctx, `
		WITH u AS (
			INSERT INTO users (email, password_hash) VALUES ('seed-experiments@example.com', 'x') RETURNING id),
		h AS (
			INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
			SELECT u.id, (SELECT min(id) FROM room_types), '2031-03-01', '2031-03-03', 2, 200, 'booked', 'k', now(), now() + interval '10 minutes'
			FROM u RETURNING id, user_id),
		b AS (
			INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation,
			                      idempotency_key, charge_ref, created_at, confirmed_at, visitor_id)
			SELECT user_id, id, 'confirmed', 'pm_card_ok', 200, true, 'k', 'ch_fake_seed', now(), now(), $1::uuid FROM h
			RETURNING visitor_id, confirmed_at),
		e AS (
			INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
			                         planned_control, planned_treatment, started_at)
			VALUES ('seed-check', 'Seed check', 50, 1000, 200, 3841, 3841, now()) RETURNING id),
		x AS (
			INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
			SELECT id, $1::uuid, 'control', now() FROM e)
		INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at)
		SELECT gen_random_uuid(), visitor_id, confirmed_at FROM b`, visitor); err != nil {
		t.Fatal(err)
	}
	// state is every row of the three tables, as text, and the visitor's bookings.
	state := func() (rows string, bookings int) {
		t.Helper()
		if err := tx.QueryRow(ctx, `
			SELECT concat_ws(E'\n',
			           (SELECT string_agg(e::text, ',' ORDER BY id) FROM experiments e),
			           (SELECT string_agg(x::text, ',' ORDER BY experiment_id, visitor_id) FROM experiment_exposures x),
			           (SELECT string_agg(v::text, ',' ORDER BY event_id) FROM visitor_bookings v)),
			       (SELECT count(*) FROM bookings WHERE visitor_id = $1)`, visitor).Scan(&rows, &bookings); err != nil {
			t.Fatal(err)
		}
		return rows, bookings
	}
	before, booked := state()
	if booked != 1 || strings.Count(before, visitor) < 2 {
		t.Fatalf("setup: %d bookings, rows:\n%s", booked, before)
	}
	if _, err := seedTx(ctx, tx, smallOptions()); err != nil {
		t.Fatalf("second seed -reset: %v", err)
	}
	after, booked := state()
	if booked != 0 {
		t.Errorf("%d bookings after seed -reset, want 0", booked)
	}
	if after != before {
		t.Errorf("experiment rows changed by seed -reset:\n%s\nbefore:\n%s", after, before)
	}
}
