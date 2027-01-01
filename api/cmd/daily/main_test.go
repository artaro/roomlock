package main

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// ownDatabase creates a migrated database for one test, because /daily reads and writes
// every room type (spec 017 section 8, "Isolation").
func ownDatabase(t *testing.T) (*pgx.Conn, string) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	name := fmt.Sprintf("roomlock_daily_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	cfg := admin.Config()
	own := fmt.Sprintf("host=%s port=%d user=%s password='%s' dbname=%s sslmode=disable",
		cfg.Host, cfg.Port, cfg.User, cfg.Password, name)
	conn, err := pgx.Connect(ctx, own)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	// A release runs these tests on a newer version's schema (spec 017 R10).
	dir := cmp.Or(os.Getenv("TEST_MIGRATIONS_DIR"), "../../migrations")
	files, err := filepath.Glob(filepath.Join(dir, "*.up.sql")) // sorted
	if err != nil || len(files) == 0 {
		t.Fatalf("migrations: %v, %v", files, err)
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	return conn, own
}

// checksum covers every column of every night.
func checksum(t *testing.T, conn *pgx.Conn) string {
	t.Helper()
	return one[string](t, conn, `SELECT md5(string_agg(i::text, ',' ORDER BY room_type_id, night)) FROM inventory i`)
}

func one[T any](t *testing.T, conn *pgx.Conn, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := conn.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// Spec 017 R4: /daily adds every missing night from today (UTC) to 90 days ahead, with
// the seed's prices, and changes no existing one.
func TestDaily_R4_AddsMissingNights(t *testing.T) {
	conn, url := ownDatabase(t)
	ctx := context.Background()
	mustExec := func(sql string, args ...any) int64 {
		t.Helper()
		tag, err := conn.Exec(ctx, sql, args...)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return tag.RowsAffected()
	}
	daily := func(now time.Time) {
		t.Helper()
		if err := run(ctx, url, now, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		if got := one[time.Time](t, conn, `SELECT last_success_at FROM job_runs WHERE job = 'daily'`); !got.Equal(now) {
			t.Errorf("job_runs says %v, want %v", got, now)
		}
	}

	// The seed starts at the real today, so this test does too. It seeds more days than
	// /daily looks ahead, to compare every price that /daily writes with the seed's.
	seed := exec.Command("go", "run", "../seed", "-hotels-per-city", "2", "-days", "100")
	seed.Env = append(os.Environ(), "DATABASE_URL="+url)
	if out, err := seed.CombinedOutput(); err != nil {
		t.Fatalf("seed: %v\n%s", err, out)
	}
	mustExec(`CREATE TABLE seeded AS SELECT * FROM inventory`)
	today := one[time.Time](t, conn, `SELECT min(night)::timestamp FROM inventory`)
	noon := today.Add(12 * time.Hour)
	const window = `night BETWEEN $1::date AND $1::date + 90`

	// Nothing is missing, so nothing changes.
	before := checksum(t, conn)
	daily(noon)
	if checksum(t, conn) != before {
		t.Fatal("a run with nothing missing changed the inventory")
	}

	// A normal day: the last two nights of the window and all later ones are missing. One
	// hotel changed its room count, one has a sold-out night with its own price.
	mustExec(`DELETE FROM inventory WHERE night > $1::date + 88`, today)
	mustExec(`UPDATE inventory SET total = total + 7 WHERE room_type_id = 1 AND night = $1::date + 88`, today)
	mustExec(`UPDATE inventory SET booked = total, held = 0, price = 1.23 WHERE room_type_id = 2 AND night = $1::date + 3`, today)
	mustExec(`CREATE TABLE before_run AS SELECT * FROM inventory`)
	daily(noon)
	if n := one[int](t, conn, `SELECT count(*) FROM before_run b LEFT JOIN inventory i USING (room_type_id, night) WHERE i IS NULL OR i::text <> b::text`); n != 0 {
		t.Errorf("%d existing nights changed", n)
	}
	checkWindow := func(from time.Time) {
		t.Helper()
		missing := one[int](t, conn, `
			SELECT count(*) FROM room_types rt CROSS JOIN generate_series(0, 90) g
			WHERE NOT EXISTS (SELECT 1 FROM inventory i WHERE i.room_type_id = rt.id AND i.night = $1::date + g)`, from)
		if missing != 0 {
			t.Errorf("%d nights are missing from %s on", missing, from.Format(time.DateOnly))
		}
	}
	checkWindow(today)
	if n := one[int](t, conn, `SELECT count(*) FROM inventory WHERE NOT (`+window+`)`, today); n != 0 {
		t.Errorf("%d nights outside today to 90 days ahead", n)
	}
	const added = `FROM inventory i JOIN seeded s USING (room_type_id, night)
		WHERE NOT EXISTS (SELECT 1 FROM before_run b WHERE (b.room_type_id, b.night) = (i.room_type_id, i.night))`
	if n := one[int](t, conn, `SELECT count(*) `+added); n != 2*one[int](t, conn, `SELECT count(*) FROM room_types`) {
		t.Errorf("%d nights added, want 2 for each room type", n)
	}
	if n := one[int](t, conn, `SELECT count(*) `+added+` AND i.price <> s.price`); n != 0 {
		t.Errorf("%d new nights have another price than the seed's", n)
	}
	if n := one[int](t, conn, `SELECT count(*) `+added+` AND (i.booked, i.held) <> (0, 0)`); n != 0 {
		t.Errorf("%d new nights are partly sold", n)
	}
	if n := one[int](t, conn, `SELECT count(*) `+added+` AND i.total <> s.total + CASE WHEN room_type_id = 1 THEN 7 ELSE 0 END`); n != 0 {
		t.Errorf("%d new nights don't have the latest total", n)
	}

	// Twice on the same day adds nothing.
	before = checksum(t, conn)
	daily(noon)
	if checksum(t, conn) != before {
		t.Error("a second run changed the inventory")
	}

	// The day is UTC's: one second before its midnight nothing is missing, at midnight one
	// night is, though the database's own time zone is hours ahead (Bangkok's is 7).
	mustExec(`ALTER DATABASE ` + pgx.Identifier{conn.Config().Database}.Sanitize() + ` SET timezone = 'Asia/Bangkok'`)
	daily(today.Add(24*time.Hour - time.Second))
	if checksum(t, conn) != before {
		t.Error("a run at 23:59:59 UTC changed the inventory")
	}
	daily(today.Add(24 * time.Hour))
	checkWindow(today.Add(24 * time.Hour))

	// After a pause of 120 days every night of the window is missing, weekends included.
	mustExec(`DROP TABLE seeded`)
	later := today.AddDate(0, 0, 120)
	daily(later)
	checkWindow(later)
	if n := one[int](t, conn, `
		SELECT count(*) FROM inventory i JOIN room_types rt ON rt.id = i.room_type_id
		WHERE night >= $1::date AND price <> round(base_price * CASE WHEN extract(dow FROM night) IN (5, 6) THEN 1.2 ELSE 1 END, 2)`, later); n != 0 {
		t.Errorf("%d nights after the pause have a wrong price", n)
	}
}

// Spec 017 section 6.1: a run that fails doesn't count as one that worked.
func TestDaily_R4_FailureIsNotRecorded(t *testing.T) {
	conn, url := ownDatabase(t)
	ctx := context.Background()
	before := one[time.Time](t, conn, `SELECT last_success_at FROM job_runs WHERE job = 'daily'`)
	if _, err := conn.Exec(ctx, `ALTER TABLE inventory RENAME TO inventory_away`); err != nil {
		t.Fatal(err)
	}
	// The steps after the failed one still run: an old visitor, and a replaced database.
	if _, err := conn.Exec(ctx, `INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at) VALUES (gen_random_uuid(), $1, now() - interval '1 year')`, newVisitor()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Hour)
	replaced := replacedDatabase(t, conn, now.Add(-8*24*time.Hour))
	if err := run(ctx, url, now, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("run without an inventory table succeeded")
	}
	if id := one[string](t, conn, `SELECT visitor_id::text FROM visitor_bookings`); id[14] != '8' {
		t.Error("the failed step stopped the next one: the old visitor ID is still there")
	}
	if exists(t, conn, replaced) {
		t.Errorf("%s is still there: the failed step stopped a later one", replaced)
	}
	if after := one[time.Time](t, conn, `SELECT last_success_at FROM job_runs WHERE job = 'daily'`); !after.Equal(before) {
		t.Errorf("a failed run moved last_success_at from %v to %v", before, after)
	}
	if err := run(ctx, "", time.Now(), slog.New(slog.DiscardHandler)); err == nil {
		t.Error("run without DATABASE_URL succeeded")
	}
}

// replacedDatabase creates an empty database with the name that a restore at that time
// gives the one it replaces.
func replacedDatabase(t *testing.T, conn *pgx.Conn, at time.Time) string {
	t.Helper()
	name := at.Format("roomlock_before_20060102t150405z")
	create(t, conn, name)
	return name
}

func create(t *testing.T, conn *pgx.Conn, name string) {
	t.Helper()
	ctx := context.Background()
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+quoted) })
}

func exists(t *testing.T, conn *pgx.Conn, name string) bool {
	t.Helper()
	return one[bool](t, conn, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name)
}

// Spec 017 R15: /daily drops a database 7 days after a restore replaced it, not before,
// and no other database.
func TestDaily_R15_DropsReplacedDatabases(t *testing.T) {
	conn, url := ownDatabase(t)
	ctx := context.Background()
	replaced := time.Date(2002, 3, 4, 5, 6, 7, 0, time.UTC) // another year than any other test's
	old := replacedDatabase(t, conn, replaced)
	newer := replacedDatabase(t, conn, replaced.Add(48*time.Hour))
	others := []string{"roomlock_before_x", "roomlock_before_20020304t050607z_copy", "roomlock_beforehand_20020304t050607z"}
	for _, name := range others {
		create(t, conn, name)
	}
	const week = 7 * 24 * time.Hour
	for _, tt := range []struct {
		after    time.Duration
		oldStays bool
	}{{6 * 24 * time.Hour, true}, {week, true}, {week + time.Second, false}, {8 * 24 * time.Hour, false}} {
		if err := run(ctx, url, replaced.Add(tt.after), slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		if got := exists(t, conn, old); got != tt.oldStays {
			t.Errorf("%v after the restore the old database exists: %v, want %v", tt.after, got, tt.oldStays)
		}
	}
	for _, name := range append(others, newer) {
		if !exists(t, conn, name) {
			t.Errorf("%s is gone", name)
		}
	}
}
