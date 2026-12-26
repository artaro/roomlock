package booking

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// claimPaymentsSQL leases due pending bookings: SKIP LOCKED lets two pods
// take disjoint rows, and the new next_attempt_at keeps a claimed row away
// from everyone for AttemptLease, so the provider is called with nothing
// locked (R8 a). Attempts are counted at claim time, so a crash can't make
// a booking retry forever.
const claimPaymentsSQL = `
UPDATE bookings b
SET next_attempt_at = $1::timestamptz + make_interval(secs => $3),
    payment_attempts = b.payment_attempts + 1
FROM (SELECT id FROM bookings
      WHERE status = 'pending' AND next_attempt_at <= $1
      ORDER BY next_attempt_at, id
      LIMIT $2
      FOR UPDATE SKIP LOCKED) due
WHERE b.id = due.id
RETURNING b.id, b.payment_key::text AS payment_key_text, b.total_price::text AS total_price_text,
          b.payment_method, b.payment_attempts`

// claimRefundsSQL does the same for pending refunds (R8 b).
const claimRefundsSQL = `
UPDATE bookings b
SET refund_next_attempt_at = $1::timestamptz + make_interval(secs => $3),
    refund_attempts = b.refund_attempts + 1
FROM (SELECT id FROM bookings
      WHERE refund_status = 'pending' AND refund_next_attempt_at <= $1
      ORDER BY refund_next_attempt_at, id
      LIMIT $2
      FOR UPDATE SKIP LOCKED) due
WHERE b.id = due.id
RETURNING b.id, b.payment_key::text AS payment_key_text, b.charge_ref,
          b.refund_amount::text AS refund_amount_text`

// Reconcile finishes up to batchSize due payments and batchSize due refunds
// and returns how many it claimed (R8). batchSize <= 0 means
// ReconcileBatchSize. Each claim commits before any provider call.
func (s *Service) Reconcile(ctx context.Context, now time.Time, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = ReconcileBatchSize
	}
	now = now.UTC()
	lease := AttemptLease.Seconds()

	type due struct {
		started
		attempts int
	}
	rows, err := s.db.Query(ctx, claimPaymentsSQL, now, batchSize, lease)
	if err != nil {
		return 0, err
	}
	payments, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
		var d due
		err := r.Scan(&d.id, &d.paymentKey, &d.amount, &d.method, &d.attempts)
		return d, err
	})
	if err != nil {
		return 0, err
	}
	for _, d := range payments {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		charge, chargeErr := s.charge(ctx, &d.started)
		if chargeErr != nil && d.attempts >= MaxPaymentAttempts {
			if err := s.fail(ctx, d.id, FailureProviderUnavailable); err != nil {
				return 0, err
			}
			continue
		}
		if err := s.settle(ctx, d.id, charge, chargeErr, now); err != nil {
			return 0, err
		}
	}

	rows, err = s.db.Query(ctx, claimRefundsSQL, now, batchSize, lease)
	if err != nil {
		return 0, err
	}
	refunds, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (refundJob, error) {
		var j refundJob
		err := r.Scan(&j.id, &j.paymentKey, &j.chargeRef, &j.amount)
		return j, err
	})
	if err != nil {
		return 0, err
	}
	for i := range refunds {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		_ = s.refund(ctx, &refunds[i]) // still pending on failure: retried after the lease
	}
	return len(payments) + len(refunds), nil
}

// Reconciler is what RunReconciler needs; *Service satisfies it.
type Reconciler interface {
	Reconcile(ctx context.Context, now time.Time, batchSize int) (int, error)
}

// RunReconciler drains due work once at start, then every interval, until
// ctx is cancelled (R8), like hold.RunExpiry. interval <= 0 means
// ReconcileInterval and batchSize <= 0 means ReconcileBatchSize. swept, unless
// nil, is called after each drain without an error (spec 014 R4).
func RunReconciler(ctx context.Context, r Reconciler, interval time.Duration, batchSize int, now func() time.Time, logger *slog.Logger, swept func()) {
	if interval <= 0 {
		interval = ReconcileInterval
	}
	if batchSize <= 0 {
		batchSize = ReconcileBatchSize
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for ctx.Err() == nil {
			n, err := r.Reconcile(ctx, now().UTC(), batchSize)
			if err != nil {
				if ctx.Err() == nil {
					logger.Error("reconcile bookings", "err", err)
				}
				break
			}
			if n > 0 {
				logger.Info("reconciled bookings", "count", n)
			}
			if n < batchSize {
				if swept != nil {
					swept()
				}
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
