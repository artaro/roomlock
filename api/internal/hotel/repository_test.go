package hotel

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// These tests need a migrated Postgres. They run in CI and are skipped
// locally unless TEST_DATABASE_URL is set, e.g.
//
//	TEST_DATABASE_URL=postgres://roomlock:roomlock@localhost:5432/roomlock?sslmode=disable go test ./...
//
// catalogTestLock is the advisory lock key that keeps test packages that
// write the catalog apart from cmd/seed's TRUNCATE tests (same value in
// cmd/seed and internal/hold).
const catalogTestLock = 20091

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// Shared side of the catalog test lock: cmd/seed's TRUNCATE tests take it
	// exclusively, so they never interleave (and deadlock) with these tests.
	// Held until the connection closes.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, catalogTestLock); err != nil {
		t.Fatalf("catalog test lock: %v", err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	t.Cleanup(func() {
		_ = tx.Rollback(ctx) // every test leaves the database untouched
		_ = conn.Close(ctx)
	})
	return tx
}

func mustExec(t *testing.T, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// addHotel inserts a hotel with one room type and inventory for the given
// nights. free[i] is the number of free rooms on night i.
func addHotel(t *testing.T, tx pgx.Tx, name, city string, rating float64, capacity int, price string, start time.Time, free []int) int64 {
	t.Helper()
	var hotelID int64
	if err := tx.QueryRow(context.Background(),
		`INSERT INTO hotels (name, city, stars, rating) VALUES ($1, $2, 4, $3) RETURNING id`,
		name, city, rating).Scan(&hotelID); err != nil {
		t.Fatal(err)
	}
	addRoomType(t, tx, hotelID, capacity, start, nightly(price, len(free)), free)
	return hotelID
}

// nightly returns the same price for n nights.
func nightly(price string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = price
	}
	return out
}

// addRoomType adds a room type with per-night prices and free-room counts.
func addRoomType(t *testing.T, tx pgx.Tx, hotelID int64, capacity int, start time.Time, prices []string, free []int) {
	t.Helper()
	var roomTypeID int64
	ctx := context.Background()
	if err := tx.QueryRow(ctx,
		`INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, 'Standard', $2, $3) RETURNING id`,
		hotelID, capacity, prices[0]).Scan(&roomTypeID); err != nil {
		t.Fatal(err)
	}
	for i, f := range free {
		mustExec(t, tx,
			`INSERT INTO inventory (room_type_id, night, total, booked, price) VALUES ($1, $2, 5, $3, $4)`,
			roomTypeID, start.AddDate(0, 0, i), 5-f, prices[i])
	}
}

func search(t *testing.T, tx pgx.Tx, city string, start time.Time, nights, guests int) []Result {
	t.Helper()
	p := SearchParams{City: city, CheckIn: start, CheckOut: start.AddDate(0, 0, nights), Guests: guests, Limit: defaultLimit}
	got, err := NewRepository(tx).Search(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err = Page(got, p)
	if err != nil {
		t.Fatal(err)
	} // what the API returns: the extra row trimmed (spec 003 R8)
	return got
}

// Spec 002 R4: case-insensitive, but the whole name must match.
func TestSearch_R4_CityCaseInsensitiveExact(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2030, 5, 1, 0, 0, 0, 0, time.UTC)
	addHotel(t, tx, "Exact", "Casetown", 8.0, 2, "100.00", start, []int{1, 1})

	if got := search(t, tx, "CASETOWN", start, 2, 2); len(got) != 1 {
		t.Errorf("upper-case city: got %d hotels, want 1", len(got))
	}
	if got := search(t, tx, "Case", start, 2, 2); len(got) != 0 {
		t.Errorf("partial city: got %d hotels, want 0", len(got))
	}
}

// Spec 002 R5: fromPrice is the cheapest qualifying room type's stay total.
func TestSearch_R5_CheapestRoomTypeTotal(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2030, 5, 10, 0, 0, 0, 0, time.UTC)
	id := addHotel(t, tx, "Two rooms", "Pricetown", 8.0, 2, "200.00", start, []int{1, 1, 1}) // 600.00
	// Cheaper on two nights, dearer on one: 90 + 90 + 250 = 430.00.
	addRoomType(t, tx, id, 2, start, []string{"90.00", "90.00", "250.00"}, []int{1, 1, 1})
	// Cheapest of all, but too small for 2 guests, so it doesn't count.
	addRoomType(t, tx, id, 1, start, nightly("10.00", 3), []int{1, 1, 1})

	got := search(t, tx, "Pricetown", start, 3, 2)
	if len(got) != 1 {
		t.Fatalf("got %d hotels, want 1 (listed once)", len(got))
	}
	if got[0].FromPrice != "430.00" {
		t.Fatalf("fromPrice = %q, want 430.00", got[0].FromPrice)
	}
}

// Spec 002 R6: best rated first, unrated last, ties broken by id.
func TestSearch_R6_OrderByRatingThenID(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2030, 5, 20, 0, 0, 0, 0, time.UTC)
	low := addHotel(t, tx, "Low", "Ordertown", 6.0, 2, "100.00", start, []int{1})
	tieA := addHotel(t, tx, "Tie A", "Ordertown", 9.0, 2, "100.00", start, []int{1})
	unrated := addHotel(t, tx, "Unrated", "Ordertown", 0, 2, "100.00", start, []int{1})
	mustExec(t, tx, `UPDATE hotels SET rating = NULL WHERE id = $1`, unrated)
	tieB := addHotel(t, tx, "Tie B", "Ordertown", 9.0, 2, "100.00", start, []int{1})

	got := search(t, tx, "Ordertown", start, 1, 2)
	want := []int64{tieA, tieB, low, unrated}
	if len(got) != len(want) {
		t.Fatalf("got %d hotels, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("position %d: id %d (%s), want %d", i, got[i].ID, got[i].Name, id)
		}
	}
	if got[3].Rating != nil {
		t.Errorf("unrated hotel rating = %v, want null", *got[3].Rating)
	}
}

// Spec 002 R7: at most 20 results.
func TestSearch_R7_LimitTwenty(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 25; i++ {
		addHotel(t, tx, fmt.Sprintf("Hotel %02d", i), "Bigtown", 8.0, 2, "100.00", start, []int{1})
	}
	if got := search(t, tx, "Bigtown", start, 1, 2); len(got) != 20 {
		t.Fatalf("got %d hotels, want 20", len(got))
	}
}

// Spec 002 R8: no matches is an empty list, not nil (which would be JSON null).
func TestSearch_R8_EmptyIsArray(t *testing.T) {
	tx := testTx(t)
	got := search(t, tx, "Nowhere-at-all", time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC), 1, 1)
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want an empty non-nil slice", got)
	}
}

// Spec 002 R2: only hotels with a fitting room type free on every night.
func TestSearch_R2_OnlyHotelsFreeEveryNight(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2030, 3, 1, 0, 0, 0, 0, time.UTC)
	city := "Testville"

	addHotel(t, tx, "Always free", city, 9.0, 2, "100.00", start, []int{3, 3, 3})
	addHotel(t, tx, "Full on night 2", city, 9.5, 2, "80.00", start, []int{3, 0, 3})
	addHotel(t, tx, "Too small", city, 8.0, 1, "50.00", start, []int{3, 3, 3})
	addHotel(t, tx, "Other city", "Elsewhere", 9.9, 2, "60.00", start, []int{3, 3, 3})

	p := SearchParams{City: "testville", CheckIn: start, CheckOut: start.AddDate(0, 0, 3), Guests: 2, Limit: 20}
	got, err := NewRepository(tx).Search(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 1 {
		t.Fatalf("got %d hotels, want 1: %+v", len(got), got)
	}
	if got[0].Name != "Always free" {
		t.Errorf("name = %q, want %q", got[0].Name, "Always free")
	}
	if got[0].FromPrice != "300.00" {
		t.Errorf("fromPrice = %q, want 300.00 (3 nights x 100.00)", got[0].FromPrice)
	}
}

// Spec 002 R3: the check-out date is not a night of the stay.
func TestSearch_R3_CheckOutNightNotRequired(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2030, 4, 1, 0, 0, 0, 0, time.UTC)
	// Free on nights 0 and 1, full on night 2 (the check-out day).
	addHotel(t, tx, "Leaves before the full night", "Edgecase", 8.0, 2, "100.00", start, []int{1, 1, 0})

	p := SearchParams{City: "Edgecase", CheckIn: start, CheckOut: start.AddDate(0, 0, 2), Guests: 2, Limit: 20}
	got, err := NewRepository(tx).Search(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d hotels, want 1", len(got))
	}
}
