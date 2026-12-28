// Package hotel contains hotel search: request validation, the result shape,
// and the Postgres query that finds hotels with rooms available for a stay.
package hotel

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	dateLayout   = "2006-01-02"
	maxNights    = 30
	maxGuests    = 10
	maxStarsList = 5
	defaultLimit = 20
	maxLimit     = 50
)

// Sort is a validated sort order. Only these values ever reach SQL, so the
// user's text never becomes part of a query (spec 003, "safe dynamic ordering").
type Sort string

const (
	SortRating    Sort = "rating" // default: best rated first, unrated last
	SortPriceAsc  Sort = "price_asc"
	SortPriceDesc Sort = "price_desc"
)

var (
	// Up to 10 digits before the point and 2 after (NUMERIC(12,2)).
	priceRe = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,2})?$`)
	// 0 to 10 with at most one decimal place.
	ratingRe = regexp.MustCompile(`^(10(\.0)?|[0-9](\.[0-9])?)$`)
)

// RawQuery holds the query-string values exactly as received. Empty means
// omitted (spec 003 R13).
type RawQuery struct {
	City, CheckIn, CheckOut, Guests string
	MinPrice, MaxPrice              string
	Stars                           string // comma-separated, e.g. "4,5"
	MinRating                       string
	Sort                            string
	Limit                           string
	Cursor                          string // meta.nextCursor of the previous page
}

// SearchParams is a validated hotel search request.
type SearchParams struct {
	City     string
	CheckIn  time.Time // first night of the stay
	CheckOut time.Time // day the guest leaves (not a night that is booked)
	Guests   int
	// Optional filters (spec 003). nil means "no filter". Prices and the
	// rating stay decimal strings, normalized ("4000" -> "4000.00"), so no
	// float rounding happens before Postgres casts them to numeric.
	MinPrice  *string
	MaxPrice  *string
	Stars     []int // sorted, no duplicates; never an empty non-nil slice (R13)
	MinRating *string
	Sort      Sort
	Limit     int     // page size, 1..50 (R7)
	After     *Cursor // nil = first page (R9)
}

// Nights is the number of nights between check-in and check-out.
func (p SearchParams) Nights() int {
	return int(p.CheckOut.Sub(p.CheckIn).Hours() / 24)
}

// ValidationError is returned for bad input, so the HTTP layer can answer 400.
type ValidationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string { return fmt.Sprintf("%s: %s", e.Field, e.Message) }

// IsValidationError reports whether err is (or wraps) a ValidationError.
func IsValidationError(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// ParseSearchParams turns raw query-string values into SearchParams.
// `today` is passed in, rather than read from the clock, so tests are deterministic.
func ParseSearchParams(raw RawQuery, today time.Time) (SearchParams, error) {
	city := strings.TrimSpace(raw.City)
	if city == "" {
		return SearchParams{}, &ValidationError{"city", "is required"}
	}
	// Postgres refuses both in a text value, which would turn bad input into a 500.
	if !utf8.ValidString(city) || strings.ContainsRune(city, 0) {
		return SearchParams{}, &ValidationError{"city", "must be valid UTF-8 text without NUL characters"}
	}

	stay, err := parseStay(raw.CheckIn, raw.CheckOut, today)
	if err != nil {
		return SearchParams{}, err
	}
	guests, err := parseGuests(raw.Guests)
	if err != nil {
		return SearchParams{}, err
	}
	p := SearchParams{City: city, CheckIn: stay.CheckIn, CheckOut: stay.CheckOut, Guests: guests, Sort: SortRating, Limit: defaultLimit}

	if err := parseFilters(raw, &p); err != nil {
		return SearchParams{}, err
	}

	if raw.Limit != "" {
		n, err := strconv.Atoi(raw.Limit)
		if err != nil || n < 1 || n > maxLimit {
			return SearchParams{}, &ValidationError{"limit", fmt.Sprintf("must be a whole number from 1 to %d", maxLimit)}
		}
		p.Limit = n
	}

	// Last, because the cursor must match the search described by everything above.
	if raw.Cursor != "" {
		c, fp, ok := decodeCursor(raw.Cursor)
		if !ok {
			return SearchParams{}, &ValidationError{"cursor", "is not a valid cursor; send meta.nextCursor back unchanged"}
		}
		if fp != fingerprint(p) {
			return SearchParams{}, &ValidationError{"cursor", "belongs to a different search; start again without a cursor"}
		}
		p.After = &c
	}
	return p, nil
}

// Stay is a validated check-in and check-out pair (half-open: the check-out
// day is not a night of the stay).
type Stay struct {
	CheckIn, CheckOut time.Time
}

// Nights is the number of nights in the stay.
func (s Stay) Nights() int { return int(s.CheckOut.Sub(s.CheckIn).Hours() / 24) }

// The rules below are shared by search (spec 002 R10) and hotel detail
// (spec 004 R7), so the two endpoints can never disagree about what a valid
// stay is.

// parseDate checks one YYYY-MM-DD value; impossible dates like 2027-02-30 fail.
func parseDate(field, value string) (time.Time, error) {
	d, err := time.Parse(dateLayout, value)
	if err != nil {
		return time.Time{}, &ValidationError{field, "must be a date like 2027-01-31"}
	}
	return d, nil
}

// checkStayRange applies the rules about a pair of valid dates.
func checkStayRange(in, out, today time.Time) (Stay, error) {
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if in.Before(today) {
		return Stay{}, &ValidationError{"checkIn", "cannot be in the past"}
	}
	if !out.After(in) {
		return Stay{}, &ValidationError{"checkOut", "must be after checkIn"}
	}
	stay := Stay{CheckIn: in, CheckOut: out}
	if stay.Nights() > maxNights {
		return Stay{}, &ValidationError{"checkOut", fmt.Sprintf("stay cannot be longer than %d nights", maxNights)}
	}
	return stay, nil
}

// ParseStay validates a required check-in and check-out pair. Room holds
// (spec 009 R2) use it so search, hotel detail and holds share one rule.
func ParseStay(checkIn, checkOut string, today time.Time) (Stay, error) {
	return parseStay(checkIn, checkOut, today)
}

// parseStay validates a required check-in and check-out pair.
func parseStay(checkIn, checkOut string, today time.Time) (Stay, error) {
	in, err := parseDate("checkIn", checkIn)
	if err != nil {
		return Stay{}, err
	}
	out, err := parseDate("checkOut", checkOut)
	if err != nil {
		return Stay{}, err
	}
	return checkStayRange(in, out, today)
}

// parseGuests validates guests; omitted means 1 (spec 002 R9).
func parseGuests(raw string) (int, error) {
	if raw == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxGuests {
		return 0, &ValidationError{"guests", fmt.Sprintf("must be a whole number from 1 to %d", maxGuests)}
	}
	return n, nil
}

// parseFilters validates the optional spec 003 parameters (R12, R13).
func parseFilters(raw RawQuery, p *SearchParams) error {
	var minCents, maxCents int64
	if raw.MinPrice != "" {
		s, cents, ok := normalizePrice(raw.MinPrice)
		if !ok {
			return &ValidationError{"minPrice", "must be an amount like 1500 or 1500.50"}
		}
		p.MinPrice, minCents = &s, cents
	}
	if raw.MaxPrice != "" {
		s, cents, ok := normalizePrice(raw.MaxPrice)
		if !ok {
			return &ValidationError{"maxPrice", "must be an amount like 1500 or 1500.50"}
		}
		p.MaxPrice, maxCents = &s, cents
	}
	if p.MinPrice != nil && p.MaxPrice != nil && minCents > maxCents {
		return &ValidationError{"maxPrice", "must not be less than minPrice"}
	}

	if raw.Stars != "" {
		parts := strings.Split(raw.Stars, ",")
		if len(parts) > maxStarsList {
			return &ValidationError{"stars", fmt.Sprintf("can list at most %d values", maxStarsList)}
		}
		seen := map[int]bool{}
		for _, part := range parts {
			n, err := strconv.Atoi(part)
			if err != nil || n < 1 || n > 5 {
				return &ValidationError{"stars", "must be numbers from 1 to 5, separated by commas"}
			}
			if !seen[n] {
				seen[n] = true
				p.Stars = append(p.Stars, n)
			}
		}
		sort.Ints(p.Stars)
	}

	if raw.MinRating != "" {
		if !ratingRe.MatchString(raw.MinRating) {
			return &ValidationError{"minRating", "must be a number from 0 to 10 with at most 1 decimal place"}
		}
		s := raw.MinRating
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		p.MinRating = &s
	}

	switch Sort(raw.Sort) {
	case "":
		// default stays SortRating (R6)
	case SortRating, SortPriceAsc, SortPriceDesc:
		p.Sort = Sort(raw.Sort)
	default:
		return &ValidationError{"sort", "must be one of rating, price_asc, price_desc"}
	}
	return nil
}

// normalizePrice checks a price and returns it with exactly 2 decimals,
// plus its value in cents for comparing min and max without floats.
func normalizePrice(s string) (string, int64, bool) {
	if !priceRe.MatchString(s) {
		return "", 0, false
	}
	whole, frac, _ := strings.Cut(s, ".")
	frac = (frac + "00")[:2]
	w, _ := strconv.ParseInt(whole, 10, 64) // at most 10 digits: fits
	f, _ := strconv.ParseInt(frac, 10, 64)
	return strconv.FormatInt(w, 10) + "." + frac, w*100 + f, true
}

// Result is one hotel in the search results.
type Result struct {
	ID     int64    `json:"id"`
	Name   string   `json:"name"`
	City   string   `json:"city"`
	Stars  int      `json:"stars"`
	Rating *float64 `json:"rating"`
	// FromPrice is the cheapest total price for the whole stay among room
	// types that fit the guests. It is a decimal string ("4200.00") so money
	// never goes through floating point.
	FromPrice string `json:"fromPrice"`

	// Photo is null when the hotel has no photo key (spec 020 R2).
	Photo *Photo `json:"photo"`
	// The perks of the room type that sets FromPrice (spec 020 R4).
	FreeCancellation  bool `json:"freeCancellation"`
	BreakfastIncluded bool `json:"breakfastIncluded"`

	// SortKey is this row's position in the sort order, as exact decimal
	// text, used to build the next-page cursor. Never sent as JSON.
	SortKey string `json:"-"`
}

// pageSize is p.Limit, or the default when a caller built SearchParams by
// hand and left it at 0.
func (p SearchParams) pageSize() int {
	if p.Limit < 1 {
		return defaultLimit
	}
	return p.Limit
}
