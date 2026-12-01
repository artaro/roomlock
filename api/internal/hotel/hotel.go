// Package hotel contains hotel search: request validation, the result shape,
// and the Postgres query that finds hotels with rooms available for a stay.
package hotel

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	dateLayout   = "2006-01-02"
	maxNights    = 30
	maxGuests    = 10
	defaultLimit = 20
)

// SearchParams is a validated hotel search request.
type SearchParams struct {
	City     string
	CheckIn  time.Time // first night of the stay
	CheckOut time.Time // day the guest leaves (not a night that is booked)
	Guests   int
	Limit    int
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
func ParseSearchParams(city, checkIn, checkOut string, guests int, today time.Time) (SearchParams, error) {
	city = strings.TrimSpace(city)
	if city == "" {
		return SearchParams{}, &ValidationError{"city", "is required"}
	}

	in, err := time.Parse(dateLayout, checkIn)
	if err != nil {
		return SearchParams{}, &ValidationError{"checkIn", "must be a date like 2027-01-31"}
	}
	out, err := time.Parse(dateLayout, checkOut)
	if err != nil {
		return SearchParams{}, &ValidationError{"checkOut", "must be a date like 2027-01-31"}
	}

	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if in.Before(today) {
		return SearchParams{}, &ValidationError{"checkIn", "cannot be in the past"}
	}
	if !out.After(in) {
		return SearchParams{}, &ValidationError{"checkOut", "must be after checkIn"}
	}

	p := SearchParams{City: city, CheckIn: in, CheckOut: out, Guests: guests, Limit: defaultLimit}
	if p.Nights() > maxNights {
		return SearchParams{}, &ValidationError{"checkOut", fmt.Sprintf("stay cannot be longer than %d nights", maxNights)}
	}
	if guests < 1 || guests > maxGuests {
		return SearchParams{}, &ValidationError{"guests", fmt.Sprintf("must be between 1 and %d", maxGuests)}
	}
	return p, nil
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
}
