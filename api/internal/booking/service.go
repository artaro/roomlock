package booking

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/payment"
)

// DB is the subset of pgx used here; *pgxpool.Pool satisfies it.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Service books, cancels, lists and reconciles.
type Service struct {
	db             DB
	provider       payment.Provider
	paymentTimeout time.Duration

	// SearchChanged is called with the cities whose search results a transaction
	// may have changed, once the transaction has ended (spec 013 R4). nil means
	// no search cache. Set it before the first call.
	SearchChanged func(ctx context.Context, cities []string)

	// eventHook, set only by tests, runs inside the transaction just before
	// and just after the outbox INSERT (spec 012 R4, R17). An error rolls
	// the transaction back.
	eventHook func(ctx context.Context, tx pgx.Tx, stage string) error
}

// NewService returns a Service. paymentTimeout <= 0 means PaymentTimeout;
// tests pass a few milliseconds so pm_card_timeout doesn't slow them.
func NewService(db DB, provider payment.Provider, paymentTimeout time.Duration) *Service {
	if paymentTimeout <= 0 {
		paymentTimeout = PaymentTimeout
	}
	return &Service{db: db, provider: provider, paymentTimeout: paymentTimeout}
}

// started is what transaction 1 hands to the charge.
type started struct {
	id         int64
	paymentKey string
	amount     string
	method     string
}

// Book pays for the caller's active hold (R3 to R7). Transaction 1 records
// the intent and commits; the provider is called with no transaction open;
// transaction 2 records a definitive answer. A replay of the same key
// answers from the booking's current state without charging again.
func (s *Service) Book(ctx context.Context, in BookInput, now time.Time) (BookResult, error) {
	now = now.UTC()
	var replay *BookResult
	var st *started
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// One user at a time, so a same-key retry waits here and then replays (R7).
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
			fmt.Sprintf("booking:user:%d", in.UserID)); err != nil {
			return err
		}

		// R7: replay or conflict.
		var existingID, existingHold int64
		var existingMethod string
		err := tx.QueryRow(ctx, `
			SELECT id, hold_id, payment_method FROM bookings
			WHERE user_id = $1 AND idempotency_key = $2`,
			in.UserID, in.IdempotencyKey).Scan(&existingID, &existingHold, &existingMethod)
		switch {
		case err == nil:
			if existingHold != in.HoldID || existingMethod != in.PaymentMethod {
				return ErrIdempotencyConflict
			}
			b, err := getBooking(ctx, tx, existingID, in.UserID)
			if err != nil {
				return err
			}
			replay = &BookResult{Booking: b, Outcome: outcomeOf(b.Status)}
			return nil
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}

		// R4 (a) to (c): the caller's hold, locked.
		var status string
		var expiresAt time.Time
		var total string
		var freeCancellation bool
		err = tx.QueryRow(ctx, `
			SELECT h.status, h.expires_at, h.total_price::text AS total_price_text, rt.free_cancellation
			FROM holds h JOIN room_types rt ON rt.id = h.room_type_id
			WHERE h.id = $1 AND h.user_id = $2
			FOR UPDATE OF h`, in.HoldID, in.UserID).Scan(&status, &expiresAt, &total, &freeCancellation)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if hold.Status(status) == hold.StatusBooked {
			return ErrHoldBooked
		}
		if hold.EffectiveStatus(hold.Status(status), expiresAt, now) != hold.StatusActive {
			return ErrHoldNotActive
		}

		// R4 (d): upcoming bookings.
		var upcoming int
		if err := tx.QueryRow(ctx, `
			SELECT COUNT(*)::int
			FROM bookings b JOIN holds h ON h.id = b.hold_id
			WHERE b.user_id = $1 AND b.status IN ('pending', 'confirmed') AND h.check_out > $2`,
			in.UserID, today(now)).Scan(&upcoming); err != nil {
			return err
		}
		if upcoming >= MaxUpcomingBookingsPerUser {
			return ErrTooManyBookings
		}

		created := now.Truncate(time.Second)
		st = &started{amount: total, method: in.PaymentMethod}
		if err := tx.QueryRow(ctx, `
			INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation,
			                      idempotency_key, next_attempt_at, created_at, visitor_id)
			VALUES ($1, $2, 'pending', $3, $4::numeric, $5, $6, $7, $8, $9)
			RETURNING id, payment_key::text AS payment_key_text`,
			in.UserID, in.HoldID, in.PaymentMethod, total, freeCancellation, in.IdempotencyKey,
			created.Add(PaymentGrace), created, in.VisitorID).Scan(&st.id, &st.paymentKey); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE holds SET status = 'booked' WHERE id = $1 AND status = 'active'`, in.HoldID)
		return err
	})
	if err != nil {
		return BookResult{}, err
	}
	if replay != nil {
		return *replay, nil
	}

	// No transaction is open from here until the answer is recorded (R15).
	charge, chargeErr := s.charge(ctx, st)
	if err := s.settle(ctx, st.id, charge, chargeErr, now); err != nil {
		return BookResult{}, err // R6: the booking stays pending for the reconciler
	}
	b, err := getBooking(ctx, s.db, st.id, in.UserID)
	if err != nil {
		return BookResult{}, err
	}
	out := outcomeOf(b.Status)
	if out == Replayed { // settled just now, not a replay
		out = Confirmed
	}
	return BookResult{Booking: b, Outcome: out}, nil
}

func outcomeOf(s Status) Outcome {
	switch s {
	case StatusPending:
		return Pending
	case StatusFailed:
		return Declined
	default:
		return Replayed
	}
}

// charge asks the provider, on a context detached from the client's so a
// disconnect can't abandon a charge halfway, under the payment timeout.
func (s *Service) charge(ctx context.Context, st *started) (payment.Charge, error) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.paymentTimeout)
	defer cancel()
	return s.provider.Charge(cctx, payment.ChargeRequest{
		IdempotencyKey: "booking-" + st.paymentKey,
		PaymentMethod:  st.method,
		Amount:         st.amount,
		Currency:       Currency,
	})
}

// settle records a definitive answer; an unknown one changes nothing (R6).
func (s *Service) settle(ctx context.Context, id int64, c payment.Charge, chargeErr error, now time.Time) error {
	if chargeErr != nil {
		return nil
	}
	// Detached so a client disconnect can't drop a known answer (R3). No
	// payment timeout here: waiting for row locks is not the provider's time.
	dctx := context.WithoutCancel(ctx)
	switch c.Status {
	case payment.ChargeSucceeded:
		return s.confirm(dctx, id, c.Ref, now)
	case payment.ChargeDeclined:
		return s.fail(dctx, id, c.DeclineCode)
	}
	return fmt.Errorf("booking %d: unknown charge status %q", id, c.Status)
}

// stay is a hold's stay, read while the hold row is locked.
type stay struct {
	holdID            int64
	roomTypeID        int64
	checkIn, checkOut time.Time
}

func (s stay) nights() int { return int(s.checkOut.Sub(s.checkIn).Hours() / 24) }

// lockHoldOf locks the hold of booking id and returns its stay. hold_id
// never changes, so reading it before the lock is safe.
func lockHoldOf(ctx context.Context, tx pgx.Tx, id int64) (stay, error) {
	var st stay
	err := tx.QueryRow(ctx, `
		SELECT h.id, h.room_type_id, h.check_in, h.check_out
		FROM holds h
		WHERE h.id = (SELECT hold_id FROM bookings WHERE id = $1)
		FOR UPDATE`, id).Scan(&st.holdID, &st.roomTypeID, &st.checkIn, &st.checkOut)
	return st, err
}

// moveNights locks the stay's inventory rows in (room_type_id, night) order
// and applies set (an UPDATE ... SET clause) to every night. It returns each
// night's free rooms after the update.
func moveNights(ctx context.Context, tx pgx.Tx, st stay, set string) ([]int, error) {
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM inventory
		WHERE room_type_id = $1 AND night >= $2 AND night < $3
		ORDER BY room_type_id ASC, night ASC
		FOR UPDATE`, st.roomTypeID, st.checkIn, st.checkOut); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `UPDATE inventory SET `+set+`
		WHERE room_type_id = $1 AND night >= $2 AND night < $3
		RETURNING total - held - booked AS free`, st.roomTypeID, st.checkIn, st.checkOut)
	if err != nil {
		return nil, err
	}
	free, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return nil, err
	}
	if len(free) != st.nights() {
		return nil, fmt.Errorf("updated %d inventory rows, want %d", len(free), st.nights())
	}
	return free, nil
}

// confirm moves a pending booking to confirmed and its room from held to
// booked on every night (R3 c). A booking that is no longer pending is left
// alone, so the request path and reconcilers finish it exactly once.
func (s *Service) confirm(ctx context.Context, id int64, chargeRef string, now time.Time) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		st, err := lockHoldOf(ctx, tx, id)
		if err != nil {
			return err
		}
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM bookings WHERE id = $1 FOR UPDATE`, id).Scan(&status); err != nil {
			return err
		}
		if Status(status) != StatusPending {
			return nil
		}
		// Held or booked, the room is taken, so search doesn't change (spec 013 R6).
		if _, err := moveNights(ctx, tx, st, "held = held - 1, booked = booked + 1"); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE bookings SET status = 'confirmed', charge_ref = $2, confirmed_at = $3, next_attempt_at = NULL
			WHERE id = $1 AND status = 'pending'`, id, chargeRef, now.UTC().Truncate(time.Second))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		// Spec 012 R2: the event commits with the confirmation, last (R17).
		return s.writeEvent(ctx, tx, id, eventConfirmed)
	})
}

// fail moves a pending booking to failed and puts its hold back to active,
// the compensating step for a declined card (R5) or a given-up payment (R8).
// Inventory is untouched: the room stays held until the hold expires.
func (s *Service) fail(ctx context.Context, id int64, reason string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		st, err := lockHoldOf(ctx, tx, id)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE bookings SET status = 'failed', failure_reason = $2, next_attempt_at = NULL
			WHERE id = $1 AND status = 'pending'`, id, reason)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE holds SET status = 'active' WHERE id = $1 AND status = 'booked'`, st.holdID)
		return err
	})
}

func today(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
