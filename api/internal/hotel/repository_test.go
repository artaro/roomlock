package hotel

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// These tests need a migrated Postgres. They run in CI and are skipped
// locally unless TEST_DATABASE_URL is set, e.g.
//
//	TEST_DATABASE_URL=postgres://roomlock:roomlock@localhost:5432/roomlock?sslmode=disable go test ./...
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
func addHotel(t *testing.T, tx pgx.Tx, name, city string, rating float64, capacity int, price string, start time.Time, free []int) {
	t.Helper()
	var hotelID, roomTypeID int64
	ctx := context.Background()
	if err := tx.QueryRow(ctx,
		`INSERT INTO hotels (name, city, stars, rating) VALUES ($1, $2, 4, $3) RETURNING id`,
		name, city, rating).Scan(&hotelID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, 'Standard', $2, $3) RETURNING id`,
		hotelID, capacity, price).Scan(&roomTypeID); err != nil {
		t.Fatal(err)
	}
	for i, f := range free {
		mustExec(t, tx,
			`INSERT INTO inventory (room_type_id, night, total, booked, price) VALUES ($1, $2, 5, $3, $4)`,
			roomTypeID, start.AddDate(0, 0, i), 5-f, price)
	}
}

func TestSearchFindsOnlyHotelsFreeEveryNight(t *testing.T) {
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

func TestSearchCheckOutNightIsNotRequired(t *testing.T) {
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
