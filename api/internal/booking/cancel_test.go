package booking

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/payment"
)

// Spec 010 R12: who may cancel what and when, the refund rule, and the room
// going back on sale.
func TestCancel_R12_RulesRefundsAndInventory(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	free := f.roomType(5, day(0), day(3), "100.00", true)
	strict := f.roomType(5, day(0), day(3), "100.00", false)
	zero := f.roomType(5, day(0), day(3), "0.00", true)
	u, other := f.user(), f.user()
	confirmed := func(rt int64) Booking {
		t.Helper()
		return f.book(u, f.hold(u, rt, now).ID, "pm_card_ok", now).Booking
	}

	// Free cancellation: refunded in full, room back on sale.
	b := confirmed(free)
	f.expectNights(free, 0, 1)
	if _, err := f.svc.Cancel(ctx, b.ID, other, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("another user's cancel: %v", err)
	}
	got, err := f.svc.Cancel(ctx, b.ID, u, now)
	if err != nil || got.Status != StatusCancelled || got.CancelledAt == nil || got.Refund == nil ||
		got.Refund.Amount != "300.00" || got.Refund.Status != "succeeded" {
		t.Fatalf("Cancel = %+v (refund %+v), %v", got, got.Refund, err)
	}
	f.expectNights(free, 0, 0)
	if f.refunds(b.ID) != 1 {
		t.Errorf("%d refunds, want 1", f.refunds(b.ID))
	}
	again, err := f.svc.Cancel(ctx, b.ID, u, now.Add(time.Hour))
	if err != nil || !again.CancelledAt.Equal(*got.CancelledAt) || f.refunds(b.ID) != 1 {
		t.Errorf("second cancel: %+v, %v, %d refunds", again, err, f.refunds(b.ID))
	}
	f.expectNights(free, 0, 0)

	// Non-refundable and zero-priced: cancelled, nothing owed.
	for name, rt := range map[string]int64{"non-refundable": strict, "zero total": zero} {
		b := confirmed(rt)
		got, err := f.svc.Cancel(ctx, b.ID, u, now)
		if err != nil || got.Status != StatusCancelled || got.Refund != nil || f.refunds(b.ID) != 0 {
			t.Errorf("%s: %+v (refund %+v), %v", name, got, got.Refund, err)
		}
		f.expectNights(rt, 0, 0)
	}

	// The day before check-in is the last day.
	lastDay := confirmed(free)
	if _, err := f.svc.Cancel(ctx, lastDay.ID, u, day(0).Add(-time.Second)); err != nil {
		t.Errorf("cancel the day before check-in: %v", err)
	}
	closed := confirmed(free)
	if _, err := f.svc.Cancel(ctx, closed.ID, u, day(0)); !errors.Is(err, ErrCancellationClosed) {
		t.Errorf("cancel on check-in day: %v", err)
	}

	// Pending and failed bookings can't be cancelled.
	pending := f.book(u, f.hold(u, strict, now).ID, "pm_provider_down", now).Booking
	failed := f.book(u, f.hold(u, strict, now).ID, "pm_card_declined", now).Booking
	for name, id := range map[string]int64{"pending": pending.ID, "failed": failed.ID} {
		if _, err := f.svc.Cancel(ctx, id, u, now); !errors.Is(err, ErrNotCancellable) {
			t.Errorf("cancel %s: %v", name, err)
		}
	}

	// A refund that fails stays pending; the cancel stands.
	f.svc.provider = stubProvider{Provider: f.fake, refund: func(context.Context, payment.RefundRequest) (payment.Refund, error) {
		return payment.Refund{}, errProviderDown
	}}
	b = confirmed(free)
	got, err = f.svc.Cancel(ctx, b.ID, u, now)
	if err != nil || got.Status != StatusCancelled || got.Refund == nil || got.Refund.Status != "pending" || f.refunds(b.ID) != 0 {
		t.Errorf("cancel with refund down: %+v (refund %+v), %v", got, got.Refund, err)
	}
}

// Spec 010 R12: 20 concurrent cancels refund once and give one room back.
func TestCancel_R12_ConcurrentCancelsRefundOnce(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	rt := f.roomType(3, day(0), day(3), "100.00", true)
	u := f.user()
	b := f.book(u, f.hold(u, rt, now).ID, "pm_card_ok", now).Booking
	outs := make([]Booking, 20)
	errs := make([]error, 20)
	concurrently(20, func(i int) { outs[i], errs[i] = f.svc.Cancel(ctx, b.ID, u, now) })
	for i := range outs {
		if errs[i] != nil || outs[i].CancelledAt == nil || !outs[i].CancelledAt.Equal(*outs[0].CancelledAt) ||
			outs[i].Refund == nil || outs[i].Refund.Amount != "300.00" {
			t.Errorf("cancel %d: %+v, %v", i, outs[i], errs[i])
		}
	}
	f.expectNights(rt, 0, 0)
	if n := f.refunds(b.ID); n != 1 {
		t.Errorf("%d refunds, want 1", n)
	}
	f.checkInvariant(rt)
}

// Spec 010 R13: Get shows any of the owner's bookings; List shows the newest
// 50 that aren't failed, newest first, and never nil.
func TestBookingList_R13_OwnerOnlyOrderAndLimit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	rt := f.roomType(100, day(0), day(3), "100.00", true)
	u, other, admin := f.user(), f.user(), f.user()
	f.must(func() error {
		_, err := f.pool.Exec(ctx, `UPDATE users SET role = 'admin' WHERE id = $1`, admin)
		return err
	}())

	empty, err := f.svc.List(ctx, u)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("List with no bookings = %#v, %v; want empty, non-nil", empty, err)
	}

	failed := f.book(u, f.hold(u, rt, now).ID, "pm_card_declined", now).Booking
	if got, err := f.svc.Get(ctx, failed.ID, u); err != nil || got.Status != StatusFailed {
		t.Errorf("Get failed booking: %+v, %v", got, err)
	}
	for _, who := range []int64{other, admin} {
		if _, err := f.svc.Get(ctx, failed.ID, who); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get by user %d: %v", who, err)
		}
	}

	// 52 more bookings, written directly with spread created_at values and
	// two that tie on created_at, so the id tie-break shows.
	_, err = f.pool.Exec(ctx, `
		WITH h AS (
			INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
			SELECT $1, $2, $3, $4, 2, 300, 'booked', 'list-' || g, $5::timestamptz - g * interval '1 minute', $5::timestamptz
			FROM generate_series(1, 52) g
			RETURNING id, created_at)
		INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation, idempotency_key,
		                      charge_ref, created_at, confirmed_at)
		SELECT $1, id, 'confirmed', 'pm_card_ok', 300, true, 'list-' || id, 'ch_fake_0',
		       CASE WHEN created_at < $5::timestamptz - interval '50 minutes' THEN $5::timestamptz - interval '50 minutes' ELSE created_at END,
		       created_at
		FROM h`, u, rt, day(0), day(3), now.Add(-time.Hour))
	f.must(err)
	list, err := f.svc.List(ctx, u)
	f.must(err)
	if len(list) != MyTripsLimit {
		t.Fatalf("List returned %d, want %d", len(list), MyTripsLimit)
	}
	for i := 1; i < len(list); i++ {
		a, b := list[i-1], list[i]
		if a.CreatedAt.Before(b.CreatedAt) || (a.CreatedAt.Equal(b.CreatedAt) && a.ID < b.ID) {
			t.Errorf("order at %d: (%v, %d) before (%v, %d)", i, a.CreatedAt, a.ID, b.CreatedAt, b.ID)
		}
		if b.Status == StatusFailed {
			t.Errorf("failed booking %d listed", b.ID)
		}
	}
	var want []int64
	rows, err := f.pool.Query(ctx, `
		SELECT id FROM bookings WHERE user_id = $1 AND status <> 'failed'
		ORDER BY created_at DESC, id DESC LIMIT 50`, u)
	f.must(err)
	for rows.Next() {
		var id int64
		f.must(rows.Scan(&id))
		want = append(want, id)
	}
	f.must(rows.Err())
	for i := range list {
		if list[i].ID != want[i] {
			t.Errorf("List[%d] = booking %d, want %d", i, list[i].ID, want[i])
		}
	}
	if theirs, _ := f.svc.List(ctx, other); len(theirs) != 0 {
		t.Errorf("another user sees %d bookings", len(theirs))
	}
}
