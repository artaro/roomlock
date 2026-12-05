package hotel

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Spec 003 integration tests: filters and sort orders against real Postgres.

// addRatedHotel inserts a hotel with the given stars and rating (nil = unrated)
// and one room type with the same nightly price on every night.
func addRatedHotel(t *testing.T, tx pgx.Tx, city string, stars int, rating *float64, price string, start time.Time, nights int) int64 {
	t.Helper()
	var id int64
	if err := tx.QueryRow(context.Background(),
		`INSERT INTO hotels (name, city, stars, rating) VALUES ('H', $1, $2, $3) RETURNING id`,
		city, stars, rating).Scan(&id); err != nil {
		t.Fatal(err)
	}
	free := make([]int, nights)
	for i := range free {
		free[i] = 1
	}
	addRoomType(t, tx, id, 2, start, nightly(price, nights), free)
	return id
}

func rating(r float64) *float64 { return &r }
func str(s string) *string      { return &s }

func searchWith(t *testing.T, tx pgx.Tx, p SearchParams) []Result {
	t.Helper()
	if p.Limit == 0 {
		p.Limit = defaultLimit
	}
	got, err := NewRepository(tx).Search(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err = Page(got, p)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func ids(rs []Result) []int64 {
	out := []int64{}
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

func stayParams(city string, start time.Time, nights int) SearchParams {
	return SearchParams{City: city, CheckIn: start, CheckOut: start.AddDate(0, 0, nights), Guests: 2, Sort: SortRating}
}

// Spec 003 R1: the price range applies per room type, both ends inclusive,
// and fromPrice is the cheapest room type inside the range.
func TestSearch_R1_PriceRangeFiltersRoomTypes(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)
	h := addRatedHotel(t, tx, "Budgetville", 4, rating(8), "1000.00", start, 3) // total 3000.00
	addRoomType(t, tx, h, 2, start, nightly("2000.00", 3), []int{1, 1, 1})      // total 6000.00

	cases := []struct {
		name     string
		min, max *string
		want     string // fromPrice, "" = hotel excluded
	}{
		{"no filter", nil, nil, "3000.00"},
		{"min between rooms picks the dearer", str("4000.00"), nil, "6000.00"},
		{"min inclusive", str("6000.00"), nil, "6000.00"},
		{"max inclusive", nil, str("3000.00"), "3000.00"},
		{"max below cheapest excludes", nil, str("2999.99"), ""},
		{"range between rooms excludes", str("3000.01"), str("5999.99"), ""},
		{"min above all excludes", str("6000.01"), nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := stayParams("Budgetville", start, 3)
			p.MinPrice, p.MaxPrice = tc.min, tc.max
			got := searchWith(t, tx, p)
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("got %d hotels, want none", len(got))
				}
				return
			}
			if len(got) != 1 || got[0].FromPrice != tc.want {
				t.Fatalf("got %+v, want one hotel with fromPrice %s", got, tc.want)
			}
		})
	}
}

// Spec 003 R2: only hotels whose star rating is in the list.
func TestSearch_R2_StarsFilter(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2031, 3, 10, 0, 0, 0, 0, time.UTC)
	three := addRatedHotel(t, tx, "Starville", 3, rating(8), "100.00", start, 1)
	four := addRatedHotel(t, tx, "Starville", 4, rating(8), "100.00", start, 1)
	five := addRatedHotel(t, tx, "Starville", 5, rating(8), "100.00", start, 1)

	p := stayParams("Starville", start, 1)
	p.Stars = []int{3, 5}
	if got := ids(searchWith(t, tx, p)); !slices.Equal(got, []int64{three, five}) {
		t.Fatalf("stars 3,5: got %v, want %v", got, []int64{three, five})
	}
	p.Stars = nil
	if got := ids(searchWith(t, tx, p)); !slices.Equal(got, []int64{three, four, five}) {
		t.Fatalf("no star filter: got %v, want all three", got)
	}
}

// Spec 003 R3: minRating is inclusive and drops unrated hotels.
func TestSearch_R3_MinRatingExcludesUnrated(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2031, 3, 20, 0, 0, 0, 0, time.UTC)
	high := addRatedHotel(t, tx, "Rateville", 4, rating(8.5), "100.00", start, 1)
	exact := addRatedHotel(t, tx, "Rateville", 4, rating(7.0), "100.00", start, 1)
	low := addRatedHotel(t, tx, "Rateville", 4, rating(6.9), "100.00", start, 1)
	addRatedHotel(t, tx, "Rateville", 4, nil, "100.00", start, 1)

	p := stayParams("Rateville", start, 1)
	p.MinRating = str("7.0")
	if got := ids(searchWith(t, tx, p)); !slices.Equal(got, []int64{high, exact}) {
		t.Fatalf("minRating 7.0: got %v, want %v", got, []int64{high, exact})
	}
	p.MinRating = str("0.0")
	if got := ids(searchWith(t, tx, p)); !slices.Equal(got, []int64{high, exact, low}) {
		t.Fatalf("minRating 0: got %v, want every rated hotel %v", got, []int64{high, exact, low})
	}
}

// Spec 003 R4: filters combine with AND, on top of the 002 availability rules.
func TestSearch_R4_FiltersCombineWithAnd(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2031, 4, 1, 0, 0, 0, 0, time.UTC)
	pass := addRatedHotel(t, tx, "Andville", 5, rating(9), "1000.00", start, 2)
	addRatedHotel(t, tx, "Andville", 3, rating(9), "1000.00", start, 2) // fails stars
	addRatedHotel(t, tx, "Andville", 5, rating(6), "1000.00", start, 2) // fails rating
	addRatedHotel(t, tx, "Andville", 5, rating(9), "9000.00", start, 2) // fails maxPrice
	addRatedHotel(t, tx, "Andville", 5, rating(9), "400.00", start, 2)  // fails minPrice
	full := addRatedHotel(t, tx, "Andville", 5, rating(9), "1000.00", start, 1)
	_ = full // inventory for night 1 only: fails availability (002 R2)

	p := stayParams("Andville", start, 2)
	p.MinPrice, p.MaxPrice, p.Stars, p.MinRating = str("1000.00"), str("5000.00"), []int{5}, str("8.0")
	if got := ids(searchWith(t, tx, p)); !slices.Equal(got, []int64{pass}) {
		t.Fatalf("got %v, want only %d", got, pass)
	}
}

// Spec 003 R5: every sort order, ties broken by id. Ratings 6.0 and 6.4 and
// prices 900 vs 10000 would sort wrongly if the key were compared as text.
func TestSearch_R5_SortOrders(t *testing.T) {
	tx := testTx(t)
	start := time.Date(2031, 4, 10, 0, 0, 0, 0, time.UTC)
	a := addRatedHotel(t, tx, "Sortville", 4, rating(6.0), "10000.00", start, 1)
	b := addRatedHotel(t, tx, "Sortville", 4, rating(6.4), "900.00", start, 1)
	c := addRatedHotel(t, tx, "Sortville", 4, nil, "900.00", start, 1)
	d := addRatedHotel(t, tx, "Sortville", 4, rating(6.4), "5000.00", start, 1)

	cases := []struct {
		sort Sort
		want []int64
	}{
		{SortRating, []int64{b, d, a, c}},    // 6.4 (tie by id), 6.0, unrated last
		{SortPriceAsc, []int64{b, c, d, a}},  // 900 (tie by id), 5000, 10000
		{SortPriceDesc, []int64{a, d, b, c}}, // 10000, 5000, 900 (tie by id)
	}
	for _, tc := range cases {
		t.Run(string(tc.sort), func(t *testing.T) {
			p := stayParams("Sortville", start, 1)
			p.Sort = tc.sort
			if got := ids(searchWith(t, tx, p)); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Spec 003 R5: an unknown sort never falls back to another order silently.
// It fails before touching the database (nil db), so no Postgres is needed.
func TestSearch_R5_UnknownSortFails(t *testing.T) {
	p := stayParams("Anywhere", time.Date(2031, 5, 1, 0, 0, 0, 0, time.UTC), 1)
	p.Sort = Sort("PRICE_ASC")
	if _, err := NewRepository(nil).Search(context.Background(), p); err == nil {
		t.Fatal("want an error for an unknown sort")
	}
}
