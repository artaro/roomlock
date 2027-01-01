// Command daily is the nightly job of staging and production (spec 017). It adds the
// nights that are missing from the inventory, and never changes an existing one (R4). It
// unlinks the visitor IDs that were first seen over 180 days ago (R24), and drops the
// databases that a restore replaced over 7 days ago (R15):
//
//	DATABASE_URL=... go run ./cmd/daily
//
// Running it twice, or after days without a run, is safe. When one step fails, the others
// still run, and the command fails.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/internal/experiment"
)

// daysAhead is the last night that /daily adds, counted from today.
const daysAhead = 90

// replacedKept is how long a database stays after deploy/restore-cluster.sh replaced it. The
// script names it by the time of that: roomlock_before_20261230t020713z.
const (
	replacedKept   = 7 * 24 * time.Hour
	replacedPrefix = "roomlock_before_"
	replacedLayout = replacedPrefix + "20060102t150405z"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(context.Background(), os.Getenv("DATABASE_URL"), time.Now(), logger); err != nil {
		logger.Error("daily failed", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, databaseURL string, now time.Time, logger *slog.Logger) error {
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()

	var failed []error
	for _, step := range []struct {
		name string
		do   func(context.Context, *pgx.Conn, time.Time) (int64, error)
	}{
		{"add missing nights", addMissingNights},
		{"unlink old visitors", unlinkOldVisitors},
		{"drop replaced databases", dropReplacedDatabases},
	} {
		start := time.Now()
		n, err := step.do(ctx, conn, now)
		if err != nil {
			logger.Error(step.name, "err", err)
			failed = append(failed, fmt.Errorf("%s: %w", step.name, err))
			continue
		}
		logger.Info(step.name, "count", n, "took", time.Since(start).Round(time.Millisecond))
	}
	if len(failed) > 0 {
		return errors.Join(failed...)
	}

	// Last, so the row's time means that everything above worked.
	tag, err := conn.Exec(ctx, `UPDATE job_runs SET last_success_at = $1 WHERE job = 'daily'`, now)
	if err != nil {
		return fmt.Errorf("record the run: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("record the run: job_runs has no row for daily")
	}
	return nil
}

// addMissingNights adds every missing night from today (UTC) to daysAhead days later. A
// new night has its room type's latest total and the seed's price: 20% more on Fridays
// and Saturdays. The seed itself can't add them, because its room counts depend on -days.
func addMissingNights(ctx context.Context, conn *pgx.Conn, now time.Time) (int64, error) {
	tag, err := conn.Exec(ctx, `
		INSERT INTO inventory (room_type_id, night, total, held, booked, price)
		SELECT rt.id, d.night, t.total, 0, 0,
		       round(rt.base_price * CASE WHEN extract(isodow FROM d.night) IN (5, 6) THEN 1.2 ELSE 1 END, 2)
		FROM room_types rt
		CROSS JOIN LATERAL (SELECT total FROM inventory i
		                    WHERE i.room_type_id = rt.id ORDER BY night DESC LIMIT 1) t
		CROSS JOIN (SELECT ($1::timestamptz AT TIME ZONE 'UTC')::date + g AS night
		            FROM generate_series(0, $2::int) g) d
		ON CONFLICT (room_type_id, night) DO NOTHING`, now, daysAhead)
	return tag.RowsAffected(), err
}

func unlinkOldVisitors(ctx context.Context, conn *pgx.Conn, now time.Time) (int64, error) {
	return experiment.UnlinkOld(ctx, conn, now)
}

// dropReplacedDatabases drops what a restore replaced over replacedKept ago. A database
// whose name isn't exactly the script's stays.
func dropReplacedDatabases(ctx context.Context, conn *pgx.Conn, now time.Time) (int64, error) {
	rows, _ := conn.Query(ctx, `SELECT datname FROM pg_database WHERE starts_with(datname, $1) ORDER BY datname`, replacedPrefix)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	var dropped int64
	var failed []error
	for _, name := range names {
		replacedAt, err := time.Parse(replacedLayout, name)
		if err != nil || now.Sub(replacedAt) <= replacedKept {
			continue
		}
		if _, err := conn.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
			failed = append(failed, err)
			continue
		}
		dropped++
	}
	return dropped, errors.Join(failed...)
}
