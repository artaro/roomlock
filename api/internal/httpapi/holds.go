package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/artaro/roomlock/api/internal/auth"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/hotel"
)

// HoldService is what the hold handlers need (spec 009); *hold.Repository
// implements it.
type HoldService interface {
	CreateHold(ctx context.Context, in hold.CreateInput, now time.Time) (hold.CreateResult, error)
	GetHold(ctx context.Context, id, userID int64, now time.Time) (hold.Hold, error)
	ReleaseHold(ctx context.Context, id, userID int64, now time.Time) (hold.Hold, error) // spec 010
}

type holdJSON struct {
	ID         int64  `json:"id"`
	HotelID    int64  `json:"hotelId"`
	RoomTypeID int64  `json:"roomTypeId"`
	CheckIn    string `json:"checkIn"`
	CheckOut   string `json:"checkOut"`
	Nights     int    `json:"nights"`
	Guests     int    `json:"guests"`
	TotalPrice string `json:"totalPrice"`
	Status     string `json:"status"`
	CreatedAt  string `json:"createdAt"`
	ExpiresAt  string `json:"expiresAt"`
}

func toHoldJSON(h hold.Hold) holdJSON {
	return holdJSON{
		ID: h.ID, HotelID: h.HotelID, RoomTypeID: h.RoomTypeID,
		CheckIn: h.CheckIn.Format(time.DateOnly), CheckOut: h.CheckOut.Format(time.DateOnly),
		Nights: h.Nights, Guests: h.Guests, TotalPrice: h.TotalPrice, Status: string(h.Status),
		CreatedAt: h.CreatedAt.UTC().Format(time.RFC3339), ExpiresAt: h.ExpiresAt.UTC().Format(time.RFC3339),
	}
}

// createHoldRequest uses pointers so a missing field or JSON null fails on
// its own field (R2 steps 4 to 8) instead of decoding as zero.
type createHoldRequest struct {
	RoomTypeID *int64  `json:"roomTypeId"`
	CheckIn    *string `json:"checkIn"`
	CheckOut   *string `json:"checkOut"`
	Guests     *int    `json:"guests"`
}

// createHold is POST /holds (R2 to R5, R15). RequireAuth has already run.
func createHold(logger *slog.Logger, svc HoldService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFromContext(r.Context())

		// (1) exactly one valid Idempotency-Key, not trimmed.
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
		var req createHoldRequest
		if fe := decodeJSONObject(w, r, &req, "must be a JSON object with only roomTypeId (integer), checkIn, checkOut (strings) and guests (integer)"); fe != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", fe)
			return
		}
		// One instant for both the stay rules and the hold's timestamps.
		t := now().UTC()
		// (4) to (8) the fields.
		in, err := hold.ValidateCreateInput(req.RoomTypeID, req.CheckIn, req.CheckOut, req.Guests, t)
		if err != nil {
			writeValidationError(w, err)
			return
		}
		in.UserID, in.IdempotencyKey = p.UserID, keys[0]

		res, err := svc.CreateHold(r.Context(), in, t)
		switch {
		case errors.Is(err, hold.ErrIdempotencyConflict):
			writeError(w, http.StatusConflict, "idempotency_conflict", &FieldError{Field: "Idempotency-Key", Message: "this idempotency key was already used with different request parameters"})
		case errors.Is(err, hold.ErrTooManyHolds):
			writeError(w, http.StatusConflict, "too_many_holds", nil)
		case errors.Is(err, hold.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", nil)
		case errors.Is(err, hold.ErrCapacityExceeded):
			writeError(w, http.StatusBadRequest, "invalid_request", &FieldError{Field: "guests", Message: "exceeds room type capacity"})
		case errors.Is(err, hold.ErrNoAvailability):
			writeError(w, http.StatusConflict, "no_availability", nil)
		case err != nil:
			logger.ErrorContext(r.Context(), "create hold", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
		case res.Created:
			writeJSON(w, http.StatusCreated, dataBody{Data: toHoldJSON(res.Hold)})
		default: // idempotent replay
			writeJSON(w, http.StatusOK, dataBody{Data: toHoldJSON(res.Hold)})
		}
	}
}

// getHold is GET /holds/{id}: the caller's own hold, else 404 (R9).
func getHold(logger *slog.Logger, svc HoldService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFromContext(r.Context())
		id, err := hotel.ParseID(chi.URLParam(r, "id"))
		if err != nil {
			writeValidationError(w, err)
			return
		}
		h, err := svc.GetHold(r.Context(), id, p.UserID, now().UTC())
		if errors.Is(err, hold.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", nil)
			return
		}
		if err != nil {
			logger.ErrorContext(r.Context(), "get hold", "id", id, "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}
		writeJSON(w, http.StatusOK, dataBody{Data: toHoldJSON(h)})
	}
}
