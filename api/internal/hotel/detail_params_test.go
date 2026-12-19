package hotel

import (
	"errors"
	"testing"
)

// Spec 004 R6: the dates come as a pair, and each given value's format is
// checked before the pair.
func TestParseDetailParams_R6_DatesComeAsAPair(t *testing.T) {
	tests := []struct {
		name      string
		raw       DetailRaw
		wantField string // empty means valid
		wantStay  bool
	}{
		{"no dates", DetailRaw{}, "", false},
		{"empty values count as not given", DetailRaw{CheckIn: "", CheckOut: "", Guests: ""}, "", false},
		{"both dates", DetailRaw{CheckIn: "2027-01-10", CheckOut: "2027-01-12"}, "", true},
		{"only checkIn", DetailRaw{CheckIn: "2027-01-10"}, "checkOut", false},
		{"only checkOut", DetailRaw{CheckOut: "2027-01-12"}, "checkIn", false},
		{"bad checkIn alone is a format error", DetailRaw{CheckIn: "abc"}, "checkIn", false},
		{"bad checkOut alone is a format error", DetailRaw{CheckOut: "abc"}, "checkOut", false},
		{"guests without dates", DetailRaw{Guests: "3"}, "", false},
		{"bad guests without dates", DetailRaw{Guests: "0"}, "guests", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := ParseDetailParams(tc.raw, today)
			if tc.wantField == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if (p.Stay != nil) != tc.wantStay {
					t.Fatalf("Stay = %+v, want present=%v", p.Stay, tc.wantStay)
				}
				if (p.Nights() != nil) != tc.wantStay {
					t.Fatalf("Nights() = %v, want present=%v", p.Nights(), tc.wantStay)
				}
				return
			}
			var v *ValidationError
			ok := errors.As(err, &v)
			if !ok || v.Field != tc.wantField {
				t.Fatalf("err = %v, want a ValidationError on %q", err, tc.wantField)
			}
		})
	}
	p, err := ParseDetailParams(DetailRaw{}, today)
	if err != nil || p.Guests != 1 {
		t.Fatalf("guests default = %d (err %v), want 1", p.Guests, err)
	}
}

// Spec 004 R7: every date and guests case gives the same field and message
// through the detail parser as through search.
func TestParseDetailParams_R7_SameValidationAsSearch(t *testing.T) {
	cases := []struct{ in, out, guests string }{
		{"2027-01-10", "2027-01-12", "2"},
		{"10/01/2027", "2027-01-12", "2"},
		{"2027-02-30", "2027-03-02", "2"},
		{"2027-02-27", "2027-02-30", "2"},
		{"2027-01-10", "2027-01-11", "1"},
		{"2027-01-10", "soon", "2"},
		{"2027-01-09", "2027-01-12", "2"},
		{"2027-01-12", "2027-01-12", "2"},
		{"2027-01-12", "2027-01-11", "2"},
		{"2027-01-10", "2027-02-10", "2"},
		{"2027-01-10", "2027-02-09", "2"},
		{"2027-01-10", "2027-01-12", "0"},
		{"2027-01-10", "2027-01-12", "11"},
		{"2027-01-10", "2027-01-12", "two"},
		{"2027-01-10", "2027-01-12", "2.5"},
		{"2027-01-10", "2027-01-12", ""},
		{"bad", "worse", "0"}, // first error wins in both
	}
	for _, c := range cases {
		sp, serr := ParseSearchParams(RawQuery{City: "Bangkok", CheckIn: c.in, CheckOut: c.out, Guests: c.guests}, today)
		dp, derr := ParseDetailParams(DetailRaw{CheckIn: c.in, CheckOut: c.out, Guests: c.guests}, today)
		if (serr == nil) != (derr == nil) {
			t.Fatalf("%+v: search err %v, detail err %v", c, serr, derr)
		}
		if serr != nil {
			var s, d *ValidationError
			if !errors.As(serr, &s) || !errors.As(derr, &d) {
				t.Fatalf("%+v: search %v, detail %v, want two *ValidationError", c, serr, derr)
			}
			if *s != *d {
				t.Fatalf("%+v: search %+v, detail %+v", c, *s, *d)
			}
			continue
		}
		if dp.Stay.CheckIn != sp.CheckIn || dp.Stay.CheckOut != sp.CheckOut || dp.Guests != sp.Guests || *dp.Nights() != sp.Nights() {
			t.Fatalf("%+v: search %+v, detail %+v", c, sp, dp)
		}
	}
}
