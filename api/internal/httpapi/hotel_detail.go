package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/go-chi/chi/v5"
)

var detailParamNames = []string{"checkIn", "checkOut", "guests"}

// GET /hotels/{id}?checkIn=2027-01-10&checkOut=2027-01-12&guests=2 (spec 004;
// the dates come as a pair or not at all, guests is optional).
func getHotel(logger *slog.Logger, hotels Hotels, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectRepeated(w, r, detailParamNames, "") { // R12
			return
		}
		id, err := hotel.ParseID(chi.URLParam(r, "id")) // R3: before any query
		if err != nil {
			writeValidationError(w, err)
			return
		}
		q := r.URL.Query()
		params, err := hotel.ParseDetailParams(hotel.DetailRaw{
			CheckIn: q.Get("checkIn"), CheckOut: q.Get("checkOut"), Guests: q.Get("guests"),
		}, now())
		if err != nil {
			writeValidationError(w, err)
			return
		}

		h, err := hotels.Detail(r.Context(), id, params)
		if errors.Is(err, hotel.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", nil) // R2
			return
		}
		if err != nil {
			logger.ErrorContext(r.Context(), "hotel detail failed", "id", id, "err", err) // R11
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}
		if h.RoomTypes == nil {
			h.RoomTypes = []hotel.RoomType{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": h,
			"meta": map[string]any{"nights": params.Nights()},
		})
	}
}
