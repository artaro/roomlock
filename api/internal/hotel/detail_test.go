package hotel

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Spec 004 integration tests: hotel detail against real Postgres.

const missing = -1 // in free[]: no inventory row for that night

// addDetailHotel inserts a hotel with a description and coordinates.
func addDetailHotel(t *testing.T, tx pgx.Tx, city string) int64 {
	t.Helper()
	var id int64
	if err := tx.QueryRow(context.Background(),
		`INSERT INTO hotels (name, city, stars, rating, lat, lng, description)
		 VALUES ('Detail Hotel', $1, 4, 8.6, 13.75, 100.5, 'By the river') RETURNING id`, city).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// addRoom adds a named room type. free[i] is the number of free rooms on
// night i (out of 5), or missing for no row; prices[i] is that night's price.
func addRoom(t *testing.T, tx pgx.Tx, hotelID int64, name string, capacity int, basePrice string, start time.Time, prices []string, free []int) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, $2, $3, $4) RETURNING id`,
		hotelID, name, capacity, basePrice).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for i, f := range free {
		if f == missing {
			continue
		}
		mustExec(t, tx,
			`INSERT INTO inventory (room_type_id, night, total, booked, price) VALUES ($1, $2, 5, $3, $4)`,
			id, start.AddDate(0, 0, i), 5-f, prices[i])
	}
	return id
}

func stayOf(start time.Time, nights int) *Stay {
	return &Stay{CheckIn: start, CheckOut: start.AddDate(0, 0, nights)}
}

func detail(t *testing.T, tx pgx.Tx, id int64, p DetailParams) HotelDetail {
	t.Helper()
	h, err := NewRepository(tx).Detail(context.Background(), id, p)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func roomIDs(rs []RoomType) []int64 {
	out := []int64{}
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

var detailStart = time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)

// Spec 004 R1: the hotel's fields and its room types.
func TestDetail_R1_ReturnsHotelAndRoomTypes(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Detailville")
	room := addRoom(t, tx, id, "Deluxe", 2, "2400.00", detailStart, nightly("2400.00", 2), []int{3, 3})

	h := detail(t, tx, id, DetailParams{Guests: 1})
	if h.ID != id || h.Name != "Detail Hotel" || h.City != "Detailville" || h.Stars != 4 || h.Description != "By the river" {
		t.Fatalf("hotel = %+v", h)
	}
	if h.Rating == nil || *h.Rating != 8.6 || h.Lat == nil || *h.Lat != 13.75 || h.Lng == nil || *h.Lng != 100.5 {
		t.Fatalf("rating/lat/lng = %v %v %v", h.Rating, h.Lat, h.Lng)
	}
	if len(h.RoomTypes) != 1 {
		t.Fatalf("roomTypes = %+v", h.RoomTypes)
	}
	if rt := h.RoomTypes[0]; rt.ID != room || rt.Name != "Deluxe" || rt.Capacity != 2 || rt.BasePrice != "2400.00" {
		t.Fatalf("room type = %+v", rt)
	}

	// Unrated, no coordinates: null, not 0.
	var bare int64
	if err := tx.QueryRow(context.Background(),
		`INSERT INTO hotels (name, city, stars) VALUES ('Bare', 'Detailville', 2) RETURNING id`).Scan(&bare); err != nil {
		t.Fatal(err)
	}
	b := detail(t, tx, bare, DetailParams{Guests: 1})
	if b.Rating != nil || b.Lat != nil || b.Lng != nil || b.RoomTypes == nil || len(b.RoomTypes) != 0 {
		t.Fatalf("bare hotel = %+v, want null rating/lat/lng and roomTypes []", b)
	}
}

// Spec 004 R2: an unknown id is ErrNotFound, with or without dates.
func TestDetail_R2_UnknownIDIsNotFound(t *testing.T) {
	tx := testTx(t)
	for _, p := range []DetailParams{{Guests: 1}, {Stay: stayOf(detailStart, 2), Guests: 2}} {
		_, err := NewRepository(tx).Detail(context.Background(), 9223372036854775807, p)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	}
}

// Spec 004 R4: availability, rooms left (the bottleneck night) and total.
func TestDetail_R4_AvailabilityPerRoomType(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Detailville")
	prices := []string{"1000.00", "1200.00", "1100.00", "9999.00"} // night 3 is the check-out day
	free := addRoom(t, tx, id, "Free every night", 2, "1000.00", detailStart, prices, []int{4, 2, 3, 5})
	fullOne := addRoom(t, tx, id, "Full one night", 2, "1000.00", detailStart, prices, []int{4, 0, 3, 5})
	gap := addRoom(t, tx, id, "Missing row", 2, "1000.00", detailStart, prices, []int{4, missing, 3, 5})
	checkoutFull := addRoom(t, tx, id, "Full on check-out", 2, "1000.00", detailStart, prices, []int{1, 1, 1, 0})

	h := detail(t, tx, id, DetailParams{Stay: stayOf(detailStart, 3), Guests: 1})
	got := map[int64]Availability{}
	for _, rt := range h.RoomTypes {
		if rt.Availability == nil {
			t.Fatalf("room %d: availability is nil with dates", rt.ID)
		}
		got[rt.ID] = *rt.Availability
	}
	want := map[int64]Availability{
		free:         {Available: true, RoomsLeft: 2, TotalPrice: str("3300.00")},
		fullOne:      {Available: false, RoomsLeft: 0},
		gap:          {Available: false, RoomsLeft: 0},
		checkoutFull: {Available: true, RoomsLeft: 1, TotalPrice: str("3300.00")},
	}
	for rid, w := range want {
		g, ok := got[rid]
		if !ok || g.Available != w.Available || g.RoomsLeft != w.RoomsLeft || deref(g.TotalPrice) != deref(w.TotalPrice) || (g.TotalPrice == nil) != (w.TotalPrice == nil) {
			t.Fatalf("room %d: got %+v (total %v), want %+v (total %v)", rid, g, deref(g.TotalPrice), w, deref(w.TotalPrice))
		}
	}
}

// Spec 004 R5: without dates every availability is null and nights is null.
func TestDetail_R5_NoDatesMeansNullAvailability(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Detailville")
	addRoom(t, tx, id, "A", 2, "1000.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	addRoom(t, tx, id, "B", 2, "900.00", detailStart, nightly("900.00", 2), []int{0, 0})

	p, err := ParseDetailParams(DetailRaw{}, detailStart)
	if err != nil {
		t.Fatal(err)
	}
	if p.Nights() != nil {
		t.Fatalf("nights = %v, want nil", *p.Nights())
	}
	h := detail(t, tx, id, p)
	if len(h.RoomTypes) != 2 {
		t.Fatalf("roomTypes = %+v", h.RoomTypes)
	}
	for _, rt := range h.RoomTypes {
		if rt.Availability != nil {
			t.Fatalf("room %d: availability = %+v, want nil", rt.ID, *rt.Availability)
		}
	}
}

// Spec 004 R8: only room types that fit the guests, with or without dates.
func TestDetail_R8_OnlyRoomTypesThatFit(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Detailville")
	single := addRoom(t, tx, id, "Single", 1, "800.00", detailStart, nightly("800.00", 2), []int{1, 1})
	double := addRoom(t, tx, id, "Double", 2, "1200.00", detailStart, nightly("1200.00", 2), []int{1, 1})
	family := addRoom(t, tx, id, "Family", 4, "2000.00", detailStart, nightly("2000.00", 2), []int{1, 1})

	for _, tc := range []struct {
		guests int
		stay   *Stay
		want   []int64
	}{
		{1, nil, []int64{single, double, family}},
		{2, nil, []int64{double, family}},
		{3, stayOf(detailStart, 2), []int64{family}},
		{4, nil, []int64{family}},
		{10, nil, []int64{}},
		{10, stayOf(detailStart, 2), []int64{}},
	} {
		h := detail(t, tx, id, DetailParams{Stay: tc.stay, Guests: tc.guests})
		if h.RoomTypes == nil || !slices.Equal(roomIDs(h.RoomTypes), tc.want) {
			t.Fatalf("guests %d: rooms = %v, want %v", tc.guests, roomIDs(h.RoomTypes), tc.want)
		}
	}
}

// Spec 004 R9: available first, then total, then basePrice, then id.
func TestDetail_R9_RoomTypeOrder(t *testing.T) {
	tx := testTx(t)
	id := addDetailHotel(t, tx, "Detailville")
	// Base prices deliberately disagree with stay totals.
	pricey := addRoom(t, tx, id, "Pricey stay", 2, "500.00", detailStart, nightly("3000.00", 2), []int{1, 1})
	cheap := addRoom(t, tx, id, "Cheap stay", 2, "4000.00", detailStart, nightly("1000.00", 2), []int{1, 1})
	tieA := addRoom(t, tx, id, "Tie A", 2, "4000.00", detailStart, nightly("2000.00", 2), []int{1, 1})
	tieB := addRoom(t, tx, id, "Tie B", 2, "3000.00", detailStart, nightly("2000.00", 2), []int{1, 1})
	soldHigh := addRoom(t, tx, id, "Sold out, high base", 2, "900.00", detailStart, nightly("10.00", 2), []int{0, 0})
	soldLow := addRoom(t, tx, id, "Sold out, low base", 2, "100.00", detailStart, nightly("10.00", 2), []int{1, 0})

	h := detail(t, tx, id, DetailParams{Stay: stayOf(detailStart, 2), Guests: 1})
	want := []int64{cheap, tieB, tieA, pricey, soldLow, soldHigh}
	if got := roomIDs(h.RoomTypes); !slices.Equal(got, want) {
		t.Fatalf("with dates: %v, want %v", got, want)
	}

	h = detail(t, tx, id, DetailParams{Guests: 1})
	want = []int64{soldLow, pricey, soldHigh, tieB, cheap, tieA} // basePrice, then id
	if got := roomIDs(h.RoomTypes); !slices.Equal(got, want) {
		t.Fatalf("without dates: %v, want %v", got, want)
	}
}

// walkResults follows every search page and returns all results.
func walkResults(t *testing.T, tx pgx.Tx, raw RawQuery, now time.Time) []Result {
	t.Helper()
	var all []Result
	for pages := 0; ; pages++ {
		if pages > 100 {
			t.Fatal("too many pages")
		}
		p, err := ParseSearchParams(raw, now)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := NewRepository(tx).Search(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		rows, next, err := Page(rows, p)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, rows...)
		if next == nil {
			return all
		}
		raw.Cursor = *next
	}
}

// Spec 004 R10: search and detail agree both ways on a mixed fixture.
// Spec 020 R5: they also agree on the photo and on the from room type's perks.
func TestDetail_R10_AgreesWithSearch(t *testing.T) {
	tx := testTx(t)
	rng := rand.New(rand.NewPCG(4, 10)) // fixed seed: the same fixture every run
	cities := []string{"Agreeton", "Matchburg", "Samecity"}
	const days = 8
	hotels := map[string][]int64{}
	for h := 0; h < 30; h++ {
		city := cities[h%len(cities)]
		var id int64
		var r *float64
		if rng.IntN(5) > 0 {
			r = rating(float64(rng.IntN(101)) / 10)
		}
		if err := tx.QueryRow(context.Background(),
			`INSERT INTO hotels (name, city, stars, rating) VALUES ($1, $2, $3, $4) RETURNING id`,
			fmt.Sprintf("H%d", h), city, 1+rng.IntN(5), r).Scan(&id); err != nil {
			t.Fatal(err)
		}
		hotels[city] = append(hotels[city], id)
		if rng.IntN(4) > 0 { // spec 020 R5: some hotels have a photo, some don't
			setHotelPhoto(t, tx, id, key(fmt.Sprintf("hotel-%02d", 1+rng.IntN(24))))
		}
		for rt := rng.IntN(4); rt > 0; rt-- { // 0 to 3 room types
			prices := make([]string, days)
			free := make([]int, days)
			for n := range days {
				prices[n] = fmt.Sprintf("%d.%02d", 500+rng.IntN(5000), rng.IntN(100))
				switch k := rng.IntN(10); {
				case k == 0:
					free[n] = missing
				case k < 3:
					free[n] = 0
				default:
					free[n] = 1 + rng.IntN(5)
				}
			}
			// Base prices from a short list, so some room types share one and the id breaks the tie.
			base := []string{"500.00", "800.00", "800.00", "1200.00"}[rng.IntN(4)]
			rt := addRoom(t, tx, id, "R", 1+rng.IntN(4), base, detailStart, prices, free)
			setRoomPerks(t, tx, rt, nil, rng.IntN(2) == 0, rng.IntN(2) == 0)
		}
	}

	checked := 0
	for _, city := range cities {
		for _, st := range []struct{ offset, nights, guests int }{{0, 1, 1}, {0, 3, 2}, {2, 2, 1}, {1, 5, 3}, {5, 3, 2}} {
			in := detailStart.AddDate(0, 0, st.offset)
			out := in.AddDate(0, 0, st.nights)
			for _, sort := range []string{"", "price_asc", "price_desc"} {
				results := walkResults(t, tx, RawQuery{
					City: city, CheckIn: in.Format(dateLayout), CheckOut: out.Format(dateLayout),
					Guests: fmt.Sprint(st.guests), Sort: sort, Limit: "4",
				}, in)
				params := DetailParams{Stay: &Stay{CheckIn: in, CheckOut: out}, Guests: st.guests}

				// (a) every search result is bookable in detail at its fromPrice.
				inSearch := map[int64]bool{}
				for _, res := range results {
					inSearch[res.ID] = true
					d := detail(t, tx, res.ID, params)
					// Spec 020 R5: same photo, and the perks of detail's first room type.
					if fmt.Sprint(d.Photo) != fmt.Sprint(res.Photo) {
						t.Fatalf("%s %+v: hotel %d photo %v in search, %v in detail", city, st, res.ID, res.Photo, d.Photo)
					}
					if first := d.RoomTypes[0]; first.FreeCancellation != res.FreeCancellation || first.BreakfastIncluded != res.BreakfastIncluded {
						t.Fatalf("%s %+v: hotel %d perks %v/%v in search, first room type %d has %v/%v", city, st, res.ID,
							res.FreeCancellation, res.BreakfastIncluded, first.ID, first.FreeCancellation, first.BreakfastIncluded)
					}
					cheapest := ""
					for _, rt := range d.RoomTypes {
						if rt.Availability.Available && (cheapest == "" || lessDecimal(*rt.Availability.TotalPrice, cheapest)) {
							cheapest = *rt.Availability.TotalPrice
						}
					}
					if cheapest != res.FromPrice {
						t.Fatalf("%s %+v: hotel %d fromPrice %s, detail cheapest %q", city, st, res.ID, res.FromPrice, cheapest)
					}
					checked++
				}
				// (b) every hotel bookable in detail is somewhere in the search.
				for _, id := range hotels[city] {
					bookable := false
					for _, rt := range detail(t, tx, id, params).RoomTypes {
						bookable = bookable || rt.Availability.Available
					}
					if bookable != inSearch[id] {
						t.Fatalf("%s %+v sort %q: hotel %d bookable in detail = %v, in search = %v", city, st, sort, id, bookable, inSearch[id])
					}
				}
			}
		}
	}
	if checked < 50 {
		t.Fatalf("only %d search results checked; the fixture is too sparse to prove anything", checked)
	}
}

// lessDecimal compares two non-negative 2-decimal strings like "1234.50".
func lessDecimal(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}
