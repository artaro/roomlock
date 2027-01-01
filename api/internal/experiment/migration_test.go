package experiment

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// catalogTestLock: same value in cmd/seed, internal/booking and others.
const catalogTestLock = 20091

// Spec 015 R1: the migration goes down with every new table and column in
// use, and up again, and its tables refuse impossible rows. It takes
// table-wide locks, so it holds the catalog test lock exclusively, and rolls
// everything back.
func TestMigration_R1_ExperimentsUpAndDown(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) }) // also releases the lock
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, catalogTestLock)
	must(err)
	tx, err := conn.Begin(ctx)
	must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := tx.Exec(ctx, sql, args...)
		must(err)
	}
	// code runs sql in a savepoint and returns its SQLSTATE, "" if it worked.
	code := func(sql string, args ...any) string {
		t.Helper()
		sp, err := tx.Begin(ctx)
		must(err)
		defer func() { _ = sp.Rollback(ctx) }()
		_, err = sp.Exec(ctx, sql, args...)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return pgErr.Code
		}
		must(err)
		return ""
	}
	migration := func(name string) string {
		t.Helper()
		sql, err := os.ReadFile("../../migrations/000008_experiments." + name + ".sql")
		must(err)
		return string(sql)
	}

	const (
		visitor  = "7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34"
		addEvent = `INSERT INTO processed_events (consumer, event_id) VALUES ($1, '015a0000-0000-4000-8000-000000000001')`
		refused  = "23514" // check_violation
	)
	var hotelID, bookingID int64
	must(tx.QueryRow(ctx, `INSERT INTO hotels (name, city, stars) VALUES ('R1', 'TestCity-R1-experiments', 3) RETURNING id`).Scan(&hotelID))
	must(tx.QueryRow(ctx, `
		WITH u AS (INSERT INTO users (email, password_hash) VALUES ('r1@experiments.test', 'x') RETURNING id),
		     rt AS (INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, 'R1', 2, 100) RETURNING id),
		     h AS (INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
		           SELECT u.id, rt.id, '2031-03-01', '2031-03-03', 2, 300, 'booked', 'h1', now(), now() + interval '10 minutes' FROM u, rt
		           RETURNING id, user_id)
		INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation,
		                      idempotency_key, charge_ref, created_at, confirmed_at, visitor_id)
		SELECT user_id, id, 'confirmed', 'pm_card_ok', 300, true, 'b1', 'ch_fake_1', now(), now(), $2 FROM h
		RETURNING id`, hotelID, visitor).Scan(&bookingID))

	// fill puts a row in every new table and one per consumer.
	fill := func() {
		t.Helper()
		exec(`
			WITH e AS (
				INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
				                         planned_control, planned_treatment, started_at)
				VALUES ('r1-migration', 'R1', 50, 1000, 200, 3841, 3841, now()) RETURNING id)
			INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
			SELECT id, $1, 'control', now() FROM e`, visitor)
		exec(`INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at) VALUES (gen_random_uuid(), $1, now())`, visitor)
		exec(addEvent, "experiments")
	}
	exec(addEvent, "email")
	exec(addEvent, "analytics")
	fill()

	// The limits of each column, from both sides (6.1).
	const add = `INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
		planned_control, planned_treatment, started_at, stopped_at)
		VALUES ($1, repeat('d', $2), $3, $4, $5, $6, $7, '2031-01-01', '2031-01-01'::timestamptz + make_interval(secs => $8))`
	for _, tc := range []struct {
		name string
		args []any
		want string
	}{
		{"lowest values", []any{"abc", 1, 10, 10, 10, 1, 1, 0}, ""},
		{"highest values", []any{"a23456789-123456789-123456789-123456789-123456789-", 200, 90, 4900, 5000, 1, 1, 1}, ""},
		{"highest baseline", []any{"r1-ok", 1, 50, 9000, 900, 1, 1, 1}, ""},
		{"used key", []any{"r1-migration", 1, 50, 1000, 200, 1, 1, 1}, "23505"},
		{"key of 2", []any{"ab", 1, 50, 1000, 200, 1, 1, 1}, refused},
		{"key of 51", []any{"a23456789-123456789-123456789-123456789-123456789-1", 1, 50, 1000, 200, 1, 1, 1}, refused},
		{"key with a colon", []any{"r1:bad", 1, 50, 1000, 200, 1, 1, 1}, refused},
		{"no description", []any{"r1-bad", 0, 50, 1000, 200, 1, 1, 1}, refused},
		{"description of 201", []any{"r1-bad", 201, 50, 1000, 200, 1, 1, 1}, refused},
		{"9 percent", []any{"r1-bad", 1, 9, 1000, 200, 1, 1, 1}, refused},
		{"91 percent", []any{"r1-bad", 1, 91, 1000, 200, 1, 1, 1}, refused},
		{"baseline of 9", []any{"r1-bad", 1, 50, 9, 200, 1, 1, 1}, refused},
		{"baseline of 9001", []any{"r1-bad", 1, 50, 9001, 200, 1, 1, 1}, refused},
		{"effect of 9", []any{"r1-bad", 1, 50, 1000, 9, 1, 1, 1}, refused},
		{"effect of 5001", []any{"r1-bad", 1, 50, 1000, 5001, 1, 1, 1}, refused},
		{"sum of 9901", []any{"r1-bad", 1, 50, 9000, 901, 1, 1, 1}, refused},
		{"no control planned", []any{"r1-bad", 1, 50, 1000, 200, 0, 1, 1}, refused},
		{"no treatment planned", []any{"r1-bad", 1, 50, 1000, 200, 1, 0, 1}, refused},
		{"stopped before it started", []any{"r1-bad", 1, 50, 1000, 200, 1, 1, -1}, refused},
	} {
		if got := code(add, tc.args...); got != tc.want {
			t.Errorf("%s: code %q, want %q", tc.name, got, tc.want)
		}
	}
	const expose = `INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
		SELECT id, $1, $2, now() FROM experiments WHERE key = 'r1-migration'`
	if got := code(expose, visitor, "treatment"); got != "23505" {
		t.Errorf("second exposure of one visitor: code %q, want 23505", got)
	}
	if got := code(expose, "00000000-0000-4000-8000-000000000000", "other"); got != refused {
		t.Errorf("unknown variant: code %q, want %s", got, refused)
	}

	// Down with all of it in use: only what 012 and 010 had is left.
	exec(migration("down"))
	var tables, columns, events, bookings int
	must(tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM pg_tables WHERE tablename IN ('experiments', 'experiment_exposures', 'visitor_bookings')),
		       (SELECT count(*) FROM information_schema.columns WHERE table_name = 'bookings' AND column_name = 'visitor_id'),
		       (SELECT count(*) FROM processed_events WHERE event_id = '015a0000-0000-4000-8000-000000000001'),
		       (SELECT count(*) FROM bookings WHERE id = $1)`, bookingID).Scan(&tables, &columns, &events, &bookings))
	if tables != 0 || columns != 0 || events != 2 || bookings != 1 {
		t.Errorf("after down: %d tables, %d columns, %d processed events, %d bookings; want 0, 0, 2, 1", tables, columns, events, bookings)
	}
	if got := code(addEvent, "experiments"); got != refused {
		t.Errorf("experiments consumer after down: code %q, want %s", got, refused)
	}

	// Up again: old bookings have no visitor, and everything works as before.
	exec(migration("up"))
	var visitors int
	must(tx.QueryRow(ctx, `SELECT count(visitor_id) FROM bookings WHERE id = $1`, bookingID).Scan(&visitors))
	if visitors != 0 {
		t.Error("a booking has a visitor after down and up")
	}
	fill()
	if got := code(addEvent, "other"); got != refused {
		t.Errorf("unknown consumer: code %q, want %s", got, refused)
	}
}

// Spec 015 R1: a deploy migrates while the old worker runs. The email
// consumer locks processed_events and then bookings (the foreign key of
// sent_emails), so a migration that locks them the other way round can be
// cancelled as a deadlock, which blocks every later deploy. The test stops a
// consumer between its two locks. It has its own database, so it needs no
// test lock.
func TestMigration_R1_NoDeadlockWithTheWorker(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := pgx.Connect(ctx, url)
	must(err)
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	name := fmt.Sprintf("roomlock_experiment_%d", time.Now().UnixNano())
	_, err = admin.Exec(ctx, "CREATE DATABASE "+name)
	must(err)
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	connect := func() *pgx.Conn {
		t.Helper()
		cfg := admin.Config().Copy()
		cfg.Database = name
		conn, err := pgx.ConnectConfig(ctx, cfg)
		must(err)
		return conn // closed by DROP DATABASE ... WITH (FORCE)
	}
	migrator, worker := connect(), connect()
	run := func(file string) error {
		sql, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		// Without arguments, a file runs as one transaction, as in a deploy.
		_, err = migrator.Exec(ctx, string(sql))
		return err
	}
	const up, down = "../../migrations/000008_experiments.up.sql", "../../migrations/000008_experiments.down.sql"
	files, err := filepath.Glob("../../migrations/*.up.sql") // sorted
	must(err)
	for _, file := range files {
		if file == up {
			break // the schema that the old worker runs on
		}
		must(run(file))
	}

	for _, file := range []string{up, down} {
		tx, err := worker.Begin(ctx)
		must(err)
		_, err = tx.Exec(ctx, `INSERT INTO processed_events (consumer, event_id) VALUES ('email', gen_random_uuid())`)
		must(err)
		done := make(chan error, 1)
		go func() { done <- run(file) }()
		for waiting := false; !waiting; time.Sleep(5 * time.Millisecond) {
			must(admin.QueryRow(ctx, `SELECT cardinality(pg_blocking_pids($1::int)) > 0`, migrator.PgConn().PID()).Scan(&waiting))
		}
		// The lock that the foreign key takes; it needs no row to conflict.
		_, workerErr := tx.Exec(ctx, `SELECT FROM bookings FOR KEY SHARE`)
		if workerErr == nil {
			workerErr = tx.Commit(ctx)
		} else {
			_ = tx.Rollback(ctx)
		}
		if err := <-done; err != nil || workerErr != nil {
			t.Fatalf("%s: migration %v, worker %v; want both to succeed", filepath.Base(file), err, workerErr)
		}
	}
}

// Spec 017 R24: the migration numbers the exposures in the order that the results used
// until now, by time and then visitor ID, and new ones come after them.
func TestMigration_R24_KeepsTheOrder(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := pgx.Connect(ctx, url)
	must(err)
	t.Cleanup(func() { _ = admin.Close(ctx) })
	name := fmt.Sprintf("roomlock_arrival_%d", time.Now().UnixNano())
	_, err = admin.Exec(ctx, "CREATE DATABASE "+name)
	must(err)
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	cfg := admin.Config().Copy()
	cfg.Database = name
	conn, err := pgx.ConnectConfig(ctx, cfg)
	must(err)
	t.Cleanup(func() { _ = conn.Close(ctx) })
	exec := func(sql string) {
		t.Helper()
		_, err := conn.Exec(ctx, sql)
		must(err)
	}
	migrate := func(file string) {
		t.Helper()
		sql, err := os.ReadFile(file)
		must(err)
		exec(string(sql))
	}
	const up, down = "../../migrations/000010_exposure_arrival.up.sql", "../../migrations/000010_exposure_arrival.down.sql"
	files, err := filepath.Glob("../../migrations/*.up.sql") // sorted
	must(err)
	for _, file := range files {
		if file == up {
			break
		}
		migrate(file)
	}
	migrate(up) // an empty table
	migrate(down)
	const expose = `INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
		SELECT e.id, gen_random_uuid(), 'control', timestamptz '2031-01-01' + (random() * 5)::int * interval '1 second'
		FROM experiments e, generate_series(1, 200)`
	exec(`INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps, planned_control, planned_treatment, started_at)
		SELECT 'r24-' || g, 'd', 50, 1000, 200, 5, 5, '2030-12-31' FROM generate_series(1, 3) g`)
	exec(expose)
	exec(`CREATE TABLE before AS SELECT experiment_id, visitor_id, row_number() OVER (PARTITION BY experiment_id ORDER BY exposed_at, visitor_id) AS n FROM experiment_exposures`)
	migrate(up)
	exec(expose)
	var moved, early int
	must(conn.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM before b JOIN (
		            SELECT experiment_id, visitor_id, row_number() OVER (PARTITION BY experiment_id ORDER BY exposed_at, arrival) AS n
		            FROM experiment_exposures JOIN before USING (experiment_id, visitor_id)) a USING (experiment_id, visitor_id) WHERE a.n <> b.n),
		       (SELECT count(*) FROM experiment_exposures x LEFT JOIN before b USING (experiment_id, visitor_id)
		        WHERE b IS NULL AND x.arrival <= 600)`).Scan(&moved, &early))
	if moved != 0 || early != 0 {
		t.Errorf("%d exposures changed their place, and %d new ones have an old number; want 0 and 0", moved, early)
	}
	migrate(down)
}
