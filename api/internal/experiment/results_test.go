package experiment

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// resultsFixture is one experiment with its own key and visitors, because
// other tests' experiments and bookings are in the same tables.
type resultsFixture struct {
	t        *testing.T
	pool     *pgxpool.Pool
	repo     *Repository
	key      string
	id       int64
	visitors []string // for the cleanup of visitor_bookings
}

// start is when every test's experiment starts. No test waits: Results takes
// the time as an argument.
var start = time.Date(2031, 5, 1, 0, 0, 0, 0, time.UTC)

// newResultsFixture holds the catalog lock until t ends, so call it once per t:
// a second call would wait for whoever asked for the lock exclusively in between,
// who waits for the first. Cases that each need a fixture run in t.Run.
func newResultsFixture(t *testing.T, treatmentPercent int, planned Counts) *resultsFixture {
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
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, catalogTestLock); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f := &resultsFixture{t: t, pool: pool, repo: NewRepository(pool), key: "t-" + strings.ToLower(rand.Text())}
	if err := pool.QueryRow(ctx, `
		INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
		                         planned_control, planned_treatment, started_at)
		VALUES ($1, 'd', $2, 1000, 200, $3, $4, $5) RETURNING id`,
		f.key, treatmentPercent, planned.Control, planned.Treatment, start).Scan(&f.id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.exec(`DELETE FROM visitor_bookings WHERE visitor_id::text = ANY($1)
			OR visitor_id IN (SELECT visitor_id FROM experiment_exposures WHERE experiment_id = $2)`, f.visitors, f.id)
		f.exec(`DELETE FROM experiments WHERE id = $1`, f.id)
	})
	return f
}

func (f *resultsFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		f.t.Error(err)
	}
}

// visit stores an exposure and the visitor's bookings, each given as the time
// since the exposure. first makes visitor IDs sort: a lower one comes first.
func (f *resultsFixture) visit(variant string, first int, at time.Time, booked ...time.Duration) {
	f.t.Helper()
	b := make([]byte, 6)
	_, _ = rand.Read(b) // never fails
	visitor := fmt.Sprintf("%08x-0000-4000-8000-%x", first, b)
	f.visitors = append(f.visitors, visitor)
	f.exec(`INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at) VALUES ($1, $2, $3, $4)`,
		f.id, visitor, variant, at)
	for _, after := range booked {
		f.exec(`INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at) VALUES (gen_random_uuid(), $1, $2)`,
			visitor, at.Add(after))
	}
}

func (f *resultsFixture) results(now time.Time) Result {
	f.t.Helper()
	res, err := f.repo.Results(context.Background(), f.key, now)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

const day = 24 * time.Hour

// fillWindow fills a plan of 6 control and 4 treatment visitors. By variant,
// 2 and 3 of them booked in time. The last exposure is returned.
func (f *resultsFixture) fillWindow() (full time.Time) {
	f.t.Helper()
	f.visit(Control, 1, start, -time.Second)               // booked before the exposure
	f.visit(Control, 2, start, 0)                          // in the same second: counts
	f.visit(Control, 3, start, 7*day)                      // a second too late
	f.visit(Control, 4, start, 7*day-time.Second)          // in the last second: counts
	f.visit(Control, 5, start.Add(day))                    // never booked
	f.visit(Treatment, 1, start, time.Hour, 2*time.Hour)   // two bookings count once
	f.visit(Treatment, 2, start, -time.Hour, time.Hour)    // the second one counts
	f.visit(Treatment, 3, start.Add(day), -time.Second)    // before the exposure
	f.visit(Treatment, 4, start.Add(day), 7*day-time.Hour) // counts
	full = start.Add(2 * day)
	f.visit(Control, 6, full)
	// Not in the sample: the same second, but a higher visitor ID or the other
	// variant, and later ones.
	f.visit(Control, 7, full, time.Hour)
	f.visit(Treatment, 5, full, time.Hour)
	f.visit(Control, 0, full.Add(time.Second), time.Hour)
	return full
}

// Spec 015 R12: a booking counts from the second of the exposure until 7 days
// later, once per visitor, and only for each variant's first planned
// visitors. The verdict comes 7 days and an hour after the last of those.
func TestResults_R12_CountsTheWindow(t *testing.T) {
	f := newResultsFixture(t, 40, Counts{Control: 6, Treatment: 4})
	full := f.fillWindow()
	resultAt := full.Add(7*day + time.Hour)

	early := f.results(resultAt.Add(-time.Second))
	if early.Verdict != Collecting || early.Test != nil || early.ResultAt == nil || !early.ResultAt.Equal(resultAt) {
		t.Errorf("a second early: %+v, want collecting until %s", early, resultAt)
	}
	res := f.results(resultAt)
	if res.Verdict != NoClearDifference || res.Test == nil || res.ResultAt == nil || !res.ResultAt.Equal(resultAt) {
		t.Fatalf("at %s: %+v", resultAt, res)
	}
	if got, want := res.Test.Control, (Group{Visitors: 6, Booked: 2, Rate: 2.0 / 6}); got != want {
		t.Errorf("control %+v, want %+v", got, want)
	}
	if got, want := res.Test.Treatment, (Group{Visitors: 4, Booked: 3, Rate: 0.75}); got != want {
		t.Errorf("treatment %+v, want %+v", got, want)
	}
	if want := (Counts{Control: 8, Treatment: 5}); res.Visitors != want || res.Booked != 5 {
		t.Errorf("visitors %+v, %d booked; want %+v and 5", res.Visitors, res.Booked, want)
	}
	// The split counts everyone up to the last exposure's second.
	if want := SplitPValue(Counts{Control: 7, Treatment: 5}, 40); res.SplitPValue == nil || *res.SplitPValue != *want {
		t.Errorf("split p-value %v, want %v", res.SplitPValue, *want)
	}

	// While it collects, it knows only what has happened by then: at the first
	// second, 6 of the visitors and the 1 booking of that second.
	res = f.results(start.Add(900 * time.Millisecond))
	if want := (Counts{Control: 4, Treatment: 2}); res.Visitors != want || res.Booked != 1 || res.ResultAt != nil || res.Verdict != Collecting {
		t.Errorf("in the first second: %+v, want %+v, 1 booked and no time yet", res, want)
	}
	// Before anyone has come, every number is there and nothing divides by 0.
	res = f.results(start.Add(-time.Second))
	if res.Visitors != (Counts{}) || res.Booked != 0 || res.SplitPValue != nil || res.ResultAt != nil || res.Verdict != Collecting {
		t.Errorf("without visitors: %+v", res)
	}
	if _, err := f.repo.Results(context.Background(), "t-unknown", start); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown key: %v, want ErrNotFound", err)
	}
}

// Spec 015 R12: once the verdict is there, only visitors may grow, until the
// stop.
func TestResults_R12_NeverChanges(t *testing.T) {
	f := newResultsFixture(t, 40, Counts{Control: 6, Treatment: 4})
	resultAt := f.fillWindow().Add(7*day + time.Hour)
	first := f.results(resultAt)
	if first.Test == nil {
		t.Fatalf("no verdict: %+v", first)
	}
	check := func(name string, now time.Time, visitors Counts) {
		t.Helper()
		got := f.results(now)
		if got.Visitors != visitors {
			t.Errorf("%s: visitors %+v, want %+v", name, got.Visitors, visitors)
		}
		got.Visitors, got.Experiment.StoppedAt = first.Visitors, first.Experiment.StoppedAt
		if !reflect.DeepEqual(got, first) {
			t.Errorf("%s: %+v, want %+v", name, got, first)
		}
	}
	check("a year later", resultAt.Add(365*day), Counts{Control: 8, Treatment: 5})

	// 50 more visitors of one variant who all book, and new bookings by the
	// sample. The low IDs would sort before the sample's.
	for i := range 50 {
		f.visit(Treatment, 0, resultAt.Add(time.Duration(i)*time.Second), time.Minute)
	}
	for _, visitor := range f.visitors[:10] {
		f.exec(`INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at) VALUES (gen_random_uuid(), $1, $2)`, visitor, resultAt)
	}
	check("after more visitors and bookings", resultAt.Add(day), Counts{Control: 8, Treatment: 55})

	stop := resultAt.Add(2 * day)
	if _, err := f.repo.Stop(context.Background(), f.key, stop); err != nil {
		t.Fatal(err)
	}
	f.visit(Treatment, 0, stop)                  // in the second of the stop
	f.visit(Treatment, 0, stop.Add(time.Second)) // stored by a pod with a faster clock
	check("after the stop", stop.Add(30*day), Counts{Control: 8, Treatment: 56})
}

// Spec 015 R11, R12: a stop in the second that the verdict comes keeps the
// verdict, and one a second earlier ends the experiment without any, for good.
func TestResults_R12_StopAtTheResult(t *testing.T) {
	for _, tc := range []struct {
		early time.Duration
		want  Verdict
	}{{0, NoClearDifference}, {time.Second, StoppedEarly}} {
		t.Run(fmt.Sprintf("%s early", tc.early), func(t *testing.T) {
			f := newResultsFixture(t, 40, Counts{Control: 6, Treatment: 4})
			resultAt := f.fillWindow().Add(7*day + time.Hour)
			if _, err := f.repo.Stop(context.Background(), f.key, resultAt.Add(-tc.early)); err != nil {
				t.Fatal(err)
			}
			res := f.results(resultAt.Add(365 * day))
			if res.Verdict != tc.want || (res.Test != nil) != (tc.early == 0) || (res.ResultAt != nil) != (tc.early == 0) {
				t.Errorf("%+v, want %s", res, tc.want)
			}
		})
	}
}

// Spec 015 R14: a full sample whose treatment lost 10% of its visitors has no
// verdict and no rates. Who comes after the sample doesn't change the check,
// in either direction.
func TestResults_R14_InvalidSplit(t *testing.T) {
	// add stores n visitors a second apart, from the given second on.
	add := func(f *resultsFixture, variant string, from, n int) {
		f.t.Helper()
		f.exec(`INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
			SELECT $1, gen_random_uuid(), $2, $3::timestamptz + make_interval(secs => g)
			FROM generate_series($4::int, $4::int + $5::int - 1) g`, f.id, variant, start, from, n)
	}
	const planned = 3841
	for _, tc := range []struct {
		name                   string
		control                int // arrived by the time the sample is full
		laterControl, laterTmt int
		want                   Verdict
	}{
		{"10% of treatment lost", planned * 10 / 9, 0, 2000, InvalidSplit},
		{"healthy, then only control comes", planned, 2000, 0, NoClearDifference},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResultsFixture(t, 50, Counts{Control: planned, Treatment: planned})
			add(f, Control, 0, tc.control)
			add(f, Treatment, tc.control-planned, planned) // the last one completes the sample
			full := start.Add(time.Duration(tc.control-1) * time.Second)
			add(f, Control, tc.control, tc.laterControl)
			add(f, Treatment, tc.control, tc.laterTmt)
			res := f.results(full.Add(30 * day))
			if res.Verdict != tc.want || (res.Test == nil) != (tc.want == InvalidSplit) {
				t.Errorf("%s with test %+v, want %s", res.Verdict, res.Test, tc.want)
			}
			if want := SplitPValue(Counts{Control: tc.control, Treatment: planned}, 50); res.SplitPValue == nil || *res.SplitPValue != *want {
				t.Errorf("split p-value %v, want %v", res.SplitPValue, *want)
			}
			if res.ResultAt == nil || !res.ResultAt.Equal(full.Add(7*day+time.Hour)) {
				t.Errorf("result at %v", res.ResultAt)
			}
		})
	}
}
