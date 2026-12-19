package hotel

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Querier is the subset of pgx used here. Both *pgxpool.Pool and pgx.Tx
// satisfy it, which lets tests run each case inside a rolled-back transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Repository reads hotels from Postgres.
type Repository struct {
	db Querier
}

// NewRepository returns a Repository backed by db.
func NewRepository(db Querier) *Repository { return &Repository{db: db} }

// How the query works (specs 002 and 003):
//  1. `stay` looks at inventory rows for the nights of the stay
//     (check_in <= night < check_out) that still have a free room, and
//     adds up the price per room type.
//  2. `matched`: a room type is bookable only if it has a free room on EVERY
//     night, so we keep room types whose count of free nights equals the stay
//     length. Optional filters are "($n IS NULL OR ...)": a filter the guest
//     didn't set is NULL and the condition is always true. The price filter
//     applies per room type, so fromPrice is the cheapest room in range.
//  3. `keyed` turns every sort order into one ascending number, so ORDER BY is
//     always "sort_key, id". The sort value is a bound parameter checked
//     against an allowlist in Go; user text is never pasted into SQL.
//  4. Keyset pagination: the next page is every row after the cursor's
//     (sort_key, id) pair. id is unique, so each row has exactly one position.
const searchSQL = `
WITH stay AS (
    SELECT i.room_type_id,
           SUM(i.price) AS total_price,
           COUNT(*)     AS free_nights
    FROM inventory i
    WHERE i.night >= $2
      AND i.night <  $3
      AND i.total - i.held - i.booked > 0
    GROUP BY i.room_type_id
),
matched AS (
    SELECT h.id, h.name, h.city, h.stars, h.rating, h.photo_key,
           MIN(s.total_price) AS from_price,
           -- The from room type's perks (spec 020 R4): the same tie-break as
           -- the hotel page's room order (004 R9), so the two pages agree (R5).
           (array_agg(rt.free_cancellation  ORDER BY s.total_price, rt.base_price, rt.id))[1] AS free_cancellation,
           (array_agg(rt.breakfast_included ORDER BY s.total_price, rt.base_price, rt.id))[1] AS breakfast_included
    FROM hotels h
    JOIN room_types rt ON rt.hotel_id = h.id AND rt.capacity >= $4
    JOIN stay s        ON s.room_type_id = rt.id AND s.free_nights = $5
    WHERE lower(h.city) = lower($1)
      AND ($6::numeric    IS NULL OR s.total_price >= $6)
      AND ($7::numeric    IS NULL OR s.total_price <= $7)
      AND ($8::smallint[] IS NULL OR h.stars = ANY ($8))
      AND ($9::numeric    IS NULL OR h.rating >= $9)
    GROUP BY h.id
),
keyed AS (
    SELECT m.*,
           CASE $10::text
               WHEN 'price_asc'  THEN  m.from_price
               WHEN 'price_desc' THEN -m.from_price
               WHEN 'rating'     THEN -COALESCE(m.rating, -1)   -- unrated last
           END AS sort_key
    FROM matched m
)
SELECT id, name, city, stars, rating::float8, from_price::text,
       photo_key, free_cancellation, breakfast_included,
       sort_key::text AS cursor_key  -- NOT named sort_key: ORDER BY would then sort the text
FROM keyed
WHERE $11::numeric IS NULL OR (sort_key, id) > ($11, $12)
ORDER BY sort_key, id
LIMIT $13`

// Search returns up to p.Limit+1 hotels (one extra, see Page) in the city with at least one room type that fits
// the guests, is free on every night of the stay and passes the filters.
func (r *Repository) Search(ctx context.Context, p SearchParams) ([]Result, error) {
	var stars []int16 // nil encodes as SQL NULL: no star filter
	for _, s := range p.Stars {
		stars = append(stars, int16(s)) //nolint:gosec // G115: ParseSearchParams keeps stars at 1 to 5
	}
	sortBy := p.Sort
	switch sortBy {
	case "":
		sortBy = SortRating
	case SortRating, SortPriceAsc, SortPriceDesc:
	default:
		// ParseSearchParams never produces this; fail loudly rather than
		// silently sorting some other way if a caller or a new constant slips.
		return nil, fmt.Errorf("search hotels: unknown sort %q", sortBy)
	}
	var afterKey *string
	var afterID *int64
	if p.After != nil {
		afterKey, afterID = &p.After.Key, &p.After.ID
	}
	// One extra row tells us whether there is a next page (see Page).
	rows, err := r.db.Query(ctx, searchSQL,
		p.City, p.CheckIn, p.CheckOut, p.Guests, p.Nights(),
		p.MinPrice, p.MaxPrice, stars, p.MinRating, string(sortBy),
		afterKey, afterID, p.pageSize()+1)
	if err != nil {
		return nil, fmt.Errorf("search hotels: %w", err)
	}
	results, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Result, error) {
		var res Result
		var photoKey *string
		err := row.Scan(&res.ID, &res.Name, &res.City, &res.Stars, &res.Rating, &res.FromPrice,
			&photoKey, &res.FreeCancellation, &res.BreakfastIncluded, &res.SortKey)
		res.Photo = photoFor(photoKey)
		return res, err
	})
	if err != nil {
		return nil, fmt.Errorf("scan hotels: %w", err)
	}
	return results, nil
}
