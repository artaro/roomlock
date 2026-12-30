package experiment

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	// simulatedPercent is the treatment's share in every simulation.
	simulatedPercent = 50
	// maxSimulated limits a simulation's plan, both variants together, because
	// it runs inside the API's pod and shares its memory (section 6.5).
	maxSimulated = 100_000

	// The exposures are spread over exposureSpan and ended exposureEnd ago, so
	// every visitor's 7 days are over and the verdict is due.
	exposureSpan  = 20 * 24 * time.Hour
	exposureEnd   = 9 * 24 * time.Hour
	bookingWindow = 7 * 24 * time.Hour // as in countsSQL
)

// Simulation is an experiment with invented visitors who book at two known
// rates. Rates are in hundredths of a percent, like BaselineBps.
type Simulation struct {
	Key                           string
	BaselineBps, MinimumEffectBps int // the plan, as for a real experiment
	ControlBps, TreatmentBps      int // the true rates, which the test doesn't know
	Seed                          int64
}

// Validate checks everything that can be checked without a database. The
// errors name the flags of cmd/simulate (R16, R17).
func (s Simulation) Validate() error {
	if err := ValidateKey(s.Key); err != nil {
		return fmt.Errorf("-%w", err)
	}
	if !strings.HasPrefix(s.Key, simulatedPrefix) {
		return fmt.Errorf("-key must start with %s, which marks simulated experiments", simulatedPrefix)
	}
	for _, f := range []struct {
		flag            string
		value, min, max int
	}{
		{"-baseline-bps", s.BaselineBps, 10, 9000},
		{"-minimum-effect-bps", s.MinimumEffectBps, 10, 5000},
		{"-control-bps", s.ControlBps, 0, 10000},
		{"-treatment-bps", s.TreatmentBps, 0, 10000},
	} {
		if f.value < f.min || f.value > f.max {
			return fmt.Errorf("%s must be from %d to %d, got %d", f.flag, f.min, f.max, f.value)
		}
	}
	if s.BaselineBps+s.MinimumEffectBps > 9900 {
		return fmt.Errorf("-minimum-effect-bps must be at most 9900 together with -baseline-bps")
	}
	if plan := s.plan(); plan.Control+plan.Treatment > maxSimulated {
		return fmt.Errorf("this plan needs %d visitors, over the limit of %d: raise -minimum-effect-bps", plan.Control+plan.Treatment, maxSimulated)
	}
	return nil
}

func (s Simulation) plan() Counts {
	return Plan(simulatedPercent, s.BaselineBps, s.MinimumEffectBps)
}

// simulatedVisitor is one invented visitor. bookedAfter is the time from the
// exposure to the booking, or -1 without one.
type simulatedVisitor struct {
	id          pgtype.UUID
	variant     string
	bookedAfter time.Duration
}

// visitors invents visitors until both variants are full. Everything about
// them comes from a hash of the key, the seed and a counter, so the same
// simulation always has the same ones, and two never share one: a key can't
// contain ':'.
func (s Simulation) visitors() []simulatedVisitor {
	left := s.plan()
	all := make([]simulatedVisitor, 0, left.Control+left.Treatment)
	for i := 0; left.Control > 0 || left.Treatment > 0; i++ {
		sum := sha256.Sum256(fmt.Appendf(nil, "%s:%d:%d", s.Key, s.Seed, i))
		v := simulatedVisitor{id: pgtype.UUID{Bytes: [16]byte(sum[:16]), Valid: true}, bookedAfter: -1}
		v.id.Bytes[6] = v.id.Bytes[6]&0x0f | 0x40 // version 4
		v.id.Bytes[8] = v.id.Bytes[8]&0x3f | 0x80 // its variant

		v.variant = Assign(s.Key, simulatedPercent, v.id.String())
		rate := s.ControlBps
		if v.variant == Treatment {
			rate = s.TreatmentBps
			left.Treatment--
		} else {
			left.Control--
		}
		if int(binary.BigEndian.Uint64(sum[16:24])%10000) < rate {
			seconds := binary.BigEndian.Uint64(sum[24:]) % uint64(bookingWindow/time.Second)
			v.bookedAfter = time.Duration(seconds) * time.Second
		}
		all = append(all, v)
	}
	return all
}

// Simulate stores a valid Simulation in tx and returns its result at now, or
// ErrKeyTaken. The experiment is stopped from the start, so the site never
// shows it to anyone. The caller rolls back on an error, which leaves nothing.
func Simulate(ctx context.Context, tx pgx.Tx, s Simulation, now time.Time) (Result, error) {
	now = now.UTC().Truncate(time.Second)
	first := now.Add(-exposureEnd - exposureSpan)
	plan := s.plan()
	description := fmt.Sprintf("Simulated visitors. True booking rates %.2f%% and %.2f%%, seed %d.",
		float64(s.ControlBps)/100, float64(s.TreatmentBps)/100, s.Seed)

	rows, err := tx.Query(ctx, `
		INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
		                         planned_control, planned_treatment, started_at, stopped_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (key) DO NOTHING
		RETURNING id`,
		s.Key, description, simulatedPercent, s.BaselineBps, s.MinimumEffectBps, plan.Control, plan.Treatment, first, now)
	if err != nil {
		return Result{}, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return Result{}, err
	}
	if len(ids) == 0 {
		return Result{}, ErrKeyTaken
	}

	visitors := s.visitors()
	exposedAt := func(i int) time.Time { // in seconds: nanoseconds times i would overflow
		return first.Add(exposureSpan / time.Second * time.Duration(i) / time.Duration(len(visitors)-1) * time.Second)
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"experiment_exposures"},
		[]string{"experiment_id", "visitor_id", "variant", "exposed_at"},
		pgx.CopyFromSlice(len(visitors), func(i int) ([]any, error) {
			return []any{ids[0], visitors[i].id, visitors[i].variant, exposedAt(i)}, nil
		})); err != nil {
		return Result{}, err
	}

	i := -1
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"visitor_bookings"},
		[]string{"event_id", "visitor_id", "occurred_at"},
		pgx.CopyFromFunc(func() ([]any, error) {
			for i++; i < len(visitors); i++ {
				if v := visitors[i]; v.bookedAfter >= 0 {
					// No event exists. The visitor books once, so their ID is unique here too.
					return []any{v.id, v.id, exposedAt(i).Add(v.bookedAfter)}, nil
				}
			}
			return nil, nil
		})); err != nil {
		return Result{}, err
	}
	// Without fresh statistics, Postgres can still take the tables for empty
	// and count for minutes, here and in the results endpoint afterwards.
	if _, err := tx.Exec(ctx, `ANALYZE experiment_exposures, visitor_bookings`); err != nil {
		return Result{}, err
	}
	return resultsIn(ctx, tx, s.Key, now)
}
