package httpapi

import (
	"context"
	"log/slog"
	"net/http"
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

var searchParamNames = []string{"city", "checkIn", "checkOut", "guests", "minPrice", "maxPrice", "stars", "minRating", "sort", "limit", "cursor"}

// GET /hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=2
//
//	&minPrice=1000&maxPrice=5000&stars=4,5&minRating=8&sort=price_asc&limit=20&cursor=...
//	(spec 003, all optional)
func searchHotels(logger *slog.Logger, hotels HotelSearcher, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// A repeated parameter (stars=4&stars=5, limit=10&limit=60) would
		// otherwise silently use only its first value.
		for _, name := range searchParamNames {
			if len(q[name]) > 1 {
				writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid_request", Details: &hotel.ValidationError{
					Field: name, Message: "must be sent only once (stars takes one comma-separated value, e.g. stars=4,5)",
				}})
				return
			}
		}
		params, err := hotel.ParseSearchParams(hotel.RawQuery{
			City: q.Get("city"), CheckIn: q.Get("checkIn"), CheckOut: q.Get("checkOut"), Guests: q.Get("guests"),
			MinPrice: q.Get("minPrice"), MaxPrice: q.Get("maxPrice"), Stars: q.Get("stars"),
			MinRating: q.Get("minRating"), Sort: q.Get("sort"),
			Limit: q.Get("limit"), Cursor: q.Get("cursor"),
		}, now())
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

		results, next, err := hotel.Page(results, params) // trims the extra row (spec 003 R8)
		if err != nil {
			logger.Error("hotel search paging failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal_error"})
			return
		}
		if results == nil {
			results = []hotel.Result{} // spec 002 R8: always a JSON array, never null
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": results,
			"meta": map[string]any{"count": len(results), "nights": params.Nights(), "nextCursor": next},
		})
	}
}
