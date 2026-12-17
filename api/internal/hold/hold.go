// Package hold reserves one room of a room type for a stay for 10 minutes
// (spec 009). Every write locks inventory rows in (room_type_id, night)
// order, so concurrent holds and the expiry sweeper can never deadlock.
package hold

import (
	"errors"
	"time"
)

const (
	HoldTTL                = 10 * time.Minute
	ExpiryInterval         = 15 * time.Second
	ExpiryBatchSize        = 100
	MaxGuests              = 10
	MaxIdempotencyKeyBytes = 128
	MaxActiveHoldsPerUser  = 5
)

// Status is a hold's lifecycle state.
type Status string

const (
	StatusActive  Status = "active"
	StatusExpired Status = "expired"
	// StatusBooked: a booking took the hold (spec 010 R3). It stays booked
	// once the booking is confirmed or cancelled.
	StatusBooked Status = "booked"
	// StatusReleased: the owner gave the hold up (spec 010 R11).
	StatusReleased Status = "released"
)

var (
	// ErrNotFound: unknown room type (R4) or a hold the caller does not own (R9).
	ErrNotFound = errors.New("not found")
	// ErrCapacityExceeded: guests > room_types.capacity (R4).
	ErrCapacityExceeded = errors.New("guests exceed room type capacity")
	// ErrNoAvailability: a night of the stay has no row or no free room (R4).
	ErrNoAvailability = errors.New("no availability")
	// ErrIdempotencyConflict: the key was used with different parameters (R5).
	ErrIdempotencyConflict = errors.New("idempotency key reused with different parameters")
	// ErrTooManyHolds: the user already has MaxActiveHoldsPerUser active holds (R15).
	ErrTooManyHolds = errors.New("too many active holds")
	// ErrBooked: the hold was taken by a booking (spec 010 R4, R11).
	ErrBooked = errors.New("hold already booked")
	// ErrNotActive: the hold expired or was released (spec 010 R4, R11).
	ErrNotActive = errors.New("hold expired or released")
)

// Hold is a hold as the API shows it. It never carries the user ID or the
// idempotency key.
type Hold struct {
	ID         int64
	HotelID    int64
	RoomTypeID int64
	CheckIn    time.Time // UTC midnight
	CheckOut   time.Time // UTC midnight
	Nights     int
	Guests     int
	TotalPrice string // decimal text, e.g. "4200.00"
	Status     Status
	CreatedAt  time.Time // UTC
	ExpiresAt  time.Time // UTC
}

// CreateInput is a validated hold request.
type CreateInput struct {
	UserID         int64
	RoomTypeID     int64
	CheckIn        time.Time
	CheckOut       time.Time
	Guests         int
	IdempotencyKey string
}

// CreateResult is the hold, and whether this call created it (false on an
// idempotent replay, R5).
type CreateResult struct {
	Hold    Hold
	Created bool
}

// EffectiveStatus reports an active hold whose time is up as expired, before
// the sweeper has flipped the row (R5, R9).
func EffectiveStatus(status Status, expiresAt, now time.Time) Status {
	if status == StatusActive && !expiresAt.After(now) {
		return StatusExpired
	}
	return status
}
