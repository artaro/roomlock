package booking

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/payment"
)

// Spec 010 R8: the reconciler finishes a lost answer, gives up on a dead
// provider after 5 attempts, retries a refund until it succeeds, and leaves
// rows alone during their grace and lease.
func TestReconcile_R8_FinishesPaymentsAndRefunds(t *testing.T) {
	lockExpiry(t)
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(5, day(0), day(3), "100.00", true)
	u := f.user()
	at := func(d time.Duration) time.Time { return pinned.Add(d) }
	attempts := func(id int64) int {
		return f.count(`SELECT payment_attempts FROM bookings WHERE id = $1`, id)
	}

	lost := f.book(u, f.hold(u, rt, pinned).ID, "pm_card_timeout", pinned).Booking
	downHold := f.hold(u, rt, pinned)
	down := f.book(u, downHold.ID, "pm_provider_down", pinned).Booking
	if f.charges(lost.ID) != 1 || attempts(lost.ID) != 1 {
		t.Fatalf("setup: %d charges, %d attempts", f.charges(lost.ID), attempts(lost.ID))
	}

	// Within the 30-second grace nothing is claimed.
	if n, err := f.svc.Reconcile(ctx, at(PaymentGrace-time.Second), 10); err != nil || n != 0 {
		t.Errorf("Reconcile in the grace period = %d, %v", n, err)
	}
	if n, err := f.svc.Reconcile(ctx, at(PaymentGrace), 10); err != nil || n != 2 {
		t.Errorf("Reconcile at the end of the grace period = %d, %v; want 2", n, err)
	}
	if b, _ := f.svc.Get(ctx, lost.ID, u); b.Status != StatusConfirmed || f.charges(lost.ID) != 1 {
		t.Errorf("lost answer: %s, %d charges; want confirmed, 1", b.Status, f.charges(lost.ID))
	}
	// The lease keeps the down booking away for 60 seconds.
	if n, _ := f.svc.Reconcile(ctx, at(PaymentGrace+AttemptLease-time.Second), 10); n != 0 || attempts(down.ID) != 2 {
		t.Errorf("inside the lease: claimed %d, attempts %d", n, attempts(down.ID))
	}
	clock := PaymentGrace
	for want := 3; want <= MaxPaymentAttempts; want++ {
		clock += AttemptLease
		if _, err := f.svc.Reconcile(ctx, at(clock), 10); err != nil {
			t.Fatal(err)
		}
		if attempts(down.ID) != want {
			t.Errorf("attempts %d, want %d", attempts(down.ID), want)
		}
	}
	b, _ := f.svc.Get(ctx, down.ID, u)
	if b.Status != StatusFailed || b.FailureReason == nil || *b.FailureReason != FailureProviderUnavailable {
		t.Errorf("after %d attempts: %+v", MaxPaymentAttempts, b)
	}
	if got := f.holdStatus(downHold.ID); got != hold.StatusActive {
		t.Errorf("given-up booking's hold: %s, want active", got)
	}

	// A refund that failed at cancel time is retried until it succeeds.
	failing := stubProvider{Provider: f.fake, refund: func(context.Context, payment.RefundRequest) (payment.Refund, error) {
		return payment.Refund{}, errProviderDown
	}}
	f.svc.provider = failing
	if _, err := f.svc.Cancel(ctx, lost.ID, u, pinned); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Reconcile(ctx, at(PaymentGrace), 10); err != nil { // still failing
		t.Fatal(err)
	}
	f.svc.provider = f.fake
	if _, err := f.svc.Reconcile(ctx, at(PaymentGrace+AttemptLease), 10); err != nil {
		t.Fatal(err)
	}
	b, _ = f.svc.Get(ctx, lost.ID, u)
	if b.Refund == nil || b.Refund.Status != "succeeded" || f.refunds(lost.ID) != 1 ||
		f.count(`SELECT refund_attempts FROM bookings WHERE id = $1`, lost.ID) != 2 {
		t.Errorf("refund: %+v, %d refunds", b.Refund, f.refunds(lost.ID))
	}
	f.checkInvariant(rt)

	// RunReconciler runs at once, then on its ticker, and stops on cancel.
	var calls atomic.Int32
	rctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		RunReconciler(rctx, reconcilerFunc(func(context.Context, time.Time, int) (int, error) {
			if calls.Add(1) == 2 {
				cancel()
			}
			return 0, nil
		}), time.Millisecond, 0, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunReconciler did not stop")
	}
	if calls.Load() < 2 {
		t.Errorf("RunReconciler made %d passes", calls.Load())
	}
}

type reconcilerFunc func(ctx context.Context, now time.Time, batchSize int) (int, error)

func (r reconcilerFunc) Reconcile(ctx context.Context, now time.Time, batchSize int) (int, error) {
	return r(ctx, now, batchSize)
}

// Spec 010 R8: three workers over 15 lost answers finish each exactly once.
func TestReconcile_R8_ConcurrentWorkersFinishEachOnce(t *testing.T) {
	lockExpiry(t)
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(20, day(0), day(3), "100.00", true)
	users := f.users(15)
	ids := make([]int64, 15)
	for i, u := range users {
		ids[i] = f.book(u, f.hold(u, rt, pinned).ID, "pm_card_timeout", pinned).Booking.ID
	}
	errs := make([]error, 3)
	concurrently(3, func(i int) {
		for {
			n, err := f.svc.Reconcile(ctx, pinned.Add(PaymentGrace), 5)
			if err != nil || n == 0 {
				errs[i] = err
				return
			}
		}
	})
	for i, err := range errs {
		if err != nil {
			t.Errorf("worker %d: %v", i, err)
		}
	}
	for i, id := range ids {
		b, err := f.svc.Get(ctx, id, users[i])
		if err != nil || b.Status != StatusConfirmed || f.charges(id) != 1 ||
			f.count(`SELECT payment_attempts FROM bookings WHERE id = $1`, id) != 2 {
			t.Errorf("booking %d: %s, %v, %d charges", id, b.Status, err, f.charges(id))
		}
	}
	f.expectNights(rt, 0, 15)
	f.checkInvariant(rt)
}

// Spec 014 R4: swept is called once per drain without an error, however many
// batches it took, and never for one that failed.
func TestMetrics_R4_SweptOnlyWithoutError(t *testing.T) {
	broken := errors.New("injected")
	calls := []struct {
		n   int
		err error
	}{
		{10, nil}, {3, nil}, // one drain in two batches
		{0, broken},
		{10, nil}, {0, broken}, // fails halfway
		{0, nil}, // nothing due
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	call := 0
	var sweptAfter []int
	RunReconciler(ctx, reconcilerFunc(func(context.Context, time.Time, int) (int, error) {
		c := calls[call]
		call++
		if call == len(calls) {
			cancel()
		}
		return c.n, c.err
	}), time.Millisecond, 10, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)), func() { sweptAfter = append(sweptAfter, call) })
	if want := []int{2, 6}; !slices.Equal(sweptAfter, want) {
		t.Errorf("swept after calls %v, want %v", sweptAfter, want)
	}
}
