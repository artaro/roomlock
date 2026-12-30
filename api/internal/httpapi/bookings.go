package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/artaro/roomlock/api/internal/auth"
	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/experiment"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/hotel"
)

// BookingService is what the booking handlers need (spec 010);
// *booking.Service implements it.
type BookingService interface {
	Book(ctx context.Context, in booking.BookInput, now time.Time) (booking.BookResult, error)
	Cancel(ctx context.Context, id, userID int64, now time.Time) (booking.Booking, error)
	Get(ctx context.Context, id, userID int64) (booking.Booking, error)
	List(ctx context.Context, userID int64) ([]booking.Booking, error)
}

type refundJSON struct {
	Amount string `json:"amount"`
	Status string `json:"status"`
}

// bookingJSON is the contract's Booking (section 6.8). Nullable fields are
// pointers so they show as null, never absent; provider references and the
// payment method stay out (R16).
type bookingJSON struct {
	ID               int64       `json:"id"`
	HoldID           int64       `json:"holdId"`
	HotelID          int64       `json:"hotelId"`
	HotelName        string      `json:"hotelName"`
	RoomTypeID       int64       `json:"roomTypeId"`
	RoomTypeName     string      `json:"roomTypeName"`
	CheckIn          string      `json:"checkIn"`
	CheckOut         string      `json:"checkOut"`
	Nights           int         `json:"nights"`
	Guests           int         `json:"guests"`
	TotalPrice       string      `json:"totalPrice"`
	Status           string      `json:"status"`
	FreeCancellation bool        `json:"freeCancellation"`
	FailureReason    *string     `json:"failureReason"`
	CreatedAt        string      `json:"createdAt"`
	ConfirmedAt      *string     `json:"confirmedAt"`
	CancelledAt      *string     `json:"cancelledAt"`
	Refund           *refundJSON `json:"refund"`
}

func timestamp(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func toBookingJSON(b booking.Booking) bookingJSON {
	out := bookingJSON{
		ID: b.ID, HoldID: b.HoldID, HotelID: b.HotelID, HotelName: b.HotelName,
		RoomTypeID: b.RoomTypeID, RoomTypeName: b.RoomTypeName,
		CheckIn: b.CheckIn.Format(time.DateOnly), CheckOut: b.CheckOut.Format(time.DateOnly),
		Nights: b.Nights, Guests: b.Guests, TotalPrice: b.TotalPrice, Status: string(b.Status),
		FreeCancellation: b.FreeCancellation, FailureReason: b.FailureReason,
		CreatedAt:   b.CreatedAt.UTC().Format(time.RFC3339),
		ConfirmedAt: timestamp(b.ConfirmedAt), CancelledAt: timestamp(b.CancelledAt),
	}
	if b.Refund != nil {
		out.Refund = &refundJSON{Amount: b.Refund.Amount, Status: b.Refund.Status}
	}
	return out
}

// declineMessages are the 402 messages of section 6.8.
var declineMessages = map[string]string{
	"card_declined":                    "The card was declined.",
	"insufficient_funds":               "The card has insufficient funds.",
	"invalid_payment_method":           "This payment method is not accepted.",
	booking.FailureProviderUnavailable: "The payment could not be completed. No money was taken.",
}

func writeDeclined(w http.ResponseWriter, b booking.Booking) {
	msg := declineMessages["card_declined"]
	if b.FailureReason != nil {
		if m, ok := declineMessages[*b.FailureReason]; ok {
			msg = m
		}
	}
	writeError(w, http.StatusPaymentRequired, "payment_declined", &FieldError{Field: "paymentMethod", Message: msg})
}

// createBookingRequest uses pointers so a missing field or JSON null fails
// on its own field (R2 steps 4 and 5) instead of decoding as zero.
type createBookingRequest struct {
	HoldID        *int64  `json:"holdId"`
	PaymentMethod *string `json:"paymentMethod"`
}

// createBooking is POST /bookings (R2 to R7). RequireAuth has already run.
func createBooking(logger *slog.Logger, svc BookingService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFromContext(r.Context())

		// (1) exactly one valid Idempotency-Key, not trimmed (009's rule).
		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 {
			writeError(w, http.StatusBadRequest, "invalid_request", &FieldError{Field: "Idempotency-Key", Message: "send exactly one Idempotency-Key header"})
			return
		}
		if err := hold.ValidateIdempotencyKey(keys[0]); err != nil {
			writeValidationError(w, err)
			return
		}
		// (2) and (3) the body.
		var req createBookingRequest
		if fe := decodeJSONObject(w, r, &req, "must be a JSON object with only holdId (integer) and paymentMethod (string)"); fe != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", fe)
			return
		}
		// (4) and (5) the fields.
		in, err := booking.ValidateBookInput(req.HoldID, req.PaymentMethod)
		if err != nil {
			writeValidationError(w, err)
			return
		}
		in.UserID, in.IdempotencyKey = p.UserID, keys[0]
		// Spec 015 R5: a bad visitor ID never refuses a booking.
		if visitorID, err := experiment.ParseVisitorID(r.Header.Values(experiment.VisitorIDHeader)); err == nil {
			in.VisitorID = &visitorID
		}

		res, err := svc.Book(r.Context(), in, now().UTC())
		switch {
		case errors.Is(err, booking.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", nil)
		case errors.Is(err, booking.ErrHoldBooked):
			writeError(w, http.StatusConflict, "hold_booked", nil)
		case errors.Is(err, booking.ErrHoldNotActive):
			writeError(w, http.StatusConflict, "hold_not_active", nil)
		case errors.Is(err, booking.ErrTooManyBookings):
			writeError(w, http.StatusConflict, "too_many_bookings", nil)
		case errors.Is(err, booking.ErrIdempotencyConflict):
			writeError(w, http.StatusConflict, "idempotency_conflict", &FieldError{Field: "Idempotency-Key", Message: "this idempotency key was already used with different request parameters"})
		case err != nil:
			logger.ErrorContext(r.Context(), "create booking", "hold_id", in.HoldID, "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
		default:
			switch res.Outcome {
			case booking.Confirmed:
				writeJSON(w, http.StatusCreated, dataBody{Data: toBookingJSON(res.Booking)})
			case booking.Pending:
				writeJSON(w, http.StatusAccepted, dataBody{Data: toBookingJSON(res.Booking)})
			case booking.Declined:
				writeDeclined(w, res.Booking)
			default: // replay of a confirmed or cancelled booking
				writeJSON(w, http.StatusOK, dataBody{Data: toBookingJSON(res.Booking)})
			}
		}
	}
}

// listBookings is GET /bookings: "My trips" (R13).
func listBookings(logger *slog.Logger, svc BookingService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFromContext(r.Context())
		bs, err := svc.List(r.Context(), p.UserID)
		if err != nil {
			logger.ErrorContext(r.Context(), "list bookings", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}
		out := make([]bookingJSON, 0, len(bs))
		for _, b := range bs {
			out = append(out, toBookingJSON(b))
		}
		writeJSON(w, http.StatusOK, dataBody{Data: out})
	}
}

// getBooking is GET /bookings/{id}: the caller's own booking, else 404 (R13).
func getBooking(logger *slog.Logger, svc BookingService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFromContext(r.Context())
		id, err := hotel.ParseID(chi.URLParam(r, "id"))
		if err != nil {
			writeValidationError(w, err)
			return
		}
		b, err := svc.Get(r.Context(), id, p.UserID)
		if errors.Is(err, booking.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", nil)
			return
		}
		if err != nil {
			logger.ErrorContext(r.Context(), "get booking", "id", id, "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}
		writeJSON(w, http.StatusOK, dataBody{Data: toBookingJSON(b)})
	}
}

// cancelBooking is POST /bookings/{id}/cancel (R12). Body and query are
// ignored.
func cancelBooking(logger *slog.Logger, svc BookingService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFromContext(r.Context())
		id, err := hotel.ParseID(chi.URLParam(r, "id"))
		if err != nil {
			writeValidationError(w, err)
			return
		}
		b, err := svc.Cancel(r.Context(), id, p.UserID, now().UTC())
		switch {
		case errors.Is(err, booking.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", nil)
		case errors.Is(err, booking.ErrNotCancellable):
			writeError(w, http.StatusConflict, "booking_not_cancellable", nil)
		case errors.Is(err, booking.ErrCancellationClosed):
			writeError(w, http.StatusConflict, "cancellation_closed", nil)
		case err != nil:
			logger.ErrorContext(r.Context(), "cancel booking", "id", id, "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
		default:
			writeJSON(w, http.StatusOK, dataBody{Data: toBookingJSON(b)})
		}
	}
}

// releaseHold is POST /holds/{id}/release (R11). Body and query are ignored.
func releaseHold(logger *slog.Logger, svc HoldService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFromContext(r.Context())
		id, err := hotel.ParseID(chi.URLParam(r, "id"))
		if err != nil {
			writeValidationError(w, err)
			return
		}
		h, err := svc.ReleaseHold(r.Context(), id, p.UserID, now().UTC())
		switch {
		case errors.Is(err, hold.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", nil)
		case errors.Is(err, hold.ErrBooked):
			writeError(w, http.StatusConflict, "hold_booked", nil)
		case errors.Is(err, hold.ErrNotActive):
			writeError(w, http.StatusConflict, "hold_not_active", nil)
		case err != nil:
			logger.ErrorContext(r.Context(), "release hold", "id", id, "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
		default:
			writeJSON(w, http.StatusOK, dataBody{Data: toHoldJSON(h)})
		}
	}
}
