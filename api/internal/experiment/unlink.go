package experiment

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Unlinking cuts a visitor's ID off from what they did (spec 017 R24). The rows stay,
// because a final result counts them (spec 015 R12), under a new random ID: a version 8
// UUID, while a visitor's is version 4, so an unlinked row is never unlinked again.
const unlinkedID = `overlay(gen_random_uuid()::text PLACING '8' FROM 15 FOR 1)::uuid`

// VisitorLifetime is how long the browser keeps a visitor's ID (spec 016 R1). It is never
// renewed, so an ID first seen longer ago is in no browser.
const VisitorLifetime = 180 * 24 * time.Hour

// Unlink replaces the visitor's ID in every exposure and visitor booking with one new ID,
// and removes it from their bookings. event_id changes too, because the outbox maps it to
// a booking; an event that is delivered again finds no visitor there and adds nothing. An
// unknown ID is no error.
func (r *Repository) Unlink(ctx context.Context, visitorID string) error {
	_, err := r.db.Exec(ctx, `
		WITH new AS MATERIALIZED (SELECT `+unlinkedID+` AS id),
		e AS (UPDATE experiment_exposures SET visitor_id = new.id FROM new WHERE visitor_id = $1),
		b AS (UPDATE visitor_bookings SET visitor_id = new.id, event_id = gen_random_uuid() FROM new WHERE visitor_id = $1)
		UPDATE bookings SET visitor_id = NULL WHERE visitor_id = $1`, visitorID)
	return err
}

// UnlinkOld does the same for every ID first seen over VisitorLifetime ago, and returns
// how many there were.
func UnlinkOld(ctx context.Context, conn *pgx.Conn, now time.Time) (int64, error) {
	var unlinked int64
	before := now.Add(-VisitorLifetime)
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			CREATE TEMP TABLE old ON COMMIT DROP AS
			SELECT visitor_id, `+unlinkedID+` AS unlinked_id
			FROM (SELECT visitor_id, exposed_at AS seen FROM experiment_exposures
			      UNION ALL SELECT visitor_id, occurred_at FROM visitor_bookings) s
			WHERE substr(visitor_id::text, 15, 1) = '4'
			GROUP BY visitor_id HAVING min(seen) < $1`, before)
		if err != nil {
			return err
		}
		unlinked = tag.RowsAffected()
		for _, sql := range []string{
			`UPDATE experiment_exposures e SET visitor_id = o.unlinked_id FROM old o WHERE e.visitor_id = o.visitor_id`,
			`UPDATE visitor_bookings b SET visitor_id = o.unlinked_id, event_id = gen_random_uuid()
			 FROM old o WHERE b.visitor_id = o.visitor_id`,
			`UPDATE bookings SET visitor_id = NULL WHERE visitor_id IN (SELECT visitor_id FROM old)`,
		} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
		// A booking whose visitor has no other record, such as one that was never confirmed.
		_, err = tx.Exec(ctx, `UPDATE bookings SET visitor_id = NULL WHERE visitor_id IS NOT NULL AND created_at < $1`, before)
		return err
	})
	return unlinked, err
}
