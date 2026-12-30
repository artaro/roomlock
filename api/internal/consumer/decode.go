// Package consumer reads booking events from Kafka and applies them
// (spec 012 sections 6.5 and 6.6): the email consumer writes the fake
// mailbox, the analytics consumer the daily stats, and the experiments consumer
// which visitors booked (spec 015). Each event is applied at
// most once per consumer, through processed_events, in the same database
// transaction as its effect.
package consumer

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/artaro/roomlock/api/events"
)

// Event is a decoded booking event, version 1.
type Event struct {
	EventID          string  `json:"eventId"`
	Type             string  `json:"type"`
	Version          int     `json:"version"`
	OccurredAt       string  `json:"occurredAt"`
	BookingID        int64   `json:"bookingId"`
	UserID           int64   `json:"userId"`
	HotelID          int64   `json:"hotelId"`
	HotelName        string  `json:"hotelName"`
	RoomTypeID       int64   `json:"roomTypeId"`
	RoomTypeName     string  `json:"roomTypeName"`
	CheckIn          string  `json:"checkIn"`
	CheckOut         string  `json:"checkOut"`
	Nights           int     `json:"nights"`
	Guests           int     `json:"guests"`
	TotalPrice       string  `json:"totalPrice"`
	Currency         string  `json:"currency"`
	FreeCancellation bool    `json:"freeCancellation"`
	RefundAmount     *string `json:"refundAmount"` // nil for JSON null
}

// DecodeError says why a message can't be read. Its text never contains the
// message value (spec 012 R13, R20): it names schema keywords and fields only.
type DecodeError struct{ Reason string }

func (e *DecodeError) Error() string { return e.Reason }

// Decode validates value against the booking event schema (format assertion
// on) and parses it, also checking that occurredAt and the dates are real
// (2026-02-30 is refused) and that Postgres can store each value, which it
// would otherwise refuse on every retry. A daily total can still overflow, but
// only from amounts far above any real booking.
func Decode(value []byte) (Event, error) {
	if !json.Valid(value) {
		return Event{}, &DecodeError{Reason: "not valid JSON"}
	}
	if err := events.Validate(value); err != nil {
		return Event{}, &DecodeError{Reason: "schema: " + schemaReason(err)}
	}
	var ev Event
	if err := json.Unmarshal(value, &ev); err != nil {
		return Event{}, &DecodeError{Reason: "not a booking event"}
	}
	for name, s := range map[string]string{"hotelName": ev.HotelName, "roomTypeName": ev.RoomTypeName} {
		if strings.ContainsRune(s, 0) { // valid in JSON, refused by Postgres's TEXT
			return Event{}, &DecodeError{Reason: name + " contains a NUL character"}
		}
	}
	if !validTime(time.RFC3339, ev.OccurredAt) {
		return Event{}, &DecodeError{Reason: "occurredAt is not a valid time"}
	}
	for name, d := range map[string]string{"checkIn": ev.CheckIn, "checkOut": ev.CheckOut} {
		if !validTime(time.DateOnly, d) {
			return Event{}, &DecodeError{Reason: fmt.Sprintf("%s is not a valid date", name)}
		}
	}
	return ev, nil
}

// validTime reports whether s is a real date or time in layout. Go accepts
// year 0000, which Postgres refuses.
func validTime(layout, s string) bool {
	t, err := time.Parse(layout, s)
	return err == nil && t.Year() > 0
}

// schemaReason lists the schema keywords a value failed, never the value or
// a property name taken from the message.
func schemaReason(err error) string {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return "invalid"
	}
	var kws []string
	for _, u := range ve.BasicOutput().Errors {
		if u.KeywordLocation == "" || u.Error == nil {
			continue
		}
		if !slices.Contains(kws, u.KeywordLocation) {
			kws = append(kws, u.KeywordLocation)
		}
	}
	if len(kws) == 0 {
		return "invalid"
	}
	return strings.Join(kws, ", ")
}
