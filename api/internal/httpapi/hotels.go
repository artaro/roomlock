package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/artaro/roomlock/api/internal/hotel"
)

// HotelSearcher is what the search handler needs. Depending on an interface
// (not the Postgres repository) keeps the handler testable without a database.
type HotelSearcher interface {
	Search(ctx context.Context, p hotel.SearchParams) ([]hotel.Result, error)
}

type errorBody struct {
	Error   string                 `json:"error"`
	Details *hotel.ValidationError `json:"details,omitempty"`
}

// GET /hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=2
func searchHotels(logger *slog.Logger, hotels HotelSearcher, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()

		guests := 1
		if g := q.Get("guests"); g != "" {
			n, err := strconv.Atoi(g)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, errorBody{
					Error:   "invalid_request",
					Details: &hotel.ValidationError{Field: "guests", Message: "must be a number"},
				})
				return
			}
			guests = n
		}

		params, err := hotel.ParseSearchParams(q.Get("city"), q.Get("checkIn"), q.Get("checkOut"), guests, now())
		if err != nil {
			v, _ := err.(*hotel.ValidationError)
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid_request", Details: v})
			return
		}

		results, err := hotels.Search(r.Context(), params)
		if err != nil {
			logger.Error("hotel search failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal_error"})
			return
		}

		if results == nil {
			results = []hotel.Result{} // spec 002 R8: always a JSON array, never null
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": results,
			"meta": map[string]any{"count": len(results), "nights": params.Nights()},
		})
	}
}
