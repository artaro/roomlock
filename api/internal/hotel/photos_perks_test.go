package hotel

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Spec 020: photos and perks in search and detail.

func setRoomPerks(t *testing.T, tx pgx.Tx, roomTypeID int64, photoKey *string, freeCancellation, breakfast bool) {
	t.Helper()
	mustExec(t, tx, `UPDATE room_types SET photo_key = $2, free_cancellation = $3, breakfast_included = $4 WHERE id = $1`,
		roomTypeID, photoKey, freeCancellation, breakfast)
}

func setHotelPhoto(t *testing.T, tx pgx.Tx, hotelID int64, photoKey *string) {
	t.Helper()
	mustExec(t, tx, `UPDATE hotels SET photo_key = $2 WHERE id = $1`, hotelID, photoKey)
}

func key(s string) *string { return &s }

// searchOne runs a search for one city and returns the result for hotelID.
func searchOne(t *testing.T, tx pgx.Tx, p SearchParams, hotelID int64) Result {
	t.Helper()
	got, err := NewRepository(tx).Search(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		if r.ID == hotelID {
			return r
		}
	}
	t.Fatalf("hotel %d not in the search results %+v", hotelID, got)
	return Result{}
}

func perkSearch(city string, nights int) SearchParams {
	return SearchParams{City: city, CheckIn: detailStart, CheckOut: detailStart.AddDate(0, 0, nights), Guests: 1, Limit: defaultLimit}
}

// Spec 020 R2: the one place that builds photo URLs.
func TestPhotoFor_R2_URLsFromKey(t *testing.T) {
	if got := photoFor(nil); got != nil {
		t.Fatalf("photoFor(nil) = %+v, want nil", got)
	}
	got := photoFor(key("room-family-suite-2"))
	want := Photo{URL: "/photos/room-family-suite-2-1280.webp", SmallURL: "/photos/room-family-suite-2-640.webp"}
	if got == nil || *got != want {
		t.Fatalf("photoFor = %+v, want %+v", got, want)
	}
}

// Spec 020 R2: search returns the hotel's photo, or null.
func TestSearch_R2_Photo(t *testing.T) {
	tx := testTx(t)
	with := addHotel(t, tx, "With", "Photoville", 8, 2, "1000.00", detailStart, []int{1, 1})
	without := addHotel(t, tx, "Without", "Photoville", 7, 2, "1000.00", detailStart, []int{1, 1})
	setHotelPhoto(t, tx, with, key("hotel-07"))

	p := perkSearch("Photoville", 2)
	if got := searchOne(t, tx, p, with).Photo; got == nil || got.URL != "/photos/hotel-07-1280.webp" || got.SmallURL != "/photos/hotel-07-640.webp" {
		t.Errorf("with a key: photo = %+v", got)
	}
	if got := searchOne(t, tx, p, without).Photo; got != nil {
		t.Errorf("without a key: photo = %+v, want nil", got)
	}
}

// Spec 020 R2: detail returns the hotel's and each room type's photo, or null.
func TestDetail_R2_Photo(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Photoville")
	setHotelPhoto(t, tx, id, key("hotel-12"))
	withRoom := addRoom(t, tx, id, "Deluxe King", 2, "1000.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	addRoom(t, tx, id, "Twin Room", 2, "2000.00", detailStart, nightly("2000.00", 2), []int{1, 1})
	setRoomPerks(t, tx, withRoom, key("room-deluxe-king-1"), false, false)

	h := detail(t, tx, id, DetailParams{Guests: 1})
	if h.Photo == nil || h.Photo.URL != "/photos/hotel-12-1280.webp" {
		t.Errorf("hotel photo = %+v", h.Photo)
	}
	if p := h.RoomTypes[0].Photo; p == nil || p.SmallURL != "/photos/room-deluxe-king-1-640.webp" {
		t.Errorf("room with a key: photo = %+v", p)
	}
	if p := h.RoomTypes[1].Photo; p != nil {
		t.Errorf("room without a key: photo = %+v, want nil", p)
	}

	setHotelPhoto(t, tx, id, nil)
	if h := detail(t, tx, id, DetailParams{Guests: 1}); h.Photo != nil {
		t.Errorf("hotel without a key: photo = %+v, want nil", h.Photo)
	}
}

// Spec 020 R3: perks come from the room type, with or without dates, available or not.
func TestDetail_R3_RoomTypePerks(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Perkton")
	free := addRoom(t, tx, id, "Free", 2, "1000.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	full := addRoom(t, tx, id, "Full", 2, "2000.00", detailStart, nightly("2000.00", 2), []int{1, 0})
	setRoomPerks(t, tx, free, nil, true, false)
	setRoomPerks(t, tx, full, nil, false, true)

	want := map[int64][2]bool{free: {true, false}, full: {false, true}}
	for name, p := range map[string]DetailParams{
		"with dates":    {Stay: stayOf(detailStart, 2), Guests: 1},
		"without dates": {Guests: 1},
	} {
		h := detail(t, tx, id, p)
		if len(h.RoomTypes) != 2 {
			t.Fatalf("%s: %d room types, want 2", name, len(h.RoomTypes))
		}
		for _, rt := range h.RoomTypes {
			if got := [2]bool{rt.FreeCancellation, rt.BreakfastIncluded}; got != want[rt.ID] {
				t.Errorf("%s: room %d perks = %v, want %v", name, rt.ID, got, want[rt.ID])
			}
		}
	}
	if h := detail(t, tx, id, DetailParams{Stay: stayOf(detailStart, 2), Guests: 1}); h.RoomTypes[1].Availability.Available {
		t.Fatal("the fixture's Full room should be unavailable")
	}
}

// Spec 020 R4: a search result carries the perks of its cheapest room type, not another's.
func TestSearch_R4_FromRoomTypePerks(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Perkton")
	cheap := addRoom(t, tx, id, "Cheap", 2, "1000.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	dear := addRoom(t, tx, id, "Dear", 2, "3000.00", detailStart, nightly("3000.00", 2), []int{1, 1})
	soldOut := addRoom(t, tx, id, "Sold out", 2, "500.00", detailStart, nightly("500.00", 2), []int{0, 1})
	setRoomPerks(t, tx, cheap, nil, false, true)
	setRoomPerks(t, tx, dear, nil, true, false)
	setRoomPerks(t, tx, soldOut, nil, true, true) // cheaper, but not free every night: doesn't count

	r := searchOne(t, tx, perkSearch("Perkton", 2), id)
	if r.FromPrice != "2000.00" || r.FreeCancellation || !r.BreakfastIncluded {
		t.Fatalf("got fromPrice %s, freeCancellation %v, breakfastIncluded %v; want the Cheap room's 2000.00, false, true",
			r.FromPrice, r.FreeCancellation, r.BreakfastIncluded)
	}
}

// Spec 020 R4: equal stay totals: the lower base_price wins, then the lower id (004 R9's order).
func TestSearch_R4_FromRoomTypeTieBreak(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Tieton")
	// Same total (2 x 1000.00), different base prices: the lower base price wins.
	highBase := addRoom(t, tx, id, "High base", 2, "1500.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	lowBase := addRoom(t, tx, id, "Low base", 2, "900.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	setRoomPerks(t, tx, highBase, nil, true, true)
	setRoomPerks(t, tx, lowBase, nil, false, false)

	p := perkSearch("Tieton", 2)
	if r := searchOne(t, tx, p, id); r.FreeCancellation || r.BreakfastIncluded {
		t.Errorf("base-price tie-break: got the High base room's perks")
	}
	h := detail(t, tx, id, DetailParams{Stay: stayOf(detailStart, 2), Guests: 1})
	if h.RoomTypes[0].ID != lowBase {
		t.Errorf("detail lists room %d first, want %d: search and detail must break the tie the same way", h.RoomTypes[0].ID, lowBase)
	}

	// Same total and base price: the lower id wins.
	id2 := addDetailHotel(t, tx, "Tieton")
	first := addRoom(t, tx, id2, "First", 2, "1000.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	second := addRoom(t, tx, id2, "Second", 2, "1000.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	setRoomPerks(t, tx, first, nil, true, false)
	setRoomPerks(t, tx, second, nil, false, true)
	if r := searchOne(t, tx, p, id2); !r.FreeCancellation || r.BreakfastIncluded {
		t.Errorf("id tie-break: got perks %v/%v, want the First room's true/false", r.FreeCancellation, r.BreakfastIncluded)
	}
}

// Spec 020 R4: with a price filter, the perks follow the cheapest room type inside it.
func TestSearch_R4_PerksFollowPriceFilter(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Filterton")
	cheap := addRoom(t, tx, id, "Cheap", 2, "1000.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	dear := addRoom(t, tx, id, "Dear", 2, "3000.00", detailStart, nightly("3000.00", 2), []int{1, 1})
	setRoomPerks(t, tx, cheap, nil, false, false)
	setRoomPerks(t, tx, dear, nil, true, true)

	p := perkSearch("Filterton", 2)
	p.MinPrice = key("4000")
	r := searchOne(t, tx, p, id)
	if r.FromPrice != "6000.00" || !r.FreeCancellation || !r.BreakfastIncluded {
		t.Fatalf("got fromPrice %s and perks %v/%v; want the Dear room's 6000.00, true/true", r.FromPrice, r.FreeCancellation, r.BreakfastIncluded)
	}
}

// Spec 020 R1: the CHECK keeps anything but [a-z0-9-]{1,40} out of photo keys, so no key can bend a URL.
func TestMigration_R1_PhotoKeyCheck(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Checkton")
	ctx := context.Background()
	for _, k := range []string{"hotel-07", "a", "room-family-suite-2"} {
		if _, err := tx.Exec(ctx, `UPDATE hotels SET photo_key = $2 WHERE id = $1`, id, k); err != nil {
			t.Errorf("%q rejected: %v", k, err)
		}
	}
	rejected := func(table string, id int64, k string) bool {
		t.Helper()
		if _, err := tx.Exec(ctx, `SAVEPOINT s`); err != nil {
			t.Fatal(err)
		}
		_, err := tx.Exec(ctx, `UPDATE `+table+` SET photo_key = $2 WHERE id = $1`, id, k) // table is a constant below
		if _, rbErr := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT s`); rbErr != nil {
			t.Fatal(rbErr)
		}
		return err != nil
	}
	for _, k := range []string{"../x", "Hotel 1", "", "hotel_07", "a/b", "x.webp", strings.Repeat("a", 41)} {
		if !rejected("hotels", id, k) {
			t.Errorf("hotels accepted %q", k)
		}
	}
	// room_types has the same CHECK.
	rt := addRoom(t, tx, id, "R", 2, "1000.00", detailStart, nil, nil)
	if !rejected("room_types", rt, "../x") {
		t.Error("room_types accepted ../x")
	}
}
