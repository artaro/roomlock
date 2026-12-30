package booking

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/payment"
)

// failsIn runs sql in a savepoint and returns its SQLSTATE ("" on success).
func failsIn(t *testing.T, tx pgx.Tx, sql string, args ...any) string {
	t.Helper()
	ctx := context.Background()
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sp.Rollback(ctx) }()
	_, err = sp.Exec(ctx, sql, args...)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return ""
}

// Spec 010 R1: the bookings table refuses impossible rows, allows one live
// booking per hold, and the down migration refuses to run over booked holds.
func TestMigration_R1_BookingsSchemaAndConstraints(t *testing.T) {
	pool := exclusivePool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID, hotelID, holdID int64
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('r1@bookings.test', 'x') RETURNING id`).Scan(&userID))
	must(tx.QueryRow(ctx, `INSERT INTO hotels (name, city, stars) VALUES ('R1', 'TestCity-R1-bookings', 3) RETURNING id`).Scan(&hotelID))
	must(tx.QueryRow(ctx, `
		WITH rt AS (INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, 'R1', 2, 100) RETURNING id)
		INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
		SELECT $2, id, '2031-03-01', '2031-03-03', 2, 300, 'booked', 'h1', now(), now() + interval '10 minutes' FROM rt
		RETURNING id`, hotelID, userID).Scan(&holdID))
	if got := failsIn(t, tx, `UPDATE holds SET status = 'released' WHERE id = $1`, holdID); got != "" {
		t.Errorf("hold status 'released' refused: %s", got)
	}
	if got := failsIn(t, tx, `UPDATE holds SET status = 'confirmed' WHERE id = $1`, holdID); got != "23514" {
		t.Errorf("hold status 'confirmed': code %q, want 23514", got)
	}

	const ins = `INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation,
		idempotency_key, next_attempt_at, charge_ref, failure_reason, created_at, confirmed_at, cancelled_at,
		refund_amount, refund_status, refund_next_attempt_at, refund_ref)
		VALUES ($1, $2, $3, $4, $5, true, $6, $7, $8, $9, now(), $10, $11, $12, $13, $14, $15)`
	now := time.Now()
	type row struct {
		status, method, total, key string
		next                       *time.Time
		chargeRef, failure         *string
		confirmed, cancelled       *time.Time
		refundAmount, refundStatus *string
		refundNext                 *time.Time
		refundRef                  *string
	}
	s := func(v string) *string { return &v }
	tp := func(v time.Time) *time.Time { return &v }
	args := func(r row) []any {
		return []any{userID, holdID, r.status, r.method, r.total, r.key, r.next, r.chargeRef, r.failure,
			r.confirmed, r.cancelled, r.refundAmount, r.refundStatus, r.refundNext, r.refundRef}
	}
	pending := func() row {
		return row{status: "pending", method: "pm_card_ok", total: "300.00", key: "k", next: tp(now)}
	}
	confirmed := func() row {
		return row{status: "confirmed", method: "pm_card_ok", total: "300.00", key: "k", chargeRef: s("ch_fake_1"), confirmed: tp(now)}
	}
	cancelled := func() row {
		r := confirmed()
		r.status, r.cancelled = "cancelled", tp(now)
		return r
	}
	const check = "23514"
	for _, tc := range []struct {
		name string
		r    row
	}{
		{"pending without next_attempt_at", func() row { r := pending(); r.next = nil; return r }()},
		{"pending with only charge_ref", func() row { r := pending(); r.chargeRef = s("ch"); return r }()},
		{"pending with only confirmed_at", func() row { r := pending(); r.confirmed = tp(now); return r }()},
		{"confirmed without charge_ref", func() row { r := confirmed(); r.chargeRef = nil; return r }()},
		{"confirmed with next_attempt_at", func() row { r := confirmed(); r.next = tp(now); return r }()},
		{"failed without reason", row{status: "failed", method: "pm_card_ok", total: "300.00", key: "k"}},
		{"unknown failure reason", row{status: "failed", method: "pm_card_ok", total: "300.00", key: "k", failure: s("nope")}},
		{"cancelled without cancelled_at", func() row { r := cancelled(); r.cancelled = nil; return r }()},
		{"refund on a confirmed booking", func() row {
			r := confirmed()
			r.refundAmount, r.refundStatus, r.refundNext = s("300.00"), s("pending"), tp(now)
			return r
		}()},
		{"refund amount without status", func() row { r := cancelled(); r.refundAmount = s("300.00"); return r }()},
		{"refund above total", func() row {
			r := cancelled()
			r.refundAmount, r.refundStatus, r.refundNext = s("300.01"), s("pending"), tp(now)
			return r
		}()},
		{"pending refund without next attempt", func() row {
			r := cancelled()
			r.refundAmount, r.refundStatus = s("300.00"), s("pending")
			return r
		}()},
		{"succeeded refund without ref", func() row {
			r := cancelled()
			r.refundAmount, r.refundStatus = s("300.00"), s("succeeded")
			return r
		}()},
		{"zero refund", func() row {
			r := cancelled()
			r.refundAmount, r.refundStatus, r.refundRef = s("0.00"), s("succeeded"), s("re")
			return r
		}()},
		{"bad payment method", func() row { r := pending(); r.method = "card"; return r }()},
		{"empty key", func() row { r := pending(); r.key = ""; return r }()},
	} {
		if got := failsIn(t, tx, ins, args(tc.r)...); got != check {
			t.Errorf("%s: code %q, want %q", tc.name, got, check)
		}
	}
	for name, r := range map[string]row{
		"pending": pending(),
		"refunded": func() row {
			r := cancelled()
			r.refundAmount, r.refundStatus, r.refundRef = s("300.00"), s("succeeded"), s("re")
			return r
		}(),
	} {
		if got := failsIn(t, tx, ins, args(r)...); got != "" {
			t.Errorf("valid %s row refused: %s", name, got)
		}
	}

	// One live booking per hold; a failed one frees the hold.
	failed := row{status: "failed", method: "pm_card_ok", total: "300.00", key: "f1", failure: s("card_declined")}
	must(func() error { _, err := tx.Exec(ctx, ins, args(failed)...); return err }())
	failed.key = "f2"
	must(func() error { _, err := tx.Exec(ctx, ins, args(failed)...); return err }())
	live := pending()
	live.key = "live"
	must(func() error { _, err := tx.Exec(ctx, ins, args(live)...); return err }())
	second := pending()
	second.key = "live-2"
	if got := failsIn(t, tx, ins, args(second)...); got != "23505" {
		t.Errorf("second live booking for one hold: code %q, want 23505", got)
	}
	if got := failsIn(t, tx, ins, args(func() row { r := failed; r.key = "live"; return r }())...); got != "23505" {
		t.Errorf("reused (user_id, idempotency_key): code %q, want 23505", got)
	}
	var keys int
	must(tx.QueryRow(ctx, `SELECT COUNT(DISTINCT payment_key)::int FROM bookings WHERE hold_id = $1`, holdID).Scan(&keys))
	if keys != 3 {
		t.Errorf("payment_key: %d distinct over 3 bookings", keys)
	}
	if got := failsIn(t, tx, `DELETE FROM users WHERE id = $1`, userID); got != "23503" {
		t.Errorf("deleting a user with bookings: code %q, want 23503", got)
	}

	// The down migration stops while a hold is booked. Spec 012's tables
	// reference bookings and spec 015's change them, so 000008 and 000006 go
	// down first, as migrate would.
	down8, err := os.ReadFile("../../migrations/000008_experiments.down.sql")
	must(err)
	down6, err := os.ReadFile("../../migrations/000006_events.down.sql")
	must(err)
	down, err := os.ReadFile("../../migrations/000005_bookings.down.sql")
	must(err)
	if got := failsIn(t, tx, string(down8)+string(down6)+string(down)); got != check {
		t.Errorf("down migration over a booked hold: code %q, want %q", got, check)
	}
	// Deleting the hotel cascades through holds to bookings.
	must(func() error { _, err := tx.Exec(ctx, `DELETE FROM hotels WHERE id = $1`, hotelID); return err }())
	var left int
	must(tx.QueryRow(ctx, `SELECT COUNT(*)::int FROM bookings WHERE user_id = $1`, userID).Scan(&left))
	if left != 0 {
		t.Errorf("%d bookings left after deleting their hotel", left)
	}
}

// Spec 010 R2: holdId then paymentMethod, with their boundaries.
func TestBookingValidation_R2_Validators(t *testing.T) {
	i := func(v int64) *int64 { return &v }
	s := func(v string) *string { return &v }
	for _, tc := range []struct {
		name   string
		holdID *int64
		method *string
		field  string
	}{
		{"missing holdId and method", nil, nil, "holdId"},
		{"holdId 0", i(0), s("pm_card_ok"), "holdId"},
		{"holdId -1", i(-1), s("pm_card_ok"), "holdId"},
		{"missing method", i(1), nil, "paymentMethod"},
		{"empty method", i(1), s(""), "paymentMethod"},
		{"upper case", i(1), s("PM_CARD_OK"), "paymentMethod"},
		{"no prefix", i(1), s("card"), "paymentMethod"},
		{"prefix only", i(1), s("pm_"), "paymentMethod"},
		{"hyphen", i(1), s("pm_card-ok"), "paymentMethod"},
		{"65 characters after pm_", i(1), s("pm_" + strings.Repeat("a", 65)), "paymentMethod"},
		{"space", i(1), s("pm_card ok"), "paymentMethod"},
		{"ok", i(1), s("pm_card_ok"), ""},
		{"one character", i(1), s("pm_a"), ""},
		{"64 characters after pm_", i(9223372036854775807), s("pm_" + strings.Repeat("a", 64)), ""},
	} {
		in, err := ValidateBookInput(tc.holdID, tc.method)
		var ve *ValidationError
		switch {
		case tc.field == "" && err != nil:
			t.Errorf("%s: unexpected error %v", tc.name, err)
		case tc.field == "" && (in.HoldID != *tc.holdID || in.PaymentMethod != *tc.method):
			t.Errorf("%s: got %+v", tc.name, in)
		case tc.field != "" && (!errors.As(err, &ve) || ve.Field != tc.field):
			t.Errorf("%s: error %v, want field %s", tc.name, err, tc.field)
		}
	}
}

// Spec 010 R3: a paid booking is confirmed, charged once for the hold's
// total, and its room moves from held to booked. The charge runs only after
// transaction 1 has committed.
func TestBook_R3_ConfirmsMovesInventoryAndCharges(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(2, day(0), day(3), "1234.50", true)
	u := f.user()
	h := f.hold(u, rt, time.Now())

	var seen struct{ booking, hold string }
	f.svc.provider = stubProvider{Provider: f.fake, charge: func(ctx context.Context, req payment.ChargeRequest) (payment.Charge, error) {
		// Another connection sees transaction 1's commit.
		f.must(f.pool.QueryRow(ctx, `
			SELECT b.status, h.status FROM bookings b JOIN holds h ON h.id = b.hold_id
			WHERE 'booking-' || b.payment_key = $1`, req.IdempotencyKey).Scan(&seen.booking, &seen.hold))
		return f.fake.Charge(ctx, req)
	}}
	before := time.Now().UTC().Truncate(time.Second)
	res := f.book(u, h.ID, "pm_card_ok", time.Now())
	if seen.booking != "pending" || seen.hold != "booked" {
		t.Errorf("during the charge: booking %q, hold %q; want pending, booked", seen.booking, seen.hold)
	}
	b := res.Booking
	if res.Outcome != Confirmed || b.Status != StatusConfirmed || b.ConfirmedAt == nil || b.ConfirmedAt.Before(before) {
		t.Fatalf("Book = %+v", res)
	}
	if b.TotalPrice != h.TotalPrice || b.TotalPrice != "3703.50" || b.HoldID != h.ID || b.HotelID != f.hotel ||
		b.RoomTypeID != rt || b.HotelName != "Booking Test Hotel" || b.RoomTypeName != "Test room" ||
		!b.CheckIn.Equal(day(0)) || !b.CheckOut.Equal(day(3)) || b.Nights != 3 || b.Guests != 2 ||
		!b.FreeCancellation || b.FailureReason != nil || b.CancelledAt != nil || b.Refund != nil {
		t.Errorf("booking = %+v", b)
	}
	f.expectNights(rt, 0, 1)
	if got := f.holdStatus(h.ID); got != hold.StatusBooked {
		t.Errorf("hold status %s, want booked", got)
	}
	var amount, currency, method, status string
	f.must(f.pool.QueryRow(ctx, `
		SELECT c.amount::text, c.currency, c.payment_method, c.status
		FROM fake_provider_charges c JOIN bookings b ON c.idempotency_key = 'booking-' || b.payment_key
		WHERE b.id = $1`, b.ID).Scan(&amount, &currency, &method, &status))
	if amount != "3703.50" || currency != "THB" || method != "pm_card_ok" || status != "succeeded" || f.charges(b.ID) != 1 {
		t.Errorf("charge: %s %s %s %s, %d rows", amount, currency, method, status, f.charges(b.ID))
	}
	var nextAttempt *time.Time
	var chargeRef *string
	f.must(f.pool.QueryRow(ctx, `SELECT next_attempt_at, charge_ref FROM bookings WHERE id = $1`, b.ID).Scan(&nextAttempt, &chargeRef))
	if nextAttempt != nil || chargeRef == nil || !strings.HasPrefix(*chargeRef, "ch_fake_") {
		t.Errorf("next_attempt_at %v, charge_ref %v", nextAttempt, chargeRef)
	}
}

// Spec 010 R4: hold and cap errors, in order, change nothing and record no key.
func TestBook_R4_HoldAndCapErrorsInOrder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(20, day(0), day(3), "100.00", true)
	owner, other := f.user(), f.user()
	now := time.Now()
	// Count this test's provider calls; the shared ledger also sees other
	// packages' tests.
	var calls atomic.Int32
	f.svc.provider = stubProvider{Provider: f.fake, charge: func(ctx context.Context, req payment.ChargeRequest) (payment.Charge, error) {
		calls.Add(1)
		return f.fake.Charge(ctx, req)
	}}

	try := func(user, holdID int64, at time.Time, want error) {
		t.Helper()
		key := newKey()
		ledger := calls.Load()
		_, err := f.svc.Book(ctx, BookInput{UserID: user, HoldID: holdID, PaymentMethod: "pm_card_ok", IdempotencyKey: key}, at)
		if !errors.Is(err, want) {
			t.Errorf("hold %d: err %v, want %v", holdID, err, want)
		}
		if n := f.count(`SELECT COUNT(*)::int FROM bookings WHERE user_id = $1 AND idempotency_key = $2`, user, key); n != 0 {
			t.Errorf("hold %d: key recorded after %v", holdID, want)
		}
		if after := calls.Load(); after != ledger {
			t.Errorf("hold %d: charged after %v", holdID, want)
		}
	}

	active := f.hold(owner, rt, now)
	try(owner, 9223372036854775807, now, ErrNotFound)
	try(other, active.ID, now, ErrNotFound) // someone else's hold looks missing
	try(owner, active.ID, active.ExpiresAt, ErrHoldNotActive)
	f.expectNights(rt, 1, 0) // untouched by the failures

	f.book(owner, active.ID, "pm_card_ok", now)
	try(owner, active.ID, now, ErrHoldBooked)

	old := f.hold(owner, rt, now.Add(-20*time.Minute)) // expired, not yet swept
	try(owner, old.ID, now, ErrHoldNotActive)
	released := f.hold(owner, rt, now)
	if _, err := f.holds.ReleaseHold(ctx, released.ID, owner, now); err != nil {
		t.Fatal(err)
	}
	try(owner, released.ID, now, ErrHoldNotActive)

	// R4 (d): 10 upcoming bookings is the cap. The owner has 1 so far.
	for i := 0; i < MaxUpcomingBookingsPerUser-1; i++ {
		f.book(owner, f.hold(owner, rt, now).ID, "pm_card_ok", now)
	}
	eleventh := f.hold(owner, rt, now)
	try(owner, eleventh.ID, now, ErrTooManyBookings)
	// Cancelled bookings don't count.
	list, err := f.svc.List(ctx, owner)
	f.must(err)
	if _, err := f.svc.Cancel(ctx, list[len(list)-1].ID, owner, now); err != nil {
		t.Fatal(err)
	}
	if res := f.book(owner, eleventh.ID, "pm_card_ok", now); res.Outcome != Confirmed {
		t.Errorf("booking after a cancel frees the cap: %+v", res)
	}
	// Back at the cap. A booking for a stay that has ended doesn't count: at a
	// clock after check-out, the same user may book again.
	try(owner, f.hold(owner, rt, now).ID, now, ErrTooManyBookings)
	later := day(5)
	if res := f.book(owner, f.hold(owner, rt, later).ID, "pm_card_ok", later); res.Outcome != Confirmed {
		t.Errorf("booking once the 10 stays are over: %+v", res)
	}
}

// Spec 010 R5: a declined card fails the booking and puts the hold back, so
// the guest can pay with another card.
func TestBook_R5_DeclineFailsBookingAndReactivatesHold(t *testing.T) {
	f := newFixture(t)
	rt := f.roomType(5, day(0), day(3), "100.00", true)
	now := time.Now()
	for _, tc := range []struct{ method, reason string }{
		{"pm_card_declined", "card_declined"},
		{"pm_card_insufficient_funds", "insufficient_funds"},
		{"pm_card_unknown", "invalid_payment_method"},
	} {
		u := f.user()
		h := f.hold(u, rt, now)
		res := f.book(u, h.ID, tc.method, now)
		b := res.Booking
		if res.Outcome != Declined || b.Status != StatusFailed || b.FailureReason == nil || *b.FailureReason != tc.reason || b.ConfirmedAt != nil {
			t.Errorf("%s: %+v", tc.method, res)
		}
		got, err := f.holds.GetHold(context.Background(), h.ID, u, now)
		f.must(err)
		if got.Status != hold.StatusActive || !got.ExpiresAt.Equal(h.ExpiresAt) {
			t.Errorf("%s: hold %s expiring %v, want active expiring %v", tc.method, got.Status, got.ExpiresAt, h.ExpiresAt)
		}
		if retry := f.book(u, h.ID, "pm_card_ok", now); retry.Outcome != Confirmed || retry.Booking.ID == b.ID {
			t.Errorf("%s: retry with another card: %+v", tc.method, retry)
		}
	}
	f.expectNights(rt, 0, 3) // three retries confirmed; no room leaked by the declines
}

// Spec 010 R6: an unknown outcome changes nothing; a failing transaction 2
// leaves the booking pending too.
func TestBook_R6_UnknownOutcomeStaysPending(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	for _, method := range []string{"pm_card_timeout", "pm_provider_down"} {
		rt := f.roomType(2, day(0), day(3), "100.00", true)
		u := f.user()
		h := f.hold(u, rt, now)
		start := time.Now()
		res := f.book(u, h.ID, method, now)
		if res.Outcome != Pending || res.Booking.Status != StatusPending {
			t.Errorf("%s: %+v", method, res)
		}
		if method == "pm_card_timeout" && time.Since(start) > 2*time.Second {
			t.Errorf("%s: took %v; the payment timeout is %v", method, time.Since(start), testTimeout)
		}
		if got := f.holdStatus(h.ID); got != hold.StatusBooked {
			t.Errorf("%s: hold %s, want booked", method, got)
		}
		f.expectNights(rt, 1, 0)
	}

	// The provider says yes, then transaction 2 fails: still pending.
	rt := f.roomType(2, day(0), day(3), "100.00", true)
	u := f.user()
	h := f.hold(u, rt, now)
	f.svc.provider = stubProvider{Provider: f.fake, charge: func(ctx context.Context, req payment.ChargeRequest) (payment.Charge, error) {
		// One night disappears, so moving rooms touches 2 rows, not 3.
		_, err := f.pool.Exec(ctx, `UPDATE inventory SET night = night + 100 WHERE room_type_id = $1 AND night = $2`, rt, day(1))
		f.must(err)
		return f.fake.Charge(ctx, req)
	}}
	_, err := f.svc.Book(ctx, BookInput{UserID: u, HoldID: h.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: newKey()}, now)
	if err == nil {
		t.Fatal("Book succeeded although transaction 2 failed")
	}
	if n := f.count(`SELECT COUNT(*)::int FROM bookings WHERE hold_id = $1 AND status = 'pending'`, h.ID); n != 1 {
		t.Errorf("%d pending bookings after a failed transaction 2, want 1", n)
	}
}

// Spec 010 R7: replays answer from the booking's state without charging
// again; a changed request conflicts; failed requests record no key.
func TestBook_R7_IdempotentReplayConflictAndScope(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(10, day(0), day(3), "100.00", true)
	now := time.Now()
	u, other := f.user(), f.user()
	book := func(user, holdID int64, method, key string) (BookResult, error) {
		return f.svc.Book(ctx, BookInput{UserID: user, HoldID: holdID, PaymentMethod: method, IdempotencyKey: key}, now)
	}

	// Confirmed, then cancelled: both replay as Replayed with no new charge.
	h1 := f.hold(u, rt, now)
	first, err := book(u, h1.ID, "pm_card_ok", "same-key")
	f.must(err)
	again, err := book(u, h1.ID, "pm_card_ok", "same-key")
	if err != nil || again.Outcome != Replayed || again.Booking.ID != first.Booking.ID || f.charges(first.Booking.ID) != 1 {
		t.Errorf("replay of confirmed: %+v, %v, %d charges", again, err, f.charges(first.Booking.ID))
	}
	if _, err := f.svc.Cancel(ctx, first.Booking.ID, u, now); err != nil {
		t.Fatal(err)
	}
	if again, err := book(u, h1.ID, "pm_card_ok", "same-key"); err != nil || again.Outcome != Replayed || again.Booking.Status != StatusCancelled {
		t.Errorf("replay of cancelled: %+v, %v", again, err)
	}

	// Different hold or method with the same key conflicts.
	h2 := f.hold(u, rt, now)
	if _, err := book(u, h2.ID, "pm_card_ok", "same-key"); !errors.Is(err, ErrIdempotencyConflict) {
		t.Errorf("same key, other hold: %v", err)
	}
	if _, err := book(u, h1.ID, "pm_card_declined", "same-key"); !errors.Is(err, ErrIdempotencyConflict) {
		t.Errorf("same key, other method: %v", err)
	}

	// Pending and failed replay as Pending and Declined.
	pending, err := book(u, h2.ID, "pm_provider_down", "pending-key")
	f.must(err)
	if again, err := book(u, h2.ID, "pm_provider_down", "pending-key"); err != nil || again.Outcome != Pending || again.Booking.ID != pending.Booking.ID {
		t.Errorf("replay of pending: %+v, %v", again, err)
	}
	h3 := f.hold(u, rt, now)
	declined, err := book(u, h3.ID, "pm_card_declined", "declined-key")
	f.must(err)
	again, err = book(u, h3.ID, "pm_card_declined", "declined-key")
	if err != nil || again.Outcome != Declined || again.Booking.ID != declined.Booking.ID || *again.Booking.FailureReason != "card_declined" || f.charges(declined.Booking.ID) != 1 {
		t.Errorf("replay of declined: %+v, %v", again, err)
	}

	// A key that failed R4 is not recorded and can be used again.
	if _, err := book(u, 9223372036854775807, "pm_card_ok", "retry-key"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown hold: %v", err)
	}
	if res, err := book(u, h3.ID, "pm_card_ok", "retry-key"); err != nil || res.Outcome != Confirmed {
		t.Errorf("key after an R4 failure: %+v, %v", res, err)
	}

	// Keys are per user and case-sensitive.
	ho := f.hold(other, rt, now)
	if res, err := book(other, ho.ID, "pm_card_ok", "same-key"); err != nil || res.Outcome != Confirmed {
		t.Errorf("other user, same key: %+v, %v", res, err)
	}
	h4 := f.hold(u, rt, now)
	if res, err := book(u, h4.ID, "pm_card_ok", "SAME-KEY"); err != nil || res.Outcome != Confirmed {
		t.Errorf("upper-case key: %+v, %v", res, err)
	}
}

// Spec 010 R10: concurrent bookings of one hold charge once; booking races
// the sweeper and every hold ends exactly one way.
func TestBook_R10_ConcurrentBookingOfOneHold(t *testing.T) {
	lockExpiry(t)
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()

	t.Run("distinct keys", func(t *testing.T) {
		rt := f.roomType(3, day(0), day(3), "100.00", true)
		u := f.user()
		h := f.hold(u, rt, now)
		errs := make([]error, 20)
		outs := make([]BookResult, 20)
		concurrently(20, func(i int) {
			outs[i], errs[i] = f.svc.Book(ctx, BookInput{UserID: u, HoldID: h.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: newKey()}, now)
		})
		confirmed, booked := 0, 0
		for i, err := range errs {
			switch {
			case err == nil && outs[i].Outcome == Confirmed:
				confirmed++
			case errors.Is(err, ErrHoldBooked):
				booked++
			default:
				t.Errorf("call %d: %+v, %v", i, outs[i], err)
			}
		}
		if confirmed != 1 || booked != 19 {
			t.Errorf("%d confirmed, %d hold_booked; want 1 and 19", confirmed, booked)
		}
		if n := f.count(`SELECT COUNT(*)::int FROM bookings WHERE hold_id = $1`, h.ID); n != 1 {
			t.Errorf("%d bookings, want 1", n)
		}
		list, _ := f.svc.List(ctx, u)
		if len(list) != 1 || f.charges(list[0].ID) != 1 {
			t.Errorf("bookings %+v", list)
		}
		f.expectNights(rt, 0, 1)
	})

	t.Run("same key", func(t *testing.T) {
		rt := f.roomType(3, day(0), day(3), "100.00", true)
		u := f.user()
		h := f.hold(u, rt, now)
		errs := make([]error, 20)
		outs := make([]BookResult, 20)
		concurrently(20, func(i int) {
			outs[i], errs[i] = f.svc.Book(ctx, BookInput{UserID: u, HoldID: h.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: "one-click"}, now)
		})
		created := 0
		for i, err := range errs {
			if err != nil {
				t.Errorf("call %d: %v", i, err)
				continue
			}
			if outs[i].Booking.ID != outs[0].Booking.ID {
				t.Errorf("call %d: booking %d, want %d", i, outs[i].Booking.ID, outs[0].Booking.ID)
			}
			switch outs[i].Outcome {
			case Confirmed:
				created++
			case Replayed, Pending:
			default:
				t.Errorf("call %d: outcome %v", i, outs[i].Outcome)
			}
		}
		if created != 1 {
			t.Errorf("%d calls created the booking, want 1", created)
		}
		if n := f.count(`SELECT COUNT(*)::int FROM bookings WHERE hold_id = $1`, h.ID); n != 1 || f.charges(outs[0].Booking.ID) != 1 {
			t.Errorf("%d bookings, %d charges; want 1 and 1", n, f.charges(outs[0].Booking.ID))
		}
		if b, err := f.svc.Get(ctx, outs[0].Booking.ID, u); err != nil || b.Status != StatusConfirmed {
			t.Errorf("Get = %+v, %v", b, err)
		}
	})

	t.Run("booking races the sweeper", func(t *testing.T) {
		rt := f.roomType(20, day(0), day(3), "100.00", true)
		users := f.users(20)
		holds := make([]hold.Hold, 20)
		for i, u := range users {
			holds[i] = f.hold(u, rt, pinned)
		}
		expires := holds[0].ExpiresAt // pinned + 10 min, the same for all
		bookAt := expires.Add(-time.Second)
		errs := make([]error, 25)
		outs := make([]BookResult, 20)
		concurrently(25, func(i int) {
			if i < 20 {
				outs[i], errs[i] = f.svc.Book(ctx, BookInput{UserID: users[i], HoldID: holds[i].ID, PaymentMethod: "pm_card_ok", IdempotencyKey: newKey()}, bookAt)
				return
			}
			_, errs[i] = f.holds.ExpireHolds(ctx, expires, 10)
		})
		for i := 20; i < 25; i++ {
			if errs[i] != nil {
				t.Errorf("sweeper %d: %v", i, errs[i])
			}
		}
		// Sweep whatever the racing sweepers skipped.
		if _, err := f.holds.ExpireHolds(ctx, expires, 100); err != nil {
			t.Fatal(err)
		}
		bookedN := 0
		for i := 0; i < 20; i++ {
			status := f.holdStatus(holds[i].ID)
			switch {
			case errs[i] == nil && outs[i].Outcome == Confirmed && status == hold.StatusBooked:
				bookedN++
			case errors.Is(errs[i], ErrHoldNotActive) && status == hold.StatusExpired:
			default:
				t.Errorf("hold %d: %+v, %v, status %s", i, outs[i], errs[i], status)
			}
			if isDeadlock(errs[i]) {
				t.Errorf("hold %d: deadlock", i)
			}
		}
		t.Logf("%d of 20 booked before the sweep", bookedN)
		f.checkInvariant(rt)
	})
}

// Spec 010 R15: no transaction holds a lock while the provider runs. The
// stub provider takes every row the call is about with NOWAIT.
func TestBook_R15_NoTransactionOpenDuringProviderCall(t *testing.T) {
	lockExpiry(t)
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(5, day(0), day(3), "100.00", true)
	u := f.user()

	probe := func(key string) error {
		tx, err := f.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		for _, sql := range []string{
			`SELECT 1 FROM holds h JOIN bookings b ON b.hold_id = h.id WHERE b.payment_key::text = $1 FOR UPDATE OF h NOWAIT`,
			`SELECT 1 FROM bookings WHERE payment_key::text = $1 FOR UPDATE NOWAIT`,
			`SELECT 1 FROM inventory i JOIN holds h ON h.room_type_id = i.room_type_id AND i.night >= h.check_in AND i.night < h.check_out
			 JOIN bookings b ON b.hold_id = h.id WHERE b.payment_key::text = $1 FOR UPDATE OF i NOWAIT`,
			`SELECT pg_try_advisory_xact_lock(hashtextextended('booking:user:' || (SELECT user_id FROM bookings WHERE payment_key::text = $1), 0))`,
		} {
			var ok any
			if err := tx.QueryRow(ctx, sql, key).Scan(&ok); err != nil {
				return err
			}
			if b, isBool := ok.(bool); isBool && !b {
				return errors.New("advisory lock held")
			}
		}
		return nil
	}
	var calls int
	var probeErrs []error
	f.svc.provider = stubProvider{Provider: f.fake,
		charge: func(ctx context.Context, req payment.ChargeRequest) (payment.Charge, error) {
			calls++
			probeErrs = append(probeErrs, probe(strings.TrimPrefix(req.IdempotencyKey, "booking-")))
			return f.fake.Charge(ctx, req)
		},
		refund: func(ctx context.Context, req payment.RefundRequest) (payment.Refund, error) {
			calls++
			probeErrs = append(probeErrs, probe(strings.TrimPrefix(req.IdempotencyKey, "refund-")))
			return f.fake.Refund(ctx, req)
		}}

	b := f.book(u, f.hold(u, rt, pinned).ID, "pm_card_ok", pinned).Booking // Book
	if _, err := f.svc.Cancel(ctx, b.ID, u, pinned); err != nil {          // Cancel's refund
		t.Fatal(err)
	}
	pending := f.book(u, f.hold(u, rt, pinned).ID, "pm_card_timeout", pinned).Booking
	if _, err := f.svc.Reconcile(ctx, pinned.Add(PaymentGrace+time.Second), 10); err != nil { // Reconcile's charge
		t.Fatal(err)
	}
	if got, _ := f.svc.Get(ctx, pending.ID, u); got.Status != StatusConfirmed {
		t.Errorf("reconciled booking: %s", got.Status)
	}
	if calls != 4 {
		t.Errorf("%d provider calls, want 4", calls)
	}
	for i, err := range probeErrs {
		if err != nil {
			t.Errorf("call %d: a row was locked during the provider call: %v", i, err)
		}
	}
}
