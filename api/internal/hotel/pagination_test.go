package hotel

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Spec 003 pagination tests: limit, cursors and keyset paging.

// Spec 003 R7 (and R12 for limit): default 20, accepted range 1..50.
func TestParseSearchParams_R7_LimitDefaultAndBounds(t *testing.T) {
	cases := []struct {
		limit     string
		want      int
		wantError bool
	}{
		{"", 20, false}, {"1", 1, false}, {"50", 50, false},
		{"0", 0, true}, {"51", 0, true}, {"-1", 0, true}, {"2.5", 0, true}, {"ten", 0, true},
	}
	for _, tc := range cases {
		t.Run("limit="+tc.limit, func(t *testing.T) {
			p, err := ParseSearchParams(valid(RawQuery{Limit: tc.limit}), today)
			if tc.wantError {
				if v := (*ValidationError)(nil); !errors.As(err, &v) || v.Field != "limit" {
					t.Fatalf("err = %v, want ValidationError on limit", err)
				}
				return
			}
			if err != nil || p.Limit != tc.want {
				t.Fatalf("Limit = %d, err = %v, want %d", p.Limit, err, tc.want)
			}
		})
	}
}

func rawCursor(json string) string { return base64.RawURLEncoding.EncodeToString([]byte(json)) }

// Spec 003 R11: anything this API did not produce is rejected before any query.
func TestDecodeCursor_R11_RejectsMalformed(t *testing.T) {
	cases := map[string]string{
		"too long":        strings.Repeat("a", 257),
		"bad base64":      "!!!not-base64!!!",
		"bad JSON":        rawCursor(`{"v":1,`),
		"version 2":       rawCursor(`{"v":2,"k":"-8.0","id":5,"f":"abc"}`),
		"missing version": rawCursor(`{"k":"-8.0","id":5,"f":"abc"}`),
		"missing key":     rawCursor(`{"v":1,"id":5,"f":"abc"}`),
		"missing id":      rawCursor(`{"v":1,"k":"-8.0","f":"abc"}`),
		"missing search":  rawCursor(`{"v":1,"k":"-8.0","id":5}`),
		"key abc":         rawCursor(`{"v":1,"k":"abc","id":5,"f":"abc"}`),
		"key NaN":         rawCursor(`{"v":1,"k":"NaN","id":5,"f":"abc"}`),
		"key Infinity":    rawCursor(`{"v":1,"k":"Infinity","id":5,"f":"abc"}`),
		"key 3 decimals":  rawCursor(`{"v":1,"k":"1.005","id":5,"f":"abc"}`),
		"id 0":            rawCursor(`{"v":1,"k":"-8.0","id":0,"f":"abc"}`),
		"id not a number": rawCursor(`{"v":1,"k":"-8.0","id":"5","f":"abc"}`),
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, ok := decodeCursor(c); ok {
				t.Fatalf("decodeCursor(%q) ok, want rejected", c)
			}
			_, err := ParseSearchParams(valid(RawQuery{Cursor: c}), today)
			if v := (*ValidationError)(nil); !errors.As(err, &v) || v.Field != "cursor" {
				t.Fatalf("err = %v, want ValidationError on cursor", err)
			}
		})
	}
	// And a real one round-trips.
	p, _ := ParseSearchParams(valid(RawQuery{}), today)
	got, _, ok := decodeCursor(EncodeCursor(Cursor{Key: "-8.5", ID: 42}, p))
	if !ok || got != (Cursor{Key: "-8.5", ID: 42}) {
		t.Fatalf("round trip = %+v, %v", got, ok)
	}
}

// Spec 003 R10: a cursor only works for the search that produced it. Changing
// limit is allowed; equivalent spellings of the same search are the same search.
func TestParseSearchParams_R10_CursorBoundToSearch(t *testing.T) {
	orig := RawQuery{City: "Bangkok", CheckIn: "2027-01-10", CheckOut: "2027-01-13", Guests: "2",
		MinPrice: "1000", MaxPrice: "5000", Stars: "4,5", MinRating: "7", Sort: "price_asc", Limit: "10"}
	p, err := ParseSearchParams(orig, today)
	if err != nil {
		t.Fatal(err)
	}
	cursor := EncodeCursor(Cursor{Key: "4200.00", ID: 7}, p)

	change := map[string]func(r *RawQuery){
		"city":      func(r *RawQuery) { r.City = "Phuket" },
		"checkIn":   func(r *RawQuery) { r.CheckIn = "2027-01-11" },
		"checkOut":  func(r *RawQuery) { r.CheckOut = "2027-01-14" },
		"guests":    func(r *RawQuery) { r.Guests = "3" },
		"minPrice":  func(r *RawQuery) { r.MinPrice = "" },
		"maxPrice":  func(r *RawQuery) { r.MaxPrice = "6000" },
		"stars":     func(r *RawQuery) { r.Stars = "5" },
		"minRating": func(r *RawQuery) { r.MinRating = "8" },
		"sort":      func(r *RawQuery) { r.Sort = "price_desc" },
	}
	for name, mutate := range change {
		t.Run("changed "+name, func(t *testing.T) {
			r := orig
			r.Cursor = cursor
			mutate(&r)
			_, err := ParseSearchParams(r, today)
			if v := (*ValidationError)(nil); !errors.As(err, &v) || v.Field != "cursor" {
				t.Fatalf("err = %v, want ValidationError on cursor", err)
			}
		})
	}

	same := map[string]func(r *RawQuery){
		"limit changed":       func(r *RawQuery) { r.Limit = "50" },
		"city case and space": func(r *RawQuery) { r.City = "  BANGKOK " },
		"price spelling":      func(r *RawQuery) { r.MinPrice = "1000.00" },
		"stars order and dup": func(r *RawQuery) { r.Stars = "5,4,5" },
		"rating spelling":     func(r *RawQuery) { r.MinRating = "7.0" },
	}
	for name, mutate := range same {
		t.Run(name, func(t *testing.T) {
			r := orig
			r.Cursor = cursor
			mutate(&r)
			got, err := ParseSearchParams(r, today)
			if err != nil || got.After == nil || got.After.ID != 7 {
				t.Fatalf("After = %+v, err = %v, want the cursor accepted", got.After, err)
			}
		})
	}

	// Omitting sort and sending the default explicitly are the same search.
	def, _ := ParseSearchParams(valid(RawQuery{}), today)
	r := valid(RawQuery{Sort: "rating", Cursor: EncodeCursor(Cursor{Key: "-9.0", ID: 1}, def)})
	if _, err := ParseSearchParams(r, today); err != nil {
		t.Fatalf("explicit default sort: %v", err)
	}
}

// walk follows nextCursor from the first page to the last, the way a client
// would: through the encoded cursor string and ParseSearchParams.
func walk(t *testing.T, tx pgx.Tx, raw RawQuery, now time.Time) (all []int64, pages int) {
	t.Helper()
	for {
		p, err := ParseSearchParams(raw, now)
		if err != nil {
			t.Fatalf("page %d: %v", pages+1, err)
		}
		rows, err := NewRepository(tx).Search(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) > p.Limit+1 {
			t.Fatalf("page %d: Search returned %d rows, want at most limit+1 = %d", pages+1, len(rows), p.Limit+1)
		}
		rows, next, err := Page(rows, p)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		if len(rows) > p.Limit {
			t.Fatalf("page %d has %d rows, limit %d", pages, len(rows), p.Limit)
		}
		all = append(all, ids(rows)...)
		if next == nil {
			return all, pages
		}
		if len(rows) == 0 {
			t.Fatal("empty page with a nextCursor")
		}
		raw.Cursor = *next
		if pages > 100 {
			t.Fatal("too many pages: cursor is not advancing")
		}
	}
}

// pagingFixture adds 11 hotels with tied ratings and prices and one unrated.
func pagingFixture(t *testing.T, tx pgx.Tx, city string, start time.Time) {
	t.Helper()
	ratings := []*float64{rating(9), rating(9), rating(8.5), rating(6.0), rating(6.4), nil, rating(9), rating(7), rating(7), rating(10), rating(0)}
	prices := []string{"900.00", "900.00", "10000.00", "5000.00", "900.00", "5000.00", "1200.50", "1200.50", "88.00", "10000.00", "900.00"}
	for i := range ratings {
		addRatedHotel(t, tx, city, 4, ratings[i], prices[i], start, 2)
	}
}

// Spec 003 R9: following nextCursor to the end returns every hotel exactly
// once, in the same order as one big page, for every sort and page size.
func TestSearch_R9_WalkingPagesReturnsEachHotelOnce(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2031, 6, 1, 0, 0, 0, 0, time.UTC)
	now := start.AddDate(0, 0, -1)
	pagingFixture(t, tx, "Pageville", start)

	for _, sort := range []string{"rating", "price_asc", "price_desc"} {
		base := RawQuery{City: "Pageville", CheckIn: "2031-06-01", CheckOut: "2031-06-03", Guests: "2", Sort: sort, Limit: "50"}
		want, _ := walk(t, tx, base, now)
		if len(want) != 11 {
			t.Fatalf("%s: one page has %d hotels, want 11", sort, len(want))
		}
		for _, limit := range []int{1, 2, 7, 50} {
			t.Run(fmt.Sprintf("%s/limit=%d", sort, limit), func(t *testing.T) {
				raw := base
				raw.Limit = fmt.Sprint(limit)
				got, pages := walk(t, tx, raw, now)
				if !slices.Equal(got, want) {
					t.Fatalf("paged = %v\none page = %v", got, want)
				}
				if wantPages := (11 + limit - 1) / limit; pages != wantPages {
					t.Fatalf("pages = %d, want %d", pages, wantPages)
				}
			})
		}
	}
}

// Spec 003 R8: nextCursor only when more hotels follow. Exactly `limit`
// matches is one page, because the extra row is not there.
func TestSearch_R8_NextCursorOnlyWhenMore(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2031, 6, 10, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		addRatedHotel(t, tx, "Nextville", 4, rating(8), "100.00", start, 1)
	}
	for _, tc := range []struct {
		limit    int
		wantNext bool
	}{{2, true}, {3, false}, {10, false}} {
		p := stayParams("Nextville", start, 1)
		p.Limit = tc.limit
		rows, err := NewRepository(tx).Search(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		page, next, err := Page(rows, p)
		if err != nil {
			t.Fatal(err)
		}
		if (next != nil) != tc.wantNext || len(page) != min(tc.limit, 3) {
			t.Errorf("limit %d: %d rows, next %v; want %d rows, next %v", tc.limit, len(page), next != nil, min(tc.limit, 3), tc.wantNext)
		}
	}
}

// Spec 003 R7: limit is respected by the query.
func TestSearch_R7_LimitRespected(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2031, 6, 20, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 6; i++ {
		addRatedHotel(t, tx, "Limitville", 4, rating(8), "100.00", start, 1)
	}
	p := stayParams("Limitville", start, 1)
	p.Limit = 4
	if got := searchWith(t, tx, p); len(got) != 4 {
		t.Fatalf("got %d hotels, want 4", len(got))
	}
}

// Spec 003 R8: Page never hands out a cursor the API would reject, and a
// hand-built SearchParams with Limit 0 uses the default instead of crashing.
func TestPage_R8_SafeOnBadInput(t *testing.T) {
	p := SearchParams{} // Limit 0
	rows := make([]Result, defaultLimit+1)
	for i := range rows {
		rows[i] = Result{ID: int64(i + 1), SortKey: "-8.0"}
	}
	got, next, err := Page(rows, p)
	if err != nil || len(got) != defaultLimit || next == nil {
		t.Fatalf("Limit 0: %d rows, next %v, err %v; want %d rows and a cursor", len(got), next, err, defaultLimit)
	}
	rows[defaultLimit-1].SortKey = "" // a searcher that didn't fill the key
	if _, _, err := Page(rows, p); err == nil {
		t.Fatal("want an error for a row without a sort key")
	}
}
