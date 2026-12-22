package hold

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/artaro/roomlock/api/internal/db"
)

// DB is the subset of pgx used here; *pgxpool.Pool satisfies it.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Repository stores holds in Postgres.
type Repository struct {
	db DB

	// SearchChanged is called with the cities whose search results a transaction
	// may have changed, once the transaction has ended (spec 013 R4). nil means
	// no search cache. Set it before the first call.
	SearchChanged func(ctx context.Context, cities []string)
}

// NewRepository returns a Repository backed by db.
func NewRepository(db DB) *Repository { return &Repository{db: db} }

func (r *Repository) searchChanged(ctx context.Context, cities []string) {
	if r.SearchChanged != nil && len(cities) > 0 {
		r.SearchChanged(ctx, cities)
	}
}

// CitiesChanged returns the city of a room type whose stay just went full or
// stopped being full, and nothing when no night did (spec 013 section 6.3).
// free holds each night's free rooms while there is one more than when it is
// taken: before a hold, or after a release or a cancellation. So 1 means the
// night's last room. It takes no row lock.
func CitiesChanged(ctx context.Context, tx pgx.Tx, roomTypeID int64, free []int) ([]string, error) {
	if !slices.Contains(free, 1) {
		return nil, nil
	}
	var city string
	err := tx.QueryRow(ctx, `
		SELECT h.city FROM room_types rt JOIN hotels h ON h.id = rt.hotel_id
		WHERE rt.id = $1`, roomTypeID).Scan(&city)
	if err != nil {
		return nil, err
	}
	return []string{city}, nil
}

// holdColumns is the shared projection for a hold. total_price is cast to
// text under a new name (P1) so it never sorts or compares as text.
const holdColumns = `
SELECT h.id, rt.hotel_id, h.room_type_id, h.check_in, h.check_out,
       (h.check_out - h.check_in)::int AS nights, h.guests,
       h.total_price::text AS total_price_text, h.status,
       h.created_at, h.expires_at
FROM holds h
JOIN room_types rt ON rt.id = h.room_type_id`

func scanHold(row pgx.Row) (Hold, error) {
	var h Hold
	var status string
	err := row.Scan(&h.ID, &h.HotelID, &h.RoomTypeID, &h.CheckIn, &h.CheckOut,
		&h.Nights, &h.Guests, &h.TotalPrice, &status, &h.CreatedAt, &h.ExpiresAt)
	h.Status = Status(status)
	h.CreatedAt, h.ExpiresAt = h.CreatedAt.UTC(), h.ExpiresAt.UTC()
	return h, err
}

// CreateHold holds one room for every night of the stay, or replays the
// hold already created with the same idempotency key (R3, R4, R5, R15).
// Everything runs in one READ COMMITTED transaction; any error rolls it
// back, so a failed call changes nothing and records no key.
func (r *Repository) CreateHold(ctx context.Context, in CreateInput, now time.Time) (CreateResult, error) {
	now = now.UTC()
	var res CreateResult
	var changed []string
	err := db.InTx(ctx, r.db, func(tx pgx.Tx) error {
		// 1. One user at a time: closes the same-key replay race on the last
		// room (R8) and parallel requests that would bypass the cap (R15),
		// without blocking other users.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
			fmt.Sprintf("hold:user:%d", in.UserID)); err != nil {
			return err
		}

		// 2. Idempotent replay or conflict (R5).
		existing, err := scanHold(tx.QueryRow(ctx, holdColumns+`
			WHERE h.user_id = $1 AND h.idempotency_key = $2`, in.UserID, in.IdempotencyKey))
		switch {
		case err == nil:
			if existing.RoomTypeID != in.RoomTypeID || !existing.CheckIn.Equal(in.CheckIn) ||
				!existing.CheckOut.Equal(in.CheckOut) || existing.Guests != in.Guests {
				return ErrIdempotencyConflict
			}
			existing.Status = EffectiveStatus(existing.Status, existing.ExpiresAt, now)
			res = CreateResult{Hold: existing}
			return nil
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}

		// 3. Per-user cap on active, unexpired holds (R15).
		var active int
		if err := tx.QueryRow(ctx, `
			SELECT COUNT(*)::int FROM holds
			WHERE user_id = $1 AND status = 'active' AND expires_at > $2`,
			in.UserID, now).Scan(&active); err != nil {
			return err
		}
		if active >= MaxActiveHoldsPerUser {
			return ErrTooManyHolds
		}

		// 4. The room type exists and fits the guests (R4).
		var hotelID int64
		var capacity int
		err = tx.QueryRow(ctx, `SELECT hotel_id, capacity FROM room_types WHERE id = $1`,
			in.RoomTypeID).Scan(&hotelID, &capacity)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if in.Guests > capacity {
			return ErrCapacityExceeded
		}

		// 5. Lock every night in key order and check each has a free room.
		nights := int(in.CheckOut.Sub(in.CheckIn).Hours() / 24)
		rows, err := tx.Query(ctx, `
			SELECT total - held - booked AS free
			FROM inventory
			WHERE room_type_id = $1 AND night >= $2 AND night < $3
			ORDER BY room_type_id ASC, night ASC
			FOR UPDATE`, in.RoomTypeID, in.CheckIn, in.CheckOut)
		if err != nil {
			return err
		}
		free, err := pgx.CollectRows(rows, pgx.RowTo[int])
		if err != nil {
			return err
		}
		if len(free) != nights {
			return ErrNoAvailability
		}
		for _, f := range free {
			if f < 1 {
				return ErrNoAvailability
			}
		}

		// 6. Take one room on every night (rows are already locked).
		tag, err := tx.Exec(ctx, `
			UPDATE inventory SET held = held + 1
			WHERE room_type_id = $1 AND night >= $2 AND night < $3`,
			in.RoomTypeID, in.CheckIn, in.CheckOut)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(nights) {
			return fmt.Errorf("hold: updated %d inventory rows, want %d", tag.RowsAffected(), nights)
		}

		// 7. Record the hold with the stay's price summed in Postgres (R3).
		createdAt := now.Truncate(time.Second)
		h := Hold{
			HotelID: hotelID, RoomTypeID: in.RoomTypeID, CheckIn: in.CheckIn, CheckOut: in.CheckOut,
			Nights: nights, Guests: in.Guests,
		}
		var status string
		if err := tx.QueryRow(ctx, `
			INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests,
			                   total_price, status, idempotency_key, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5,
			        (SELECT SUM(price) FROM inventory
			         WHERE room_type_id = $2 AND night >= $3 AND night < $4),
			        'active', $6, $7, $8)
			RETURNING id, total_price::text AS total_price_text, status, created_at, expires_at`,
			in.UserID, in.RoomTypeID, in.CheckIn, in.CheckOut, in.Guests, in.IdempotencyKey,
			createdAt, createdAt.Add(HoldTTL),
		).Scan(&h.ID, &h.TotalPrice, &status, &h.CreatedAt, &h.ExpiresAt); err != nil {
			return err
		}
		h.Status = Status(status)
		h.CreatedAt, h.ExpiresAt = h.CreatedAt.UTC(), h.ExpiresAt.UTC()
		res = CreateResult{Hold: h, Created: true}
		changed, err = CitiesChanged(ctx, tx, in.RoomTypeID, free)
		return err
	})
	r.searchChanged(ctx, changed) // even on an error: COMMIT may have worked
	if err != nil {
		return CreateResult{}, err
	}
	return res, nil
}

// GetHold returns the caller's own hold, or ErrNotFound for an unknown ID or
// someone else's hold, admins included (R9). An active hold whose time is up
// is reported as expired without writing to Postgres.
func (r *Repository) GetHold(ctx context.Context, id, userID int64, now time.Time) (Hold, error) {
	h, err := scanHold(r.db.QueryRow(ctx, holdColumns+`
		WHERE h.id = $1 AND h.user_id = $2`, id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Hold{}, ErrNotFound
	}
	if err != nil {
		return Hold{}, err
	}
	h.Status = EffectiveStatus(h.Status, h.ExpiresAt, now.UTC())
	return h, nil
}

// expireSQL flips up to $2 expired holds and gives their rooms back, in one
// statement. SKIP LOCKED lets two API pods sweep disjoint batches; the
// inventory rows are locked in (room_type_id, night) order like CreateHold,
// so the two can never deadlock (R10).
const expireSQL = `
WITH expired AS (
    SELECT id
    FROM holds
    WHERE status = 'active'
      AND expires_at <= $1
    ORDER BY expires_at ASC, id ASC
    LIMIT $2
    FOR UPDATE SKIP LOCKED
),
marked AS (
    UPDATE holds h
    SET status = 'expired'
    FROM expired e
    WHERE h.id = e.id
    RETURNING h.id, h.room_type_id, h.check_in, h.check_out
),
decrements AS (
    SELECT m.room_type_id,
           gs::date AS night,
           COUNT(*)::int AS release_count
    FROM marked m
    CROSS JOIN LATERAL generate_series(m.check_in, m.check_out - 1, INTERVAL '1 day') AS gs
    GROUP BY m.room_type_id, gs::date
),
locked_inv AS MATERIALIZED (
    SELECT i.room_type_id, i.night, d.release_count
    FROM inventory i
    JOIN decrements d
      ON d.room_type_id = i.room_type_id AND d.night = i.night
    ORDER BY i.room_type_id ASC, i.night ASC
    FOR UPDATE OF i
),
released AS (
    UPDATE inventory i
    SET held = i.held - l.release_count
    FROM locked_inv l
    WHERE i.room_type_id = l.room_type_id AND i.night = l.night
    RETURNING i.room_type_id,
              i.total - i.held - i.booked = l.release_count AS was_full
)
SELECT (SELECT COUNT(*)::int FROM marked)   AS expired_holds,
       (SELECT COUNT(*)::int FROM released) AS updated_nights,
       ARRAY(SELECT DISTINCT h.city FROM released r
             JOIN room_types rt ON rt.id = r.room_type_id
             JOIN hotels h ON h.id = rt.hotel_id
             WHERE r.was_full) AS changed_cities`

// ExpireHolds expires up to batchSize holds with expires_at <= now and
// returns how many it expired (R10). batchSize <= 0 means ExpiryBatchSize.
func (r *Repository) ExpireHolds(ctx context.Context, now time.Time, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = ExpiryBatchSize
	}
	var expired, nights int
	var changed []string
	err := db.InTx(ctx, r.db, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, expireSQL, now.UTC(), batchSize).Scan(&expired, &nights, &changed)
	})
	r.searchChanged(ctx, changed) // even on an error: COMMIT may have worked
	if err != nil {
		return 0, err
	}
	return expired, nil
}
