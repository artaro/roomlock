package hold

import (
	"context"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/hotel"
)

// Spec 009 R11: a hold takes a room out of hotel detail and search at once,
// with the same price; expiring it gives the room back.
func TestRepoHolds_R11_HotelAvailabilityConsistency(t *testing.T) {
	lockExpiry(t)
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(2, 2, day(0), day(3), price("1234.50"))
	users := f.users(3)
	hotels := hotel.NewRepository(f.pool)
	stay := hotel.Stay{CheckIn: day(0), CheckOut: day(3)}
	detailParams := hotel.DetailParams{Stay: &stay, Guests: 2}
	search := hotel.SearchParams{City: f.city, CheckIn: day(0), CheckOut: day(3), Guests: 2, Sort: hotel.SortRating, Limit: 10}

	availability := func() hotel.Availability {
		t.Helper()
		d, err := hotels.Detail(ctx, f.hotel, detailParams)
		if err != nil || len(d.RoomTypes) != 1 || d.RoomTypes[0].Availability == nil {
			t.Fatalf("Detail = %+v, %v", d, err)
		}
		return *d.RoomTypes[0].Availability
	}
	listed := func() bool {
		t.Helper()
		rs, err := hotels.Search(ctx, search)
		if err != nil {
			t.Fatal(err)
		}
		return len(rs) == 1 && rs[0].ID == f.hotel
	}

	before := availability()
	if before.RoomsLeft != 2 || before.TotalPrice == nil || !listed() {
		t.Fatalf("before: %+v, listed %v", before, listed())
	}
	// Holds use the pinned clock so ExpireHolds below can sweep them.
	first, err := f.repo.CreateHold(ctx, f.input(users[0], rt, day(0), day(3), 2, "a"), pinned)
	if err != nil {
		t.Fatal(err)
	}
	if first.Hold.TotalPrice != *before.TotalPrice {
		t.Errorf("hold totalPrice %s != detail totalPrice %s", first.Hold.TotalPrice, *before.TotalPrice)
	}
	if a := availability(); a.RoomsLeft != 1 || !a.Available {
		t.Errorf("after one hold: %+v, want roomsLeft 1", a)
	}
	if _, err := f.repo.CreateHold(ctx, f.input(users[1], rt, day(0), day(3), 2, "b"), pinned); err != nil {
		t.Fatal(err)
	}
	if a := availability(); a.RoomsLeft != 0 || a.Available || a.TotalPrice != nil {
		t.Errorf("sold out: %+v, want unavailable, roomsLeft 0, totalPrice null", a)
	}
	if listed() {
		t.Error("sold-out hotel still in search")
	}

	n, err := f.repo.ExpireHolds(ctx, pinned.Add(HoldTTL), 100)
	if err != nil || n != 2 {
		t.Fatalf("ExpireHolds = %d, %v; want 2", n, err)
	}
	if a := availability(); a.RoomsLeft != 2 || !a.Available {
		t.Errorf("after expiry: %+v, want roomsLeft 2", a)
	}
	if !listed() {
		t.Error("hotel missing from search after expiry")
	}
	if res, err := f.repo.CreateHold(ctx, f.input(users[2], rt, day(0), day(3), 2, "c"), time.Now()); err != nil || !res.Created {
		t.Errorf("new hold after expiry: %+v, %v", res, err)
	}
}
