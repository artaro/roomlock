package hotel

import (
	"errors"
	"testing"
)

// Spec 003 tests for the new query parameters. Integration tests for the
// query itself are in search_filters_test.go.

func valid(extra RawQuery) RawQuery {
	extra.City, extra.CheckIn, extra.CheckOut = "Bangkok", "2027-01-10", "2027-01-13"
	return extra
}

// Spec 003 R12: every invalid new parameter is a 400 on its own field.
func TestParseSearchParams_R12_Validation(t *testing.T) {
	tests := []struct {
		name      string
		raw       RawQuery
		wantField string // empty means valid
	}{
		{"all filters valid", RawQuery{MinPrice: "1000", MaxPrice: "5000.50", Stars: "4,5", MinRating: "7.5", Sort: "price_desc"}, ""},
		{"min equals max", RawQuery{MinPrice: "3000", MaxPrice: "3000.00"}, ""},
		{"largest price", RawQuery{MaxPrice: "9999999999.99"}, ""},
		{"price with 11 digits", RawQuery{MaxPrice: "10000000000"}, "maxPrice"},
		{"price with 3 decimals", RawQuery{MinPrice: "10.555"}, "minPrice"},
		{"negative price", RawQuery{MinPrice: "-5"}, "minPrice"},
		{"price not a number", RawQuery{MaxPrice: "cheap"}, "maxPrice"},
		{"price with trailing dot", RawQuery{MinPrice: "10."}, "minPrice"},
		{"min above max", RawQuery{MinPrice: "5000.01", MaxPrice: "5000"}, "maxPrice"},
		{"star out of range", RawQuery{Stars: "0,5"}, "stars"},
		{"star six", RawQuery{Stars: "6"}, "stars"},
		{"star not a number", RawQuery{Stars: "five"}, "stars"},
		{"empty star entry", RawQuery{Stars: "4,,5"}, "stars"},
		{"space after comma is rejected (OpenAPI form style has none)", RawQuery{Stars: "4, 5"}, "stars"},
		{"six star entries", RawQuery{Stars: "1,2,3,4,5,5"}, "stars"},
		{"five star entries", RawQuery{Stars: "1,2,3,4,5"}, ""},
		{"rating 10", RawQuery{MinRating: "10"}, ""},
		{"rating 0", RawQuery{MinRating: "0"}, ""},
		{"rating above 10", RawQuery{MinRating: "10.5"}, "minRating"},
		{"rating two decimals", RawQuery{MinRating: "7.55"}, "minRating"},
		{"rating negative", RawQuery{MinRating: "-1"}, "minRating"},
		{"unknown sort", RawQuery{Sort: "name"}, "sort"},
		{"sort injection attempt", RawQuery{Sort: "rating; DROP TABLE hotels"}, "sort"},
		{"sort is case-sensitive", RawQuery{Sort: "PRICE_ASC"}, "sort"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseSearchParams(valid(tc.raw), today)
			if tc.wantField == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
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

// Spec 003 R12 (design): values are normalized so SQL and the cursor
// fingerprint see one spelling per value.
func TestParseSearchParams_R12_Normalizes(t *testing.T) {
	p, err := ParseSearchParams(valid(RawQuery{MinPrice: "0400", MaxPrice: "5000.5", Stars: "5,4,5", MinRating: "7"}), today)
	if err != nil {
		t.Fatal(err)
	}
	if deref(p.MinPrice) != "400.00" || deref(p.MaxPrice) != "5000.50" {
		t.Errorf("prices = %s, %s, want 400.00, 5000.50", deref(p.MinPrice), deref(p.MaxPrice))
	}
	if len(p.Stars) != 2 || p.Stars[0] != 4 || p.Stars[1] != 5 {
		t.Errorf("stars = %v, want [4 5]", p.Stars)
	}
	if deref(p.MinRating) != "7.0" {
		t.Errorf("minRating = %s, want 7.0", deref(p.MinRating))
	}
}

// deref shows a nil filter as "<nil>" so a failing test reports instead of panicking.
func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// Spec 003 R13: present-but-empty parameters mean "no filter".
func TestParseSearchParams_R13_EmptyMeansOmitted(t *testing.T) {
	p, err := ParseSearchParams(valid(RawQuery{Guests: "", MinPrice: "", MaxPrice: "", Stars: "", MinRating: "", Sort: ""}), today)
	if err != nil {
		t.Fatal(err)
	}
	if p.MinPrice != nil || p.MaxPrice != nil || p.MinRating != nil {
		t.Errorf("filters = %v %v %v, want all nil", p.MinPrice, p.MaxPrice, p.MinRating)
	}
	if p.Stars != nil { // an empty non-nil slice would become '{}' in SQL and match nothing
		t.Errorf("Stars = %#v, want nil", p.Stars)
	}
	if p.Guests != 1 || p.Sort != SortRating {
		t.Errorf("guests, sort = %d, %q, want 1, rating", p.Guests, p.Sort)
	}
}

// Spec 003 R6: omitting sort gives the spec 002 order.
func TestParseSearchParams_R6_DefaultSortIsRating(t *testing.T) {
	p, err := ParseSearchParams(valid(RawQuery{}), today)
	if err != nil {
		t.Fatal(err)
	}
	if p.Sort != SortRating {
		t.Fatalf("Sort = %q, want %q", p.Sort, SortRating)
	}
}
