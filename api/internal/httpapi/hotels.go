package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/artaro/roomlock/api/internal/hotel"
)

// Hotels is what the hotel handlers need. Depending on an interface
// (not the Postgres repository) keeps the handler testable without a database.
type Hotels interface {
	Search(ctx context.Context, p hotel.SearchParams) ([]hotel.Result, error)
	Detail(ctx context.Context, id int64, p hotel.DetailParams) (hotel.HotelDetail, error)
}

var searchParamNames = []string{"city", "checkIn", "checkOut", "guests", "minPrice", "maxPrice", "stars", "minRating", "sort", "limit", "cursor"}

// GET /hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=2
//
//	&minPrice=1000&maxPrice=5000&stars=4,5&minRating=8&sort=price_asc&limit=20&cursor=...
//	(spec 003, all optional)
func searchHotels(logger *slog.Logger, hotels Hotels, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rejectRepeated(w, r, searchParamNames, " (stars takes one comma-separated value, e.g. stars=4,5)") {
			return
		}
		q := r.URL.Query()
		params, err := hotel.ParseSearchParams(hotel.RawQuery{
			City: q.Get("city"), CheckIn: q.Get("checkIn"), CheckOut: q.Get("checkOut"), Guests: q.Get("guests"),
			MinPrice: q.Get("minPrice"), MaxPrice: q.Get("maxPrice"), Stars: q.Get("stars"),
			MinRating: q.Get("minRating"), Sort: q.Get("sort"),
			Limit: q.Get("limit"), Cursor: q.Get("cursor"),
		}, now())
		if err != nil {
			writeValidationError(w, err)
			return
		}

		results, err := hotels.Search(r.Context(), params)
		if err != nil {
			logger.ErrorContext(r.Context(), "hotel search failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}

		results, next, err := hotel.Page(results, params) // trims the extra row (spec 003 R8)
		if err != nil {
			logger.ErrorContext(r.Context(), "hotel search paging failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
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
