// Command seed fills the database with realistic fake hotels, room types and
// inventory so search has something to find. It is deterministic: the same
// -seed value always produces the same data.
//
//	DATABASE_URL=... go run ./cmd/seed -hotels-per-city 50 -days 90 -reset
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type city struct {
	name      string
	lat, lng  float64
	basePrice float64 // typical nightly price for a 3-star room, in THB
}

var cities = []city{
	{"Bangkok", 13.7563, 100.5018, 1800},
	{"Chiang Mai", 18.7883, 98.9853, 1200},
	{"Phuket", 7.8804, 98.3923, 2200},
	{"Singapore", 1.3521, 103.8198, 5200},
	{"Kuala Lumpur", 3.1390, 101.6869, 1700},
	{"Bali", -8.3405, 115.0920, 2000},
	{"Hanoi", 21.0278, 105.8342, 1300},
	{"Tokyo", 35.6762, 139.6503, 4800},
	{"Seoul", 37.5665, 126.9780, 3600},
	{"Taipei", 25.0330, 121.5654, 3000},
}

var (
	prefixes = []string{"Grand", "Royal", "Urban", "Riverside", "Garden", "Skyline", "Old Town", "Harbour", "Lotus", "Bamboo", "Sunrise", "Moonlight"}
	suffixes = []string{"Hotel", "Resort", "Suites", "Residence", "Inn", "Boutique Hotel", "Hostel"}
	rooms    = []struct {
		name       string
		capacity   int
		multiplier float64
	}{
		{"Standard Double", 2, 1.0},
		{"Deluxe King", 2, 1.4},
		{"Twin Room", 2, 1.1},
		{"Family Suite", 4, 2.2},
		{"Single Room", 1, 0.7},
	}
)

func main() {
	hotelsPerCity := flag.Int("hotels-per-city", 50, "hotels to create in each city")
	days := flag.Int("days", 90, "days of inventory to create, starting today")
	seed := flag.Uint64("seed", 42, "random seed (same seed, same data)")
	reset := flag.Bool("reset", false, "delete existing hotels before seeding")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(context.Background(), *hotelsPerCity, *days, *seed, *reset, logger); err != nil {
		logger.Error("seed failed", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, hotelsPerCity, days int, seed uint64, reset bool, logger *slog.Logger) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()

	rng := rand.New(rand.NewPCG(seed, seed))
	today := time.Now().UTC().Truncate(24 * time.Hour)
	start := time.Now()

	// One transaction: either the whole seed lands or none of it does.
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if reset {
			if _, err := tx.Exec(ctx, `TRUNCATE hotels RESTART IDENTITY CASCADE`); err != nil {
				return fmt.Errorf("reset: %w", err)
			}
		}

		var inventory [][]any
		hotelCount, roomTypeCount := 0, 0

		for _, c := range cities {
			for i := 0; i < hotelsPerCity; i++ {
				stars := 2 + rng.IntN(4) // 2 to 5
				rating := 6.0 + rng.Float64()*4.0
				name := fmt.Sprintf("%s %s %s", prefixes[rng.IntN(len(prefixes))], c.name, suffixes[rng.IntN(len(suffixes))])

				var hotelID int64
				err := tx.QueryRow(ctx, `
					INSERT INTO hotels (name, city, stars, rating, lat, lng, description)
					VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
					name, c.name, stars, fmt.Sprintf("%.1f", rating),
					c.lat+(rng.Float64()-0.5)*0.1, c.lng+(rng.Float64()-0.5)*0.1,
					fmt.Sprintf("A %d-star stay in %s.", stars, c.name),
				).Scan(&hotelID)
				if err != nil {
					return fmt.Errorf("insert hotel: %w", err)
				}
				hotelCount++

				starFactor := 0.6 + 0.25*float64(stars-2)
				for _, ri := range rng.Perm(len(rooms))[:2+rng.IntN(3)] { // 2 to 4 room types
					rt := rooms[ri]
					base := c.basePrice * starFactor * rt.multiplier
					var roomTypeID int64
					if err := tx.QueryRow(ctx, `
						INSERT INTO room_types (hotel_id, name, capacity, base_price)
						VALUES ($1, $2, $3, $4) RETURNING id`,
						hotelID, rt.name, rt.capacity, fmt.Sprintf("%.2f", base),
					).Scan(&roomTypeID); err != nil {
						return fmt.Errorf("insert room type: %w", err)
					}
					roomTypeCount++

					total := 3 + rng.IntN(18)
					for d := 0; d < days; d++ {
						night := today.AddDate(0, 0, d)
						price := base
						if wd := night.Weekday(); wd == time.Friday || wd == time.Saturday {
							price *= 1.2 // weekend premium
						}
						// Some nights are already partly or fully booked.
						booked := 0
						if rng.Float64() < 0.35 {
							booked = rng.IntN(total + 1)
						}
						inventory = append(inventory, []any{roomTypeID, night, total, 0, booked, fmt.Sprintf("%.2f", price)})
					}
				}
			}
		}

		// COPY is far faster than row-by-row INSERTs for large batches.
		n, err := tx.CopyFrom(ctx,
			pgx.Identifier{"inventory"},
			[]string{"room_type_id", "night", "total", "held", "booked", "price"},
			pgx.CopyFromRows(inventory))
		if err != nil {
			return fmt.Errorf("copy inventory: %w", err)
		}

		logger.Info("seeded",
			"hotels", hotelCount, "room_types", roomTypeCount, "inventory_rows", n,
			"took", time.Since(start).Round(time.Millisecond))
		return nil
	})
}
