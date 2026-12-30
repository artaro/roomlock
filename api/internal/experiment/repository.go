package experiment

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrNotFound: no experiment has this key.
	ErrNotFound = errors.New("not found")
	// ErrKeyTaken: the key was used before, maybe by a stopped experiment (R7).
	ErrKeyTaken = errors.New("experiment key already used")
	// ErrStopped: a stopped experiment records nobody (R4).
	ErrStopped = errors.New("experiment stopped")
)

// Experiment is one A/B test. Only StoppedAt ever changes, once.
type Experiment struct {
	CreateInput
	Planned   Counts
	StartedAt time.Time
	StoppedAt *time.Time // nil while it runs
}

// Simulated says whether the visitors are invented (R17).
func (e Experiment) Simulated() bool { return strings.HasPrefix(e.Key, simulatedPrefix) }

// Assignment is a visitor's variant in one experiment.
type Assignment struct {
	Key, Variant string
}

// DB is the subset of pgx used here; *pgxpool.Pool satisfies it.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// Repository stores experiments and who saw them. Times are cut to the
// second, as in bookings.
type Repository struct{ db DB }

// NewRepository returns a Repository on db.
func NewRepository(db DB) *Repository { return &Repository{db: db} }

const experimentColumns = `key, description, treatment_percent, baseline_bps, minimum_effect_bps,
	planned_control, planned_treatment, started_at, stopped_at`

func scanExperiment(row pgx.CollectableRow) (Experiment, error) {
	var e Experiment
	err := row.Scan(&e.Key, &e.Description, &e.TreatmentPercent, &e.BaselineBps, &e.MinimumEffectBps,
		&e.Planned.Control, &e.Planned.Treatment, &e.StartedAt, &e.StoppedAt)
	return e, err
}

// one runs a query that returns at most one experiment.
func (r *Repository) one(ctx context.Context, none error, sql string, args ...any) (Experiment, error) {
	rows, err := r.db.Query(ctx, sql, args...)
	if err != nil {
		return Experiment{}, err
	}
	e, err := pgx.CollectExactlyOneRow(rows, scanExperiment)
	if errors.Is(err, pgx.ErrNoRows) {
		return Experiment{}, none
	}
	return e, err
}

// Create stores a running experiment with its planned number of visitors
// (R7, R8), or returns ErrKeyTaken.
func (r *Repository) Create(ctx context.Context, in CreateInput, now time.Time) (Experiment, error) {
	plan := Plan(in.TreatmentPercent, in.BaselineBps, in.MinimumEffectBps)
	return r.one(ctx, ErrKeyTaken, `
		INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
		                         planned_control, planned_treatment, started_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (key) DO NOTHING
		RETURNING `+experimentColumns,
		in.Key, in.Description, in.TreatmentPercent, in.BaselineBps, in.MinimumEffectBps,
		plan.Control, plan.Treatment, now.UTC().Truncate(time.Second))
}

// List returns every experiment, the last created first (R9).
func (r *Repository) List(ctx context.Context) ([]Experiment, error) {
	rows, err := r.db.Query(ctx, `SELECT `+experimentColumns+` FROM experiments ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanExperiment)
}

// Stop ends an experiment for good; a second stop changes nothing (R9).
// GREATEST allows for a pod whose clock is behind the one that created it.
func (r *Repository) Stop(ctx context.Context, key string, now time.Time) (Experiment, error) {
	return r.one(ctx, ErrNotFound, `
		UPDATE experiments SET stopped_at = COALESCE(stopped_at, GREATEST($2, started_at))
		WHERE key = $1
		RETURNING `+experimentColumns, key, now.UTC().Truncate(time.Second))
}

// Assignments returns the visitor's variant in every running experiment,
// sorted by the key's bytes. It writes nothing (R3).
func (r *Repository) Assignments(ctx context.Context, visitorID string) ([]Assignment, error) {
	rows, err := r.db.Query(ctx, `
		SELECT key, treatment_percent FROM experiments
		WHERE stopped_at IS NULL ORDER BY key COLLATE "C"`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Assignment, error) {
		var a Assignment
		var percent int
		err := row.Scan(&a.Key, &percent)
		a.Variant = Assign(a.Key, percent, visitorID)
		return a, err
	})
}

// Expose records that the visitor has seen their variant. Only the first time
// counts, and a repeat is no error (R4).
func (r *Repository) Expose(ctx context.Context, key, visitorID string, now time.Time) error {
	var id int64
	var percent int
	var stopped bool
	err := r.db.QueryRow(ctx, `
		SELECT id, treatment_percent, stopped_at IS NOT NULL FROM experiments WHERE key = $1`, key).
		Scan(&id, &percent, &stopped)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if stopped {
		return ErrStopped
	}
	tag, err := r.db.Exec(ctx, `
		INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
		SELECT id, $2, $3, $4 FROM experiments WHERE id = $1 AND stopped_at IS NULL
		ON CONFLICT DO NOTHING`,
		id, visitorID, Assign(key, percent, visitorID), now.UTC().Truncate(time.Second))
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	// Either a repeat, or a stop since the first query. A stop is permanent, so
	// an experiment that still runs also ran during the INSERT: a repeat.
	if err := r.db.QueryRow(ctx, `SELECT stopped_at IS NOT NULL FROM experiments WHERE id = $1`, id).Scan(&stopped); err != nil {
		return err
	}
	if stopped {
		return ErrStopped
	}
	return nil
}
