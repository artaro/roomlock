package consumer

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/events"
)

// ExperimentsEffect records that the booking's visitor booked, for the results
// of experiments (spec 015 R6). A booking without a visitor stores nothing.
//
// The event doesn't hold the visitor, so this looks them up in bookings.
// confirmed_at must match too, because seed -reset uses booking IDs again.
func ExperimentsEffect(ctx context.Context, tx pgx.Tx, ev Event) error {
	if ev.Type != events.TypeConfirmed {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at)
		SELECT $1, visitor_id, confirmed_at FROM bookings
		WHERE id = $2 AND confirmed_at = $3::timestamptz AND visitor_id IS NOT NULL`,
		ev.EventID, ev.BookingID, ev.OccurredAt)
	return err
}
