package db

import (
	"context"
	"os"
	"testing"
	"time"
)

// Spec 001 R3: startup must fail when the database can't be reached.
// Port 1 on localhost is reserved and refuses connections.
func TestDB_R3_ConnectFailsWhenUnreachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := Connect(ctx, "postgres://roomlock:roomlock@127.0.0.1:1/roomlock?sslmode=disable&connect_timeout=2", nil)
	if err == nil {
		pool.Close()
		t.Fatal("Connect succeeded against an unreachable database, want an error")
	}
}

// Startup waits for a database that is still booting (spec 007 R19, after a
// reboot) and gives up only when its context ends.
func TestDB_ConnectRetriesUntilTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	pool, err := Connect(ctx, "postgres://roomlock:roomlock@127.0.0.1:1/roomlock?sslmode=disable&connect_timeout=1", nil)
	if err == nil {
		pool.Close()
		t.Fatal("Connect succeeded against an unreachable database, want an error")
	}
	if waited := time.Since(start); waited < 2500*time.Millisecond {
		t.Fatalf("Connect gave up after %v, want it to retry until the 3 s context ends", waited)
	}
}

// Spec 001 R12: the database refuses an oversell even if application code
// tries one. Needs a migrated Postgres (TEST_DATABASE_URL); always runs in CI.
func TestSchema_R12_RejectsOversell(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := Connect(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // leave the database untouched

	var roomTypeID int64
	err = tx.QueryRow(ctx, `
		WITH h AS (INSERT INTO hotels (name, city, stars) VALUES ('R12 test', 'Nowhere', 3) RETURNING id)
		INSERT INTO room_types (hotel_id, name, capacity, base_price)
		SELECT id, 'Std', 2, 100 FROM h RETURNING id`).Scan(&roomTypeID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO inventory (room_type_id, night, total, held, booked, price)
		VALUES ($1, '2030-01-01', 2, 1, 1, 100)`, roomTypeID); err != nil {
		t.Fatalf("a full-but-valid row was rejected: %v", err)
	}

	if _, err := tx.Exec(ctx, `SAVEPOINT oversell`); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `UPDATE inventory SET booked = booked + 1 WHERE room_type_id = $1`, roomTypeID)
	if err == nil {
		t.Fatal("oversell update succeeded, want the inventory_no_oversell check to reject it")
	}
}
