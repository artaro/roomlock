package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/artaro/roomlock/api/internal/experiment"
	"github.com/artaro/roomlock/api/internal/httpapi"
)

const (
	noDB = "postgres://nobody@127.0.0.1:1/none" // never reached by a failing check
	day  = 24 * time.Hour
)

// uuids finds a visitor ID in any output, with or without dashes.
var uuids = regexp.MustCompile(`(?i)[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}`)

// fixture runs simulate with keys of its own.
type fixture struct {
	t    *testing.T
	url  string
	pool *pgxpool.Pool
}

// newFixture holds the catalog test lock (20091) shared until t ends, as every
// test that uses the experiment tables does. Call it once per t.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	lock, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close(ctx) }) // also releases the lock
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_lock_shared(20091)`); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &fixture{t: t, url: url, pool: pool}
}

// key returns a new key, and deletes its experiment and bookings when t ends.
func (f *fixture) key() string {
	key := "sim-t-" + strings.ToLower(rand.Text())
	f.t.Cleanup(func() {
		f.exec(`DELETE FROM visitor_bookings WHERE visitor_id IN (
			SELECT visitor_id FROM experiment_exposures x JOIN experiments e ON e.id = x.experiment_id WHERE e.key = $1)`, key)
		f.exec(`DELETE FROM experiments WHERE key = $1`, key)
	})
	return key
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		f.t.Error(err)
	}
}

func (f *fixture) count(sql string, args ...any) (n int) {
	f.t.Helper()
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// rolledBack simulates in a transaction that leaves nothing, and lets read
// look at the rows before they are gone.
func (f *fixture) rolledBack(s experiment.Simulation, now time.Time, read func(pgx.Tx)) experiment.Result {
	f.t.Helper()
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	res, err := experiment.Simulate(ctx, tx, s, now)
	if err != nil {
		f.t.Fatalf("%+v: %v", s, err)
	}
	if read != nil {
		read(tx)
	}
	return res
}

// Spec 015 R16: Postgres knows the new rows before it counts them. In a table
// that it believes to be empty, a plan of 100,000 took minutes to count.
func TestSimulate_R16_CountsWithFreshStatistics(t *testing.T) {
	f := newFixture(t)
	// No other row is from 2045, and a rollback undoes pg_stats, unlike the row
	// counts in pg_class. So only this simulation's own ANALYZE knows the year.
	f.rolledBack(defaults(f.key()), time.Date(2045, 7, 1, 0, 0, 0, 0, time.UTC), func(tx pgx.Tx) {
		var known int
		if err := tx.QueryRow(context.Background(), `SELECT count(*) FROM pg_stats
			WHERE (tablename, attname) IN (('experiment_exposures', 'exposed_at'), ('visitor_bookings', 'occurred_at'))
			  AND '2045-01-01' < ANY (histogram_bounds::text::timestamptz[])`).Scan(&known); err != nil {
			t.Fatal(err)
		}
		if known != 2 {
			t.Errorf("Postgres has fresh statistics of %d of the 2 tables", known)
		}
	})
}

func defaults(key string) experiment.Simulation {
	return experiment.Simulation{Key: key, BaselineBps: 1000, MinimumEffectBps: 200, ControlBps: 1000, TreatmentBps: 1200, Seed: 1}
}

// Spec 015 R16: the same flags give the same counts, whenever they run, and
// what is stored is an experiment that the results endpoint judges alike.
func TestSimulate_R16_Repeatable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	key := f.key()
	before := f.rolledBack(defaults(key), time.Date(2031, 5, 1, 12, 0, 0, 0, time.UTC), nil)
	var out, stderr bytes.Buffer
	if code := run(ctx, []string{"-key", key}, f.url, &out, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit status %d, stderr %s", code, &stderr)
	}
	stored, err := experiment.NewRepository(f.pool).Results(ctx, key, time.Now().Add(365*day))
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := httpapi.PrintExperimentResult(&want, stored); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(out.Bytes()) || out.String() != want.String() {
		t.Errorf("printed %s, but the endpoint answers %s", &out, &want)
	}

	e := stored.Experiment
	if e.StoppedAt == nil || time.Since(*e.StoppedAt).Abs() > time.Minute || !e.StartedAt.Equal(e.StoppedAt.Add(-29*day)) {
		t.Fatalf("started %s, stopped %v; want 29 days ago and now", e.StartedAt, e.StoppedAt)
	}
	if want := "Simulated visitors. True booking rates 10.00% and 12.00%, seed 1."; e.Description != want || !e.Simulated() {
		t.Errorf("description %q, want %q", e.Description, want)
	}
	if want := e.StoppedAt.Add(-2*day + time.Hour); stored.ResultAt == nil || !stored.ResultAt.Equal(want) {
		t.Errorf("result at %v, want %s", stored.ResultAt, want)
	}
	// 20 days of exposures, evenly spread, with the variant a real visitor gets.
	rows, err := f.pool.Query(ctx, `SELECT visitor_id::text, variant, exposed_at FROM experiment_exposures x
		JOIN experiments e ON e.id = x.experiment_id WHERE e.key = $1 ORDER BY exposed_at`, key)
	if err != nil {
		t.Fatal(err)
	}
	var visitor, variant string
	var at, last time.Time
	i, total := 0, stored.Visitors.Control+stored.Visitors.Treatment
	if _, err := pgx.ForEachRow(rows, []any{&visitor, &variant, &at}, func() error {
		if _, err := experiment.ParseVisitorID([]string{visitor}); err != nil || variant != experiment.Assign(key, 50, visitor) {
			t.Errorf("visitor %d: %s in %s", i, visitor, variant)
		}
		if want := e.StartedAt.Add(20 * day / time.Duration(total) * time.Duration(i)); at.Sub(want).Abs() > 5*time.Minute {
			t.Errorf("visitor %d of %d came at %s, want about %s", i, total, at, want)
		}
		i, last = i+1, at
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if i != total || !last.Equal(e.StoppedAt.Add(-9*day)) {
		t.Errorf("%d visitors, the last at %s; want %d and 9 days before the stop", i, last, total)
	}

	// Only the times may differ between the two runs.
	before.Experiment, before.ResultAt = stored.Experiment, stored.ResultAt
	if !reflect.DeepEqual(before, stored) {
		t.Errorf("second run %+v, first run %+v", stored, before)
	}
}

// Spec 015 R16: counts from a separate Python program (hashlib). They change
// with the key, the seed and the rates, and with nothing else.
func TestSimulate_R16_KnownCounts(t *testing.T) {
	f := newFixture(t)
	const key = "sim-price-display" // always rolled back, so tests never leave it
	seen := map[string]string{}
	for _, tc := range []struct {
		name             string
		s                experiment.Simulation
		visitors, booked experiment.Counts
		otherVisitors    bool // than every case before it
	}{
		{"defaults", defaults(key), experiment.Counts{Control: 3963, Treatment: 3841}, experiment.Counts{Control: 369, Treatment: 461}, true},
		{"no effect", experiment.Simulation{Key: key, BaselineBps: 1000, MinimumEffectBps: 200, ControlBps: 1000, TreatmentBps: 1000, Seed: 1},
			experiment.Counts{Control: 3963, Treatment: 3841}, experiment.Counts{Control: 369, Treatment: 389}, false},
		{"another seed", experiment.Simulation{Key: key, BaselineBps: 1000, MinimumEffectBps: 200, ControlBps: 1000, TreatmentBps: 1200, Seed: 2},
			experiment.Counts{Control: 3939, Treatment: 3841}, experiment.Counts{Control: 380, Treatment: 508}, true},
		{"another key", defaults("sim-other"), experiment.Counts{Control: 3948, Treatment: 3841}, experiment.Counts{Control: 388, Treatment: 446}, true},
		{"nobody and everybody", experiment.Simulation{Key: key, BaselineBps: 1000, MinimumEffectBps: 200, ControlBps: 0, TreatmentBps: 10000, Seed: -1},
			experiment.Counts{Control: 3890, Treatment: 3841}, experiment.Counts{Control: 0, Treatment: 3841}, true},
	} {
		res := f.rolledBack(tc.s, time.Now(), func(tx pgx.Tx) {
			if !tc.otherVisitors {
				return
			}
			rows, _ := tx.Query(context.Background(), `SELECT visitor_id::text FROM experiment_exposures x
				JOIN experiments e ON e.id = x.experiment_id WHERE e.key = $1`, tc.s.Key)
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range ids {
				if other, ok := seen[id]; ok {
					t.Fatalf("%s shares a visitor with %s", tc.name, other)
				}
				seen[id] = tc.name
			}
		})
		if res.Test == nil {
			t.Fatalf("%s: %+v has no test", tc.name, res)
		}
		booked := experiment.Counts{Control: res.Test.Control.Booked, Treatment: res.Test.Treatment.Booked}
		if res.Visitors != tc.visitors || booked != tc.booked {
			t.Errorf("%s: %+v visitors, %+v booked; want %+v and %+v", tc.name, res.Visitors, booked, tc.visitors, tc.booked)
		}
	}
}

// Spec 015 R16, R17: a bad flag, a key that isn't for simulations and a plan
// over the limit are refused before the database is reached.
func TestSimulate_R17_ChecksItsFlags(t *testing.T) {
	for _, tc := range []struct {
		name, url, want string
		args            []string
	}{
		{"no key", noDB, "-key", nil},
		{"malformed key", noDB, "-key", []string{"-key", "sim-Price"}},
		{"key of a real experiment", noDB, "must start with sim-", []string{"-key", "price-display"}},
		{"extra argument", noDB, "unexpected arguments", []string{"-key", "sim-a", "extra"}},
		{"unknown flag", noDB, "flag provided but not defined", []string{"-key", "sim-a", "-split", "10"}},
		{"not a number", noDB, "invalid value", []string{"-key", "sim-a", "-seed", "x"}},
		{"empty number", noDB, "invalid value", []string{"-key", "sim-a", "-control-bps", ""}},
		{"baseline too low", noDB, "-baseline-bps must", []string{"-key", "sim-a", "-baseline-bps", "9", "-minimum-effect-bps", "5000"}},
		{"baseline too high", noDB, "-baseline-bps must", []string{"-key", "sim-a", "-baseline-bps", "9001"}},
		{"effect too low", noDB, "-minimum-effect-bps must be from", []string{"-key", "sim-a", "-minimum-effect-bps", "9"}},
		{"effect too high", noDB, "-minimum-effect-bps must be from", []string{"-key", "sim-a", "-minimum-effect-bps", "5001"}},
		{"both too high", noDB, "9900 together", []string{"-key", "sim-a", "-baseline-bps", "9000", "-minimum-effect-bps", "901"}},
		{"control too low", noDB, "-control-bps must", []string{"-key", "sim-a", "-control-bps", "-1"}},
		{"control too high", noDB, "-control-bps must", []string{"-key", "sim-a", "-control-bps", "10001"}},
		{"treatment too low", noDB, "-treatment-bps must", []string{"-key", "sim-a", "-treatment-bps", "-1"}},
		{"treatment too high", noDB, "-treatment-bps must", []string{"-key", "sim-a", "-treatment-bps", "10001"}},
		{"plan just over the limit", noDB, "needs 100002 visitors", []string{"-key", "sim-a", "-baseline-bps", "3369", "-minimum-effect-bps", "84"}},
		{"missing DATABASE_URL", "", "DATABASE_URL", []string{"-key", "sim-a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			if code := run(context.Background(), tc.args, tc.url, &out, &stderr); code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("exit status %d, printed %s and %s; want 1, nothing and %q", code, &out, &stderr, tc.want)
			}
		})
	}
	// Each limit itself is fine.
	for _, s := range []experiment.Simulation{
		{Key: "sim-a", BaselineBps: 10, MinimumEffectBps: 5000, ControlBps: 0, TreatmentBps: 10000},
		{Key: "sim-a", BaselineBps: 9000, MinimumEffectBps: 900, ControlBps: 10000, TreatmentBps: 0},
	} {
		if err := s.Validate(); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
}

// Spec 015 R16: a taken key, and an error from Postgres when the experiment
// and its visitors are already written, change nothing. A plan at the limit
// works.
func TestSimulate_R16_FailureLeavesNothing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	taken := f.key()
	f.exec(`INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
		planned_control, planned_treatment, started_at) VALUES ($1, 'd', 10, 1000, 200, 5, 5, now())`, taken)
	var out, stderr bytes.Buffer
	if code := run(ctx, []string{"-key", taken}, f.url, &out, &stderr); code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "already used") {
		t.Errorf("taken key: exit status %d, printed %s and %s", code, &out, &stderr)
	}
	if n := f.count(`SELECT count(*) FROM experiments e LEFT JOIN experiment_exposures x ON x.experiment_id = e.id
		WHERE key = $1 AND description = 'd' AND stopped_at IS NULL AND x.visitor_id IS NULL`, taken); n != 1 {
		t.Error("the experiment that had the key has changed")
	}

	halfway := f.key()
	f.failHalfway(halfway)
	stderr.Reset()
	if code := run(ctx, []string{"-key", halfway}, f.url, &out, &stderr); code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "visitor_bookings_pkey") {
		t.Errorf("failure halfway: exit status %d, printed %s and %s", code, &out, &stderr)
	}
	if n := f.count(`SELECT count(*) FROM experiments WHERE key = $1`, halfway); n != 0 {
		t.Error("half an experiment stayed")
	}

	largest := f.key()
	stderr.Reset()
	if code := run(ctx, []string{"-key", largest, "-baseline-bps", "3210", "-minimum-effect-bps", "83"}, f.url, &out, &stderr); code != 0 {
		t.Errorf("plan of 100,000: exit status %d, %s", code, &stderr)
	}
}

// failHalfway makes a later simulation with this key and the default flags
// fail at its last table, which it writes after the other two: one of its
// bookings is there already.
func (f *fixture) failHalfway(key string) {
	f.t.Helper()
	var event string
	f.rolledBack(defaults(key), time.Now(), func(tx pgx.Tx) {
		if err := tx.QueryRow(context.Background(), `SELECT event_id::text FROM visitor_bookings b
			JOIN experiment_exposures x USING (visitor_id) JOIN experiments e ON e.id = x.experiment_id
			WHERE e.key = $1 LIMIT 1`, key).Scan(&event); err != nil {
			f.t.Fatal(err)
		}
	})
	f.exec(`INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at) VALUES ($1, gen_random_uuid(), now())`, event)
	f.t.Cleanup(func() { f.exec(`DELETE FROM visitor_bookings WHERE event_id = $1`, event) })
}

// Spec 015 R18: nothing that simulate prints holds a visitor ID, whether it
// works or Postgres refuses one of its visitors by name.
func TestSimulate_R18_NoVisitorID(t *testing.T) {
	f := newFixture(t)
	works, fails := f.key(), f.key()
	f.failHalfway(fails)
	for key, want := range map[string]int{works: 0, fails: 1} {
		var out, stderr bytes.Buffer
		if code := run(context.Background(), []string{"-key", key}, f.url, &out, &stderr); code != want || out.Len()+stderr.Len() == 0 {
			t.Fatalf("exit status %d, want %d: %s", code, want, &stderr)
		}
		if id := uuids.FindString(out.String() + stderr.String()); id != "" {
			t.Errorf("exit status %d: the output has the ID %s", want, id)
		}
	}
}
