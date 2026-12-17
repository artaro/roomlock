package booking

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// querier is what both a pool and a transaction offer.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// bookingColumns is the shared projection (section 6.7). Numbers cast to
// text get new names (P1).
const bookingColumns = `
SELECT b.id, b.hold_id, rt.hotel_id, ho.name AS hotel_name, h.room_type_id, rt.name AS room_type_name,
       h.check_in, h.check_out, (h.check_out - h.check_in)::int AS nights, h.guests,
       b.total_price::text AS total_price_text, b.status, b.free_cancellation, b.failure_reason,
       b.created_at, b.confirmed_at, b.cancelled_at,
       b.refund_amount::text AS refund_amount_text, b.refund_status
FROM bookings b
JOIN holds h       ON h.id = b.hold_id
JOIN room_types rt ON rt.id = h.room_type_id
JOIN hotels ho     ON ho.id = rt.hotel_id`

func scanBooking(row pgx.Row) (Booking, error) {
	var b Booking
	var status string
	var refundAmount, refundStatus *string
	err := row.Scan(&b.ID, &b.HoldID, &b.HotelID, &b.HotelName, &b.RoomTypeID, &b.RoomTypeName,
		&b.CheckIn, &b.CheckOut, &b.Nights, &b.Guests,
		&b.TotalPrice, &status, &b.FreeCancellation, &b.FailureReason,
		&b.CreatedAt, &b.ConfirmedAt, &b.CancelledAt, &refundAmount, &refundStatus)
	if err != nil {
		return Booking{}, err
	}
	b.Status = Status(status)
	b.CreatedAt = b.CreatedAt.UTC()
	b.ConfirmedAt, b.CancelledAt = utc(b.ConfirmedAt), utc(b.CancelledAt)
	if refundAmount != nil && refundStatus != nil {
		b.Refund = &Refund{Amount: *refundAmount, Status: *refundStatus}
	}
	return b, nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func getBooking(ctx context.Context, q querier, id, userID int64) (Booking, error) {
	b, err := scanBooking(q.QueryRow(ctx, bookingColumns+` WHERE b.id = $1 AND b.user_id = $2`, id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Booking{}, ErrNotFound
	}
	return b, err
}

// Get returns the caller's own booking in any status, or ErrNotFound for an
// unknown ID or someone else's, admins included (R13).
func (s *Service) Get(ctx context.Context, id, userID int64) (Booking, error) {
	return getBooking(ctx, s.db, id, userID)
}

// List returns the caller's newest MyTripsLimit bookings that are pending,
// confirmed or cancelled, never nil (R13).
func (s *Service) List(ctx context.Context, userID int64) ([]Booking, error) {
	rows, err := s.db.Query(ctx, bookingColumns+`
		WHERE b.user_id = $1 AND b.status <> 'failed'
		ORDER BY b.created_at DESC, b.id DESC
		LIMIT $2`, userID, MyTripsLimit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Booking, error) { return scanBooking(r) })
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []Booking{}
	}
	return out, nil
}
