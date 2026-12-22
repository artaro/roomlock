package hold

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/internal/db"
)

// ReleaseHold gives up the caller's active hold and puts its room back on
// every night of the stay (spec 010 R11). Releasing an already released hold
// returns it unchanged. Locks: the hold row, then the stay's inventory rows
// in (room_type_id, night) order, like every other writer (spec 010 R15).
func (r *Repository) ReleaseHold(ctx context.Context, id, userID int64, now time.Time) (Hold, error) {
	now = now.UTC()
	var changed []string
	err := db.InTx(ctx, r.db, func(tx pgx.Tx) error {
		var status string
		var expiresAt time.Time
		var roomTypeID int64
		var checkIn, checkOut time.Time
		err := tx.QueryRow(ctx, `
			SELECT status, expires_at, room_type_id, check_in, check_out
			FROM holds WHERE id = $1 AND user_id = $2
			FOR UPDATE`, id, userID).Scan(&status, &expiresAt, &roomTypeID, &checkIn, &checkOut)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		switch Status(status) {
		case StatusReleased:
			return nil // idempotent: nothing to change
		case StatusBooked:
			return ErrBooked
		}
		if EffectiveStatus(Status(status), expiresAt, now) != StatusActive {
			return ErrNotActive
		}

		nights := int(checkOut.Sub(checkIn).Hours() / 24)
		if _, err := tx.Exec(ctx, `
			SELECT 1 FROM inventory
			WHERE room_type_id = $1 AND night >= $2 AND night < $3
			ORDER BY room_type_id ASC, night ASC
			FOR UPDATE`, roomTypeID, checkIn, checkOut); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			UPDATE inventory SET held = held - 1
			WHERE room_type_id = $1 AND night >= $2 AND night < $3
			RETURNING total - held - booked AS free`, roomTypeID, checkIn, checkOut)
		if err != nil {
			return err
		}
		free, err := pgx.CollectRows(rows, pgx.RowTo[int])
		if err != nil {
			return err
		}
		if len(free) != nights {
			return fmt.Errorf("release hold: updated %d inventory rows, want %d", len(free), nights)
		}
		if _, err = tx.Exec(ctx, `UPDATE holds SET status = 'released' WHERE id = $1`, id); err != nil {
			return err
		}
		changed, err = CitiesChanged(ctx, tx, roomTypeID, free)
		return err
	})
	r.searchChanged(ctx, changed) // even on an error: COMMIT may have worked
	if err != nil {
		return Hold{}, err
	}
	return scanHold(r.db.QueryRow(ctx, holdColumns+` WHERE h.id = $1`, id))
}
