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
	"strings"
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
	hotelPhotoKeys = []string{
		"hotel-01", "hotel-02", "hotel-03", "hotel-04", "hotel-05", "hotel-06",
		"hotel-07", "hotel-08", "hotel-09", "hotel-10", "hotel-11", "hotel-12",
		"hotel-13", "hotel-14", "hotel-15", "hotel-16", "hotel-17", "hotel-18",
		"hotel-19", "hotel-20", "hotel-21", "hotel-22", "hotel-23", "hotel-24",
	}
	// photoKeys lists every key the seed can write (24 hotel + 10 room, spec 020 R8, R9).
	photoKeys = buildPhotoKeys()
)

func roomPhotoKey(roomName string, variant int) string {
	kind := strings.ReplaceAll(strings.ToLower(roomName), " ", "-")
	return fmt.Sprintf("room-%s-%d", kind, variant)
}

func buildPhotoKeys() []string {
	keys := make([]string, 0, len(hotelPhotoKeys)+len(rooms)*2)
	keys = append(keys, hotelPhotoKeys...)
	for _, r := range rooms {
		keys = append(keys, roomPhotoKey(r.name, 1), roomPhotoKey(r.name, 2))
	}
	return keys
}

func main() {
	hotelsPerCity := flag.Int("hotels-per-city", 50, "hotels to create in each city")
	days := flag.Int("days", 90, "days of inventory to create, starting today")
	seed := flag.Uint64("seed", 42, "random seed (same seed, same data)")
	reset := flag.Bool("reset", false, "delete existing hotels before seeding")
	ifEmpty := flag.Bool("if-empty", false, "seed only when there are no hotels yet, otherwise do nothing (spec 007 R24)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if *reset && *ifEmpty {
		logger.Error("-reset and -if-empty contradict each other: pick one")
		os.Exit(2)
	}
	opts := options{
		HotelsPerCity: *hotelsPerCity,
		Days:          *days,
		Seed:          *seed,
		Reset:         *reset,
		IfEmpty:       *ifEmpty,
		Today:         time.Now().UTC().Truncate(24 * time.Hour),
		Cities:        cities,
	}
	if err := run(context.Background(), opts, logger); err != nil {
		logger.Error("seed failed", "err", err)
		os.Exit(1)
	}
}

// options control what the seed generates. The same options always produce
// the same data (spec 002 R13).
type options struct {
	HotelsPerCity int
	Days          int
	Seed          uint64
	Reset         bool
	IfEmpty       bool // seed only an empty database (spec 007 R24)
	Today         time.Time
	Cities        []city
}

type counts struct {
	hotels, roomTypes, inventory int64
	skipped                      bool // IfEmpty found hotels and wrote nothing
}

func run(ctx context.Context, opts options, logger *slog.Logger) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()

	start := time.Now()
	c, err := seedDB(ctx, pool, opts)
	if err != nil {
		return err
	}
	if c.skipped {
		logger.Info("already seeded, nothing to do", "took", time.Since(start).Round(time.Millisecond))
		return nil
	}
	logger.Info("seeded",
		"hotels", c.hotels, "room_types", c.roomTypes, "inventory_rows", c.inventory,
		"took", time.Since(start).Round(time.Millisecond))
	return nil
}

// seedDB runs the whole seed in one transaction: either all of it lands or
// none of it does (spec 002 R14).
func seedDB(ctx context.Context, pool *pgxpool.Pool, opts options) (counts, error) {
	var c counts
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var err error
		c, err = seedTx(ctx, tx, opts)
		return err
	})
	return c, err
}

// seedTx writes the seed data inside an existing transaction.
func seedTx(ctx context.Context, tx pgx.Tx, opts options) (counts, error) {
	rng := rand.New(rand.NewPCG(opts.Seed, opts.Seed))
	// Second random stream for spec 020's photo keys and perks so existing
	// hotels, room types and inventory stay byte-for-byte identical (R8).
	extra := rand.New(rand.NewPCG(opts.Seed, opts.Seed^0x9E3779B97F4A7C15))
	today := opts.Today
	var c counts

	if opts.IfEmpty {
		// The lock makes "is it empty?" and the inserts one step, so two
		// seeds started at once can't both see an empty table.
		if _, err := tx.Exec(ctx, `LOCK TABLE hotels IN EXCLUSIVE MODE`); err != nil {
			return c, fmt.Errorf("lock hotels: %w", err)
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hotels)`).Scan(&exists); err != nil {
			return c, fmt.Errorf("check for hotels: %w", err)
		}
		if exists {
			c.skipped = true
			return c, nil
		}
	}

	if opts.Reset {
		if _, err := tx.Exec(ctx, `TRUNCATE hotels RESTART IDENTITY CASCADE`); err != nil {
			return c, fmt.Errorf("reset: %w", err)
		}
	}

	var inventory [][]any
	for _, cty := range opts.Cities {
		for i := 0; i < opts.HotelsPerCity; i++ {
			stars := 2 + rng.IntN(4) // 2 to 5
			rating := 6.0 + rng.Float64()*4.0
			name := fmt.Sprintf("%s %s %s", prefixes[rng.IntN(len(prefixes))], cty.name, suffixes[rng.IntN(len(suffixes))])

			var hotelPhoto *string
			if extra.IntN(20) != 0 { // ~5% of hotels have NULL photo_key (spec 020 R8)
				k := hotelPhotoKeys[extra.IntN(len(hotelPhotoKeys))]
				hotelPhoto = &k
			}

			var hotelID int64
			err := tx.QueryRow(ctx, `
				INSERT INTO hotels (name, city, stars, rating, lat, lng, description, photo_key)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
				name, cty.name, stars, fmt.Sprintf("%.1f", rating),
				cty.lat+(rng.Float64()-0.5)*0.1, cty.lng+(rng.Float64()-0.5)*0.1,
				fmt.Sprintf("A %d-star stay in %s.", stars, cty.name),
				hotelPhoto,
			).Scan(&hotelID)
			if err != nil {
				return c, fmt.Errorf("insert hotel: %w", err)
			}
			c.hotels++

			starFactor := 0.6 + 0.25*float64(stars-2)
			for _, ri := range rng.Perm(len(rooms))[:2+rng.IntN(3)] { // 2 to 4 room types
				rt := rooms[ri]
				base := cty.basePrice * starFactor * rt.multiplier
				roomPhoto := roomPhotoKey(rt.name, 1+extra.IntN(2))
				freeCancellation := extra.Float64() < 0.60
				breakfastIncluded := extra.Float64() < 0.40

				var roomTypeID int64
				if err := tx.QueryRow(ctx, `
					INSERT INTO room_types (hotel_id, name, capacity, base_price, photo_key, free_cancellation, breakfast_included)
					VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
					hotelID, rt.name, rt.capacity, fmt.Sprintf("%.2f", base),
					roomPhoto, freeCancellation, breakfastIncluded,
				).Scan(&roomTypeID); err != nil {
					return c, fmt.Errorf("insert room type: %w", err)
				}
				c.roomTypes++

				total := 3 + rng.IntN(18)
				for d := 0; d < opts.Days; d++ {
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
		return c, fmt.Errorf("copy inventory: %w", err)
	}
	c.inventory = n
	return c, nil
}
