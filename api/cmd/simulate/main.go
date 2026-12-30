// Command simulate stores an experiment with invented visitors who book at
// two known rates, and prints its result (spec 015 R16). It shows whether the
// method finds a known difference, and says nothing about real visitors:
//
//	DATABASE_URL=... go run ./cmd/simulate -key sim-price-display -treatment-bps 1200
//
// On staging it runs inside the API pod, which already has DATABASE_URL:
//
//	sudo k3s kubectl -n roomlock-staging exec deploy/api -- /simulate -key sim-price-display
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/artaro/roomlock/api/internal/db"
	"github.com/artaro/roomlock/api/internal/experiment"
	"github.com/artaro/roomlock/api/internal/httpapi"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Getenv("DATABASE_URL"), os.Stdout, os.Stderr))
}

// run returns the exit status.
func run(ctx context.Context, args []string, databaseURL string, stdout, stderr io.Writer) int {
	if err := simulate(ctx, args, databaseURL, stdout, stderr); err != nil {
		slog.New(slog.NewTextHandler(stderr, nil)).Error("simulate failed", "err", err)
		return 1
	}
	return 0
}

// simulate checks the flags before it touches the database, and stores
// everything in one transaction, so an error leaves nothing.
func simulate(ctx context.Context, args []string, databaseURL string, out, usage io.Writer) error {
	var s experiment.Simulation
	fs := flag.NewFlagSet("simulate", flag.ContinueOnError)
	fs.SetOutput(usage)
	fs.StringVar(&s.Key, "key", "", "key of the new experiment, starting with sim- (required)")
	fs.IntVar(&s.BaselineBps, "baseline-bps", 1000, "expected booking rate, in hundredths of a percent")
	fs.IntVar(&s.MinimumEffectBps, "minimum-effect-bps", 200, "smallest rise worth finding, in the same unit")
	fs.IntVar(&s.ControlBps, "control-bps", 1000, "true booking rate of the control, 0 to 10000")
	fs.IntVar(&s.TreatmentBps, "treatment-bps", 1200, "true booking rate of the treatment, 0 to 10000")
	fs.Int64Var(&s.Seed, "seed", 1, "another seed invents other visitors")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q: use only flags", fs.Args())
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	var res experiment.Result
	err = db.InTx(ctx, pool, func(tx pgx.Tx) (err error) {
		res, err = experiment.Simulate(ctx, tx, s, time.Now())
		return err
	})
	if errors.Is(err, experiment.ErrKeyTaken) {
		return fmt.Errorf("the key %s was already used: choose a new one", s.Key)
	}
	if err != nil {
		return err
	}
	return httpapi.PrintExperimentResult(out, res)
}
