package booking

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/telemetry"
)

// insertEventSQL writes one outbox row for booking $1's transition $2
// (spec 012 R2, section 6.3). It builds the payload from the same joins as
// GET /bookings/{id}, so the event and the API agree (R3). Run it last in
// the transaction that changes the booking: it locks only its own new row
// (R17), and it commits or rolls back with the change (R4).
const insertEventSQL = `
INSERT INTO outbox_events (event_type, booking_id, traceparent, payload)
SELECT $2, b.id, NULLIF($3, ''), jsonb_build_object(
    'bookingId', b.id, 'userId', b.user_id,
    'hotelId', ho.id, 'hotelName', ho.name, 'roomTypeId', rt.id, 'roomTypeName', rt.name,
    'checkIn', to_char(h.check_in, 'YYYY-MM-DD'), 'checkOut', to_char(h.check_out, 'YYYY-MM-DD'),
    'nights', h.check_out - h.check_in, 'guests', h.guests,
    'totalPrice', b.total_price::text, 'currency', 'THB', 'freeCancellation', b.free_cancellation,
    'occurredAt', to_char(
        (CASE WHEN $2 = 'booking.confirmed' THEN b.confirmed_at ELSE b.cancelled_at END) AT TIME ZONE 'UTC',
        'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
    'refundAmount', CASE WHEN $2 = 'booking.cancelled' THEN b.refund_amount::text END)
FROM bookings b
JOIN holds h       ON h.id = b.hold_id
JOIN room_types rt ON rt.id = h.room_type_id
JOIN hotels ho     ON ho.id = rt.hotel_id
WHERE b.id = $1`

// Event stages passed to Service.eventHook, which only tests set.
const (
	stageBeforeEvent = "before-event"
	stageAfterEvent  = "after-event"
)

// writeEvent inserts the outbox row for booking id's transition to
// eventType inside tx, with the traceparent of the request that ctx belongs to,
// if any (spec 014 R8). Exactly one row must be written.
func (s *Service) writeEvent(ctx context.Context, tx pgx.Tx, id int64, eventType string) error {
	if err := s.hook(ctx, tx, stageBeforeEvent); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, insertEventSQL, id, eventType, telemetry.Traceparent(ctx))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("booking %d: wrote %d %s events, want 1", id, tag.RowsAffected(), eventType)
	}
	return s.hook(ctx, tx, stageAfterEvent)
}

func (s *Service) hook(ctx context.Context, tx pgx.Tx, stage string) error {
	if s.eventHook == nil {
		return nil
	}
	return s.eventHook(ctx, tx, stage)
}

// The two event types, re-exported for readers of this package.
const (
	eventConfirmed = events.TypeConfirmed
	eventCancelled = events.TypeCancelled
)
