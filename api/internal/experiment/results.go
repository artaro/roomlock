package experiment

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The verdicts of an experiment without a complete sample (R11).
const (
	Collecting   Verdict = "collecting"
	StoppedEarly Verdict = "stopped_early" // for good
)

// resultDelay is how long after the sample's last exposure the verdict comes:
// the 7 days in which a visitor's booking counts, as in countsSQL, and an hour
// for late events (R12).
const resultDelay = 7*24*time.Hour + time.Hour

// Result is what an experiment says now. Until the verdict of a complete
// sample, nothing in it tells how many visitors of one variant booked (R11).
type Result struct {
	Experiment  Experiment
	Verdict     Verdict
	Visitors    Counts     // everyone exposed, also after the sample was complete
	Booked      int        // in the sample, both variants together
	ResultAt    *time.Time // when the verdict comes; nil while that isn't known, or if it never will
	SplitPValue *float64   // nil without visitors
	Test        *Test      // nil without rates to show
}

// countsSQL counts each variant's visitors as of $2, or of the stop if that
// was earlier (section 6.4). The sample is each variant's first planned
// visitors, and sample_full_at is NULL until both have them. arrival decides within
// a second, because a visitor's ID changes when they withdraw (spec 017 R24).
const countsSQL = `
WITH e AS (
    SELECT id, planned_control, planned_treatment, LEAST($2::timestamptz, stopped_at) AS as_of
    FROM experiments WHERE id = $1
), ranked AS (
    SELECT x.variant, x.visitor_id, x.exposed_at,
           row_number() OVER (PARTITION BY x.variant ORDER BY x.exposed_at, x.arrival) AS n
    FROM e JOIN experiment_exposures x ON x.experiment_id = e.id AND x.exposed_at <= e.as_of
), sample AS (
    SELECT r.* FROM ranked r, e
    WHERE r.n <= CASE r.variant WHEN 'control' THEN e.planned_control ELSE e.planned_treatment END
), complete AS (
    SELECT CASE WHEN count(*) = (SELECT planned_control + planned_treatment FROM e)
                THEN max(exposed_at) END AS sample_full_at
    FROM sample
)
SELECT v.variant,
       (SELECT count(*) FROM ranked r WHERE r.variant = v.variant) AS visitors,
       (SELECT count(*) FROM ranked r, complete c
        WHERE r.variant = v.variant
          AND (c.sample_full_at IS NULL OR r.exposed_at <= c.sample_full_at)) AS split_visitors,
       (SELECT count(*) FROM sample s WHERE s.variant = v.variant) AS sample_visitors,
       (SELECT count(*) FROM sample s, e WHERE s.variant = v.variant AND EXISTS (
            SELECT FROM visitor_bookings b
            WHERE b.visitor_id = s.visitor_id AND b.occurred_at >= s.exposed_at
              AND b.occurred_at < s.exposed_at + interval '7 days'
              AND b.occurred_at <= e.as_of)) AS booked,
       (SELECT sample_full_at FROM complete) AS sample_full_at
FROM (VALUES ('control'), ('treatment')) AS v (variant)
ORDER BY v.variant`

// Results returns the experiment's result at now, or ErrNotFound (R11 to R14).
func (r *Repository) Results(ctx context.Context, key string, now time.Time) (Result, error) {
	var res Result
	// One snapshot, so that a stop between the two queries can't mix two answers.
	err := pgx.BeginTxFunc(ctx, r.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
		res, err = resultsIn(ctx, tx, key, now)
		return err
	})
	return res, err
}

// resultsIn is Results inside the caller's transaction.
func resultsIn(ctx context.Context, tx pgx.Tx, key string, now time.Time) (Result, error) {
	var e Experiment
	var arrived, sample, booked Counts
	var res Result
	var fullAt *time.Time
	var id int64
	err := tx.QueryRow(ctx, `SELECT id, `+experimentColumns+` FROM experiments WHERE key = $1`, key).
		Scan(&id, &e.Key, &e.Description, &e.TreatmentPercent, &e.BaselineBps, &e.MinimumEffectBps,
			&e.Planned.Control, &e.Planned.Treatment, &e.StartedAt, &e.StoppedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, err
	}
	rows, err := tx.Query(ctx, countsSQL, id, now)
	if err != nil {
		return Result{}, err
	}
	var variant string
	var v, a, s, b int
	_, err = pgx.ForEachRow(rows, []any{&variant, &v, &a, &s, &b, &fullAt}, func() error {
		if variant == Treatment {
			res.Visitors.Treatment, arrived.Treatment, sample.Treatment, booked.Treatment = v, a, s, b
		} else {
			res.Visitors.Control, arrived.Control, sample.Control, booked.Control = v, a, s, b
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}

	res.Experiment = e
	res.Booked = booked.Control + booked.Treatment
	res.SplitPValue = SplitPValue(arrived, e.TreatmentPercent)
	asOf := now
	if e.StoppedAt != nil && e.StoppedAt.Before(now) {
		asOf = *e.StoppedAt
	}
	if fullAt != nil {
		at := fullAt.Add(resultDelay)
		res.ResultAt = &at
	}
	switch {
	case res.ResultAt != nil && !asOf.Before(*res.ResultAt):
		res.Verdict, res.Test = Judge(e.TreatmentPercent, arrived, sample, booked)
	case e.StoppedAt != nil:
		res.Verdict, res.ResultAt = StoppedEarly, nil
	default:
		res.Verdict = Collecting
	}
	return res, nil
}
