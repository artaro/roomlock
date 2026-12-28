package hotel

import (
	"errors"
	"testing"
	"time"
)

var today = time.Date(2027, 1, 10, 15, 0, 0, 0, time.UTC)

// Spec 002 R10: every invalid input is rejected with the field it concerns.
func TestParseSearchParams_R10_Validation(t *testing.T) {
	tests := []struct {
		name      string
		city      string
		in, out   string
		guests    string
		wantField string // empty means valid
	}{
		{"valid", "Bangkok", "2027-01-10", "2027-01-12", "2", ""},
		{"city required", "  ", "2027-01-10", "2027-01-12", "2", "city"},
		{"NUL in city", "a\x00b", "2027-01-10", "2027-01-12", "2", "city"},
		{"city is only a NUL", "\x00", "2027-01-10", "2027-01-12", "2", "city"},
		{"city is not UTF-8", "a\xffb", "2027-01-10", "2027-01-12", "2", "city"},
		{"non-ASCII city is fine", "Orléans", "2027-01-10", "2027-01-12", "2", ""},
		{"bad check-in", "Bangkok", "10/01/2027", "2027-01-12", "2", "checkIn"},
		{"impossible check-in date", "Bangkok", "2027-02-30", "2027-03-02", "2", "checkIn"},
		{"impossible check-out date", "Bangkok", "2027-02-27", "2027-02-30", "2", "checkOut"},
		{"check-in today is allowed", "Bangkok", "2027-01-10", "2027-01-11", "1", ""},
		{"bad check-out", "Bangkok", "2027-01-10", "soon", "2", "checkOut"},
		{"check-in in the past", "Bangkok", "2027-01-09", "2027-01-12", "2", "checkIn"},
		{"zero nights", "Bangkok", "2027-01-12", "2027-01-12", "2", "checkOut"},
		{"check-out before check-in", "Bangkok", "2027-01-12", "2027-01-11", "2", "checkOut"},
		{"31 nights is too long", "Bangkok", "2027-01-10", "2027-02-10", "2", "checkOut"},
		{"30 nights is fine", "Bangkok", "2027-01-10", "2027-02-09", "2", ""},
		{"zero guests", "Bangkok", "2027-01-10", "2027-01-12", "0", "guests"},
		{"too many guests", "Bangkok", "2027-01-10", "2027-01-12", "11", "guests"},
		{"guests not a number", "Bangkok", "2027-01-10", "2027-01-12", "two", "guests"},
		{"guests not whole", "Bangkok", "2027-01-10", "2027-01-12", "2.5", "guests"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := ParseSearchParams(RawQuery{City: tc.city, CheckIn: tc.in, CheckOut: tc.out, Guests: tc.guests}, today)
			if tc.wantField == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if p.Nights() < 1 {
					t.Fatalf("Nights() = %d, want >= 1", p.Nights())
				}
				return
			}
			var v *ValidationError
			ok := errors.As(err, &v)
			if !ok {
				t.Fatalf("err = %v, want *ValidationError", err)
			}
			if v.Field != tc.wantField {
				t.Fatalf("field = %q, want %q", v.Field, tc.wantField)
			}
		})
	}
}

// Spec 002 R4: surrounding spaces in the city are ignored.
func TestParseSearchParams_R4_TrimsCity(t *testing.T) {
	p, err := ParseSearchParams(RawQuery{City: "  Bangkok ", CheckIn: "2027-01-10", CheckOut: "2027-01-12", Guests: "2"}, today)
	if err != nil {
		t.Fatal(err)
	}
	if p.City != "Bangkok" {
		t.Fatalf("City = %q, want %q", p.City, "Bangkok")
	}
}
