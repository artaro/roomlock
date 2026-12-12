package hold

import (
	"time"

	"github.com/artaro/roomlock/api/internal/hotel"
)

// ValidationError names the first invalid field (R2). It is the same type
// search and hotel detail return, so the HTTP layer maps all three alike.
type ValidationError = hotel.ValidationError

// ValidateIdempotencyKey checks R2 step (1): 1..128 bytes of [A-Za-z0-9._:-],
// not trimmed, so " key" and "key " are rejected rather than altered.
func ValidateIdempotencyKey(raw string) error {
	if raw == "" || len(raw) > MaxIdempotencyKeyBytes {
		return &ValidationError{Field: "Idempotency-Key", Message: "must be 1 to 128 characters of A-Z, a-z, 0-9, '.', '_', ':' or '-'"}
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == ':' || c == '-'
		if !ok {
			return &ValidationError{Field: "Idempotency-Key", Message: "must be 1 to 128 characters of A-Z, a-z, 0-9, '.', '_', ':' or '-'"}
		}
	}
	return nil
}

// ValidateCreateInput checks R2 steps (4) to (8) in order: roomTypeId, the
// checkIn format, the checkOut format, the stay range, then guests. Nil
// pointers are missing or JSON null fields. UserID and IdempotencyKey are
// left for the caller to fill in.
func ValidateCreateInput(roomTypeID *int64, checkIn, checkOut *string, guests *int, today time.Time) (CreateInput, error) {
	if roomTypeID == nil || *roomTypeID < 1 {
		return CreateInput{}, &ValidationError{Field: "roomTypeId", Message: "must be a positive whole number, like 42"}
	}
	var in, out string
	if checkIn != nil {
		in = *checkIn
	}
	if checkOut != nil {
		out = *checkOut
	}
	stay, err := hotel.ParseStay(in, out, today.UTC())
	if err != nil {
		return CreateInput{}, err
	}
	if guests == nil || *guests < 1 || *guests > MaxGuests {
		return CreateInput{}, &ValidationError{Field: "guests", Message: "must be a whole number from 1 to 10"}
	}
	return CreateInput{RoomTypeID: *roomTypeID, CheckIn: stay.CheckIn, CheckOut: stay.CheckOut, Guests: *guests}, nil
}
