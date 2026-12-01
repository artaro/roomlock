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

// How the query works:
//  1. `stay` looks at inventory rows for the nights of the stay
//     (check_in <= night < check_out) that still have a free room, and
//     adds up the price per room type.
//  2. A room type is bookable only if it has a free room on EVERY night,
//     so we keep room types whose count of free nights equals the stay length.
//  3. Join to hotels in the requested city and keep the cheapest bookable
//     room type per hotel as the "from" price.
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
)
SELECT h.id, h.name, h.city, h.stars, h.rating::float8,
       MIN(s.total_price)::text AS from_price
FROM hotels h
JOIN room_types rt ON rt.hotel_id = h.id AND rt.capacity >= $4
JOIN stay s        ON s.room_type_id = rt.id AND s.free_nights = $5
WHERE lower(h.city) = lower($1)
GROUP BY h.id
ORDER BY h.rating DESC NULLS LAST, h.id
LIMIT $6`

// Search returns hotels in the city with at least one room type that fits
// the guests and is free on every night of the stay.
func (r *Repository) Search(ctx context.Context, p SearchParams) ([]Result, error) {
	rows, err := r.db.Query(ctx, searchSQL,
		p.City, p.CheckIn, p.CheckOut, p.Guests, p.Nights(), p.Limit)
	if err != nil {
		return nil, fmt.Errorf("search hotels: %w", err)
	}
	results, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Result, error) {
		var res Result
		err := row.Scan(&res.ID, &res.Name, &res.City, &res.Stars, &res.Rating, &res.FromPrice)
		return res, err
	})
	if err != nil {
		return nil, fmt.Errorf("scan hotels: %w", err)
	}
	return results, nil
}
