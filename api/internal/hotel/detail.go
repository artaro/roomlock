package hotel

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Hotel detail (spec 004): one hotel with its room types and, when dates are
// given, per-room-type availability for the stay.

// ErrNotFound means no hotel has the requested id. The HTTP layer maps it to
// 404 (spec 004 R2).
var ErrNotFound = errors.New("hotel not found")

// idRe allows exactly one spelling per id: no sign, no leading zero (R3).
var idRe = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)

// ParseID validates the {id} path segment. 19 digits can still overflow
// int64, which ParseInt reports (R3).
func ParseID(raw string) (int64, error) {
	if idRe.MatchString(raw) {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return id, nil
		}
	}
	return 0, &ValidationError{"id", "must be a positive whole number, like 42"}
}

// DetailRaw holds the detail query-string values exactly as received.
// Empty means not given (R5).
type DetailRaw struct {
	CheckIn, CheckOut, Guests string
}

// DetailParams is a validated hotel detail request.
type DetailParams struct {
	Stay   *Stay // nil when no dates were given (R5)
	Guests int   // default 1, applies with or without dates (R8)
}

// Nights is the length of the stay, or nil without dates (meta.nights, R5).
func (p DetailParams) Nights() *int {
	if p.Stay == nil {
		return nil
	}
	n := p.Stay.Nights()
	return &n
}

// ParseDetailParams validates the optional stay and guests, with the same
// rules and messages as search (R7). Order (R6): each given date's format,
// then the pair, then the range rules; guests after the dates, as in search.
func ParseDetailParams(raw DetailRaw, today time.Time) (DetailParams, error) {
	var p DetailParams
	var in, out time.Time
	var err error
	if raw.CheckIn != "" {
		if in, err = parseDate("checkIn", raw.CheckIn); err != nil {
			return DetailParams{}, err
		}
	}
	if raw.CheckOut != "" {
		if out, err = parseDate("checkOut", raw.CheckOut); err != nil {
			return DetailParams{}, err
		}
	}
	switch {
	case raw.CheckIn != "" && raw.CheckOut == "":
		return DetailParams{}, &ValidationError{"checkOut", "is required when checkIn is given"}
	case raw.CheckIn == "" && raw.CheckOut != "":
		return DetailParams{}, &ValidationError{"checkIn", "is required when checkOut is given"}
	case raw.CheckIn != "":
		stay, err := checkStayRange(in, out, today)
		if err != nil {
			return DetailParams{}, err
		}
		p.Stay = &stay
	}
	if p.Guests, err = parseGuests(raw.Guests); err != nil {
		return DetailParams{}, err
	}
	return p, nil
}

// HotelDetail is the body of GET /hotels/{id} (R1).
type HotelDetail struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	City        string     `json:"city"`
	Stars       int        `json:"stars"`
	Rating      *float64   `json:"rating"`
	Description string     `json:"description"`
	Lat         *float64   `json:"lat"` // null when unknown
	Lng         *float64   `json:"lng"`
	Photo       *Photo     `json:"photo"`     // null without a photo key (spec 020 R2)
	RoomTypes   []RoomType `json:"roomTypes"` // never null (R8)
}

// RoomType is one bookable kind of room in a hotel.
type RoomType struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Capacity  int    `json:"capacity"`
	BasePrice string `json:"basePrice"`
	Photo     *Photo `json:"photo"`
	// Perks of the room type, with or without dates (spec 020 R3).
	FreeCancellation  bool          `json:"freeCancellation"`
	BreakfastIncluded bool          `json:"breakfastIncluded"`
	Availability      *Availability `json:"availability"` // null without dates (R5)
}

// Availability of one room type for the requested stay (R4).
type Availability struct {
	Available  bool    `json:"available"`
	RoomsLeft  int     `json:"roomsLeft"`
	TotalPrice *string `json:"totalPrice"`
}

const hotelSQL = `
SELECT id, name, city, stars, rating::float8, description, lat, lng, photo_key
FROM hotels WHERE id = $1`

// How the room query works (spec 004, section 6):
//   - LEFT JOIN keeps room types with missing inventory rows, so a sold-out
//     room type is listed as unavailable instead of vanishing (R4).
//   - available: the count of nights with a free room equals the stay length,
//     the same rule as search (002 R2, R3), so the two can't disagree (R10).
//   - rooms_left: the smallest number of free rooms on any night, because the
//     guest needs a room every night (the bottleneck night).
//   - total_price is nulled when unavailable; otherwise SUM would add up only
//     the nights that happen to have rows.
//   - Without dates $2 and $3 are NULL, so no inventory joins, $5 is 0,
//     available is (0 = 0) and the order falls through to base_price, id (R9).
//     Go then drops the meaningless availability (R5).
//   - The text column is named base_price_text on purpose: "base_price::text"
//     would keep the name base_price, and ORDER BY would then sort the text
//     ("500.00" after "4000.00"), the same trap as search's cursor_key.
const roomTypesSQL = `
WITH rooms AS (
    SELECT rt.id, rt.name, rt.capacity, rt.base_price,
           rt.photo_key, rt.free_cancellation, rt.breakfast_included,
           COUNT(i.night) FILTER (WHERE i.total - i.held - i.booked > 0) = $5 AS available,
           MIN(i.total - i.held - i.booked) AS min_free,
           SUM(i.price)                     AS stay_total
    FROM room_types rt
    LEFT JOIN inventory i ON i.room_type_id = rt.id
                         AND i.night >= $2 AND i.night < $3
    WHERE rt.hotel_id = $1 AND rt.capacity >= $4
    GROUP BY rt.id
)
SELECT id, name, capacity, base_price::text AS base_price_text,
       photo_key, free_cancellation, breakfast_included, available,
       CASE WHEN available THEN COALESCE(min_free, 0) ELSE 0 END AS rooms_left,
       CASE WHEN available THEN stay_total::text END AS total_price
FROM rooms
ORDER BY available DESC,
         CASE WHEN available THEN stay_total END NULLS LAST,
         base_price, id`

// Detail returns the hotel with its room types, or ErrNotFound.
func (r *Repository) Detail(ctx context.Context, id int64, p DetailParams) (HotelDetail, error) {
	rows, err := r.db.Query(ctx, hotelSQL, id)
	if err != nil {
		return HotelDetail{}, fmt.Errorf("get hotel: %w", err)
	}
	h, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (HotelDetail, error) {
		var h HotelDetail
		var photoKey *string
		err := row.Scan(&h.ID, &h.Name, &h.City, &h.Stars, &h.Rating, &h.Description, &h.Lat, &h.Lng, &photoKey)
		h.Photo = photoFor(photoKey)
		return h, err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return HotelDetail{}, ErrNotFound
	}
	if err != nil {
		return HotelDetail{}, fmt.Errorf("scan hotel: %w", err)
	}

	var checkIn, checkOut *time.Time // nil encodes as SQL NULL
	nights := 0
	if p.Stay != nil {
		checkIn, checkOut, nights = &p.Stay.CheckIn, &p.Stay.CheckOut, p.Stay.Nights()
	}
	guests := p.Guests
	if guests < 1 {
		guests = 1
	}
	rows, err = r.db.Query(ctx, roomTypesSQL, id, checkIn, checkOut, guests, nights)
	if err != nil {
		return HotelDetail{}, fmt.Errorf("get room types: %w", err)
	}
	h.RoomTypes, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (RoomType, error) {
		var rt RoomType
		var a Availability
		var photoKey *string
		err := row.Scan(&rt.ID, &rt.Name, &rt.Capacity, &rt.BasePrice,
			&photoKey, &rt.FreeCancellation, &rt.BreakfastIncluded,
			&a.Available, &a.RoomsLeft, &a.TotalPrice)
		rt.Photo = photoFor(photoKey)
		if p.Stay != nil {
			rt.Availability = &a
		}
		return rt, err
	})
	if err != nil {
		return HotelDetail{}, fmt.Errorf("scan room types: %w", err)
	}
	if h.RoomTypes == nil {
		h.RoomTypes = []RoomType{} // R8: always an array
	}
	return h, nil
}
