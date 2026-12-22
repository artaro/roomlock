package booking

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/internal/db"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/payment"
)

// refundJob is a refund to send after the cancel commits.
type refundJob struct {
	id         int64
	paymentKey string
	chargeRef  string
	amount     string
}

// Cancel cancels the caller's confirmed booking before check-in day (R12).
// The room goes back on sale in the same transaction; the refund, owed only
// with free cancellation, is sent after it commits and retried by the
// reconciler until it succeeds. Cancelling a cancelled booking returns it.
func (s *Service) Cancel(ctx context.Context, id, userID int64, now time.Time) (Booking, error) {
	now = now.UTC()
	var job *refundJob
	var changed []string
	err := db.InTx(ctx, s.db, func(tx pgx.Tx) error {
		var owned bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bookings WHERE id = $1 AND user_id = $2)`,
			id, userID).Scan(&owned); err != nil {
			return err
		}
		if !owned {
			return ErrNotFound
		}
		st, err := lockHoldOf(ctx, tx, id)
		if err != nil {
			return err
		}
		var status, paymentKey string
		var chargeRef *string
		if err := tx.QueryRow(ctx, `
			SELECT status, payment_key::text AS payment_key_text, charge_ref
			FROM bookings WHERE id = $1 FOR UPDATE`, id).Scan(&status, &paymentKey, &chargeRef); err != nil {
			return err
		}
		switch Status(status) {
		case StatusCancelled:
			return nil
		case StatusPending, StatusFailed:
			return ErrNotCancellable
		}
		if !today(now).Before(st.checkIn) {
			return ErrCancellationClosed
		}
		free, err := moveNights(ctx, tx, st, "booked = booked - 1")
		if err != nil {
			return err
		}
		at := now.Truncate(time.Second)
		var refundAmount *string
		if err := tx.QueryRow(ctx, `
			UPDATE bookings SET status = 'cancelled', cancelled_at = $2,
			       refund_amount          = CASE WHEN free_cancellation AND total_price > 0 THEN total_price END,
			       refund_status          = CASE WHEN free_cancellation AND total_price > 0 THEN 'pending' END,
			       refund_next_attempt_at = CASE WHEN free_cancellation AND total_price > 0 THEN $3::timestamptz END
			WHERE id = $1 AND status = 'confirmed'
			RETURNING refund_amount::text AS refund_amount_text`,
			id, at, at.Add(PaymentGrace)).Scan(&refundAmount); err != nil {
			return err
		}
		if refundAmount != nil {
			job = &refundJob{id: id, paymentKey: paymentKey, chargeRef: *chargeRef, amount: *refundAmount}
		}
		cities, err := hold.CitiesChanged(ctx, tx, st.roomTypeID, free)
		if err != nil {
			return err
		}
		// Spec 012 R2: the event commits with the cancellation, last (R17).
		if err := s.writeEvent(ctx, tx, id, eventCancelled); err != nil {
			return err
		}
		changed = cities
		return nil
	})
	// Before the refund, which can take seconds, and even on an error: COMMIT
	// may have worked (spec 013 R4).
	if s.SearchChanged != nil && len(changed) > 0 {
		s.SearchChanged(ctx, changed)
	}
	if err != nil {
		return Booking{}, err
	}
	if job != nil {
		// A failed refund stays pending for the reconciler; the cancel stands.
		_ = s.refund(ctx, job)
	}
	return getBooking(ctx, s.db, id, userID)
}

// refund sends one refund and records it once it succeeded (R8 b, R12).
func (s *Service) refund(ctx context.Context, job *refundJob) error {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.paymentTimeout)
	defer cancel()
	r, err := s.provider.Refund(rctx, payment.RefundRequest{
		IdempotencyKey: "refund-" + job.paymentKey,
		ChargeRef:      job.chargeRef,
		Amount:         job.amount,
	})
	if err != nil {
		return err
	}
	_, err = s.db.Exec(context.WithoutCancel(ctx), `
		UPDATE bookings SET refund_status = 'succeeded', refund_ref = $2, refund_next_attempt_at = NULL
		WHERE id = $1 AND refund_status = 'pending'`, job.id, r.Ref)
	return err
}
