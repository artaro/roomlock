// Package booking turns a hold into a paid booking, cancels it with a
// refund, lists a guest's trips, and reconciles payments whose answer was
// lost (spec 010).
//
// The provider is never called inside a transaction. A booking is written
// as 'pending' first (transaction 1), then charged, then its answer is
// recorded (transaction 2). A 'pending' row is the durable note that a
// charge may be in flight; the reconciler finishes any the request path
// could not.
//
// Lock order, in every transaction (R15): per-user advisory lock, then
// holds rows, then bookings rows, then inventory rows by
// (room_type_id, night). Any subset, never upwards. A transaction that
// confirms or cancels a booking then writes its outbox event, last
// (spec 012 R2, R17).
package booking

import (
	"errors"
	"time"
)

const (
	PaymentTimeout             = 5 * time.Second
	PaymentGrace               = 30 * time.Second // before the reconciler first looks
	AttemptLease               = 60 * time.Second
	MaxPaymentAttempts         = 5
	ReconcileInterval          = 15 * time.Second
	ReconcileBatchSize         = 20
	MaxUpcomingBookingsPerUser = 10
	MyTripsLimit               = 50
	Currency                   = "THB"
)

// Status is a booking's state: pending -> confirmed | failed;
// confirmed -> cancelled.
type Status string

const (
	StatusPending   Status = "pending"
	StatusConfirmed Status = "confirmed"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// FailureProviderUnavailable is the failure reason the reconciler records
// when it gives up (R8). The decline codes come from package payment.
const FailureProviderUnavailable = "provider_unavailable"

var (
	ErrNotFound            = errors.New("not found")
	ErrHoldBooked          = errors.New("hold already booked")
	ErrHoldNotActive       = errors.New("hold expired or released")
	ErrTooManyBookings     = errors.New("too many upcoming bookings")
	ErrIdempotencyConflict = errors.New("idempotency key reused with different parameters")
	ErrNotCancellable      = errors.New("booking is pending or failed")
	ErrCancellationClosed  = errors.New("check-in day has started")
)

// Booking is a booking as the API shows it. It never carries the user ID,
// the payment method, the idempotency key or provider references (R16).
type Booking struct {
	ID, HoldID, HotelID, RoomTypeID int64
	HotelName, RoomTypeName         string
	CheckIn, CheckOut               time.Time // UTC midnight
	Nights, Guests                  int
	TotalPrice                      string
	Status                          Status
	FreeCancellation                bool
	FailureReason                   *string
	CreatedAt                       time.Time
	ConfirmedAt, CancelledAt        *time.Time
	Refund                          *Refund // nil when no refund is owed
}

// Refund is what a cancelled booking is owed and how far that has got.
type Refund struct {
	Amount string
	Status string // "pending" or "succeeded"
}

// BookInput is a validated POST /bookings request.
type BookInput struct {
	UserID         int64
	HoldID         int64
	PaymentMethod  string
	IdempotencyKey string
	VisitorID      *string // for experiments; nil when unknown (spec 015 R5)
}

// Outcome says how Book ended, for the HTTP status (R3 to R7).
type Outcome int

const (
	Confirmed Outcome = iota // paid now: 201
	Replayed                 // replay of a confirmed or cancelled booking: 200
	Pending                  // payment outcome not known yet: 202
	Declined                 // failed: 402
)

// BookResult is the booking and how Book ended.
type BookResult struct {
	Booking Booking
	Outcome Outcome
}
