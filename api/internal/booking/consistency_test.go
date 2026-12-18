package booking

import (
	"context"
	"errors"
	"math/rand"
	"sync/atomic"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/hotel"
)

// Spec 010 R14: hotel detail and search follow each booking step, and a
// booking costs what the hold and the detail page said.
func TestBooking_R14_HotelAvailabilityConsistency(t *testing.T) {
	lockExpiry(t)
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(2, day(0), day(3), "1234.50", true)
	u := f.user()
	hotels := hotel.NewRepository(f.pool)
	stay := hotel.Stay{CheckIn: day(0), CheckOut: day(3)}
	search := hotel.SearchParams{City: f.city, CheckIn: day(0), CheckOut: day(3), Guests: 2, Sort: hotel.SortRating, Limit: 10}

	availability := func() hotel.Availability {
		t.Helper()
		d, err := hotels.Detail(ctx, f.hotel, hotel.DetailParams{Stay: &stay, Guests: 2})
		if err != nil || len(d.RoomTypes) != 1 || d.RoomTypes[0].Availability == nil {
			t.Fatalf("Detail = %+v, %v", d, err)
		}
		return *d.RoomTypes[0].Availability
	}
	expectLeft := func(step string, want int) {
		t.Helper()
		if a := availability(); a.RoomsLeft != want {
			t.Errorf("%s: roomsLeft %d, want %d", step, a.RoomsLeft, want)
		}
		rs, err := hotels.Search(ctx, search)
		f.must(err)
		if listed := len(rs) == 1; listed != (want > 0) {
			t.Errorf("%s: listed in search %v with %d left", step, listed, want)
		}
	}

	before := availability()
	if before.RoomsLeft != 2 || before.TotalPrice == nil {
		t.Fatalf("before: %+v", before)
	}
	h := f.hold(u, rt, time.Now())
	expectLeft("held", 1)
	b := f.book(u, h.ID, "pm_card_ok", time.Now()).Booking
	if b.TotalPrice != h.TotalPrice || h.TotalPrice != *before.TotalPrice {
		t.Errorf("booking %s, hold %s, detail %s", b.TotalPrice, h.TotalPrice, *before.TotalPrice)
	}
	expectLeft("confirmed", 1)
	if _, err := f.svc.Cancel(ctx, b.ID, u, time.Now()); err != nil {
		t.Fatal(err)
	}
	expectLeft("cancelled", 2)

	released := f.hold(u, rt, time.Now())
	expectLeft("held again", 1)
	if _, err := f.holds.ReleaseHold(ctx, released.ID, u, time.Now()); err != nil {
		t.Fatal(err)
	}
	expectLeft("released", 2)

	declined := f.hold(u, rt, pinned)
	f.book(u, declined.ID, "pm_card_declined", pinned)
	expectLeft("declined (hold active again)", 1)
	if _, err := f.holds.ExpireHolds(ctx, pinned.Add(hold.HoldTTL), 100); err != nil {
		t.Fatal(err)
	}
	expectLeft("declined hold expired", 2)
	f.checkInvariant(rt)
}

// Spec 010 R14: 200 mixed operations by 20 goroutines over two room types
// with overlapping stays: no deadlock, no unexpected error, and the
// inventory invariant holds.
func TestBooking_R14_MixedWorkloadKeepsInvariant(t *testing.T) {
	lockExpiry(t)
	mixedWorkload(t, newFixture(t))
}

// mixedWorkload runs spec 010 R14's 200 operations on two new room types,
// finishes everything in flight, checks the invariant and returns the room
// types. Spec 012 R5 reuses it to count events.
func mixedWorkload(t *testing.T, f *fixture) []int64 {
	t.Helper()
	ctx := context.Background()
	rts := []int64{
		f.roomType(40, day(0), day(5), "100.00", true),
		f.roomType(40, day(0), day(5), "150.00", false),
	}
	stays := [][2]time.Time{{day(0), day(3)}, {day(1), day(4)}, {day(2), day(5)}}
	methods := []string{"pm_card_ok", "pm_card_ok", "pm_card_declined", "pm_card_timeout", "pm_provider_down"}
	users := f.users(20)
	// Every operation runs at the pinned clock (holds stay live) except the
	// sweep, which runs a TTL later and so races bookings for live holds.
	expected := []error{
		hold.ErrNoAvailability, hold.ErrTooManyHolds, hold.ErrBooked, hold.ErrNotActive,
		ErrHoldBooked, ErrHoldNotActive, ErrTooManyBookings, ErrNotCancellable,
	}
	var deadlocks, unexpected atomic.Int32
	report := func(op string, err error) {
		if err == nil {
			return
		}
		for _, e := range expected {
			if errors.Is(err, e) {
				return
			}
		}
		if isDeadlock(err) {
			deadlocks.Add(1)
		} else {
			unexpected.Add(1)
		}
		t.Errorf("%s: %v", op, err)
	}

	concurrently(20, func(i int) {
		u := users[i]
		rng := rand.New(rand.NewSource(int64(i)))
		var holds, bookings []int64
		pick := func(ids []int64) int64 { return ids[rng.Intn(len(ids))] }
		for op := 0; op < 10; op++ {
			switch k := rng.Intn(10); {
			case k <= 2 || len(holds) == 0:
				s := stays[rng.Intn(len(stays))]
				res, err := f.holds.CreateHold(ctx, hold.CreateInput{
					UserID: u, RoomTypeID: rts[rng.Intn(2)], CheckIn: s[0], CheckOut: s[1], Guests: 2, IdempotencyKey: newKey(),
				}, pinned)
				report("hold", err)
				if err == nil {
					holds = append(holds, res.Hold.ID)
				}
			case k == 3:
				_, err := f.holds.ReleaseHold(ctx, pick(holds), u, pinned)
				report("release", err)
			case k <= 6:
				// Book the newest hold not yet tried, so most attempts reach
				// the provider.
				id := holds[len(holds)-1]
				holds = holds[:len(holds)-1]
				res, err := f.svc.Book(ctx, BookInput{
					UserID: u, HoldID: id, PaymentMethod: methods[rng.Intn(len(methods))], IdempotencyKey: newKey(),
				}, pinned)
				report("book", err)
				if err == nil {
					bookings = append(bookings, res.Booking.ID)
				}
			case k == 7 && len(bookings) > 0:
				_, err := f.svc.Cancel(ctx, pick(bookings), u, pinned)
				report("cancel", err)
			case k == 8:
				_, err := f.holds.ExpireHolds(ctx, pinned.Add(hold.HoldTTL), 20)
				report("expire", err)
			default:
				_, err := f.svc.Reconcile(ctx, pinned.Add(PaymentGrace), 5)
				report("reconcile", err)
			}
		}
	})
	if deadlocks.Load() != 0 || unexpected.Load() != 0 {
		t.Errorf("%d deadlocks, %d unexpected errors", deadlocks.Load(), unexpected.Load())
	}
	// Finish whatever is still in flight, then check the books.
	for {
		n, err := f.svc.Reconcile(ctx, pinned.Add(time.Hour), 50)
		f.must(err)
		if n == 0 {
			break
		}
	}
	f.checkInvariant(rts...)
	t.Logf("bookings by status: %d confirmed, %d cancelled, %d failed, %d pending; holds released %d",
		f.count(`SELECT COUNT(*)::int FROM bookings b JOIN holds h ON h.id = b.hold_id WHERE h.room_type_id = ANY($1) AND b.status = 'confirmed'`, rts),
		f.count(`SELECT COUNT(*)::int FROM bookings b JOIN holds h ON h.id = b.hold_id WHERE h.room_type_id = ANY($1) AND b.status = 'cancelled'`, rts),
		f.count(`SELECT COUNT(*)::int FROM bookings b JOIN holds h ON h.id = b.hold_id WHERE h.room_type_id = ANY($1) AND b.status = 'failed'`, rts),
		f.count(`SELECT COUNT(*)::int FROM bookings b JOIN holds h ON h.id = b.hold_id WHERE h.room_type_id = ANY($1) AND b.status = 'pending'`, rts),
		f.count(`SELECT COUNT(*)::int FROM holds WHERE room_type_id = ANY($1) AND status = 'released'`, rts))
	if n := f.count(`
		SELECT COUNT(*)::int FROM bookings b JOIN holds h ON h.id = b.hold_id
		WHERE h.room_type_id = ANY($1) AND b.status = 'confirmed' AND h.status <> 'booked'`, rts); n != 0 {
		t.Errorf("%d confirmed bookings whose hold isn't booked", n)
	}
	return rts
}
