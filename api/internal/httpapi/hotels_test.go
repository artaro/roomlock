package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/hotel"
)

type fakeSearcher struct {
	results []hotel.Result
	err     error
	got     *hotel.SearchParams

	detail    hotel.HotelDetail
	gotID     *int64
	gotDetail *hotel.DetailParams
}

func (f *fakeSearcher) Detail(_ context.Context, id int64, p hotel.DetailParams) (hotel.HotelDetail, error) {
	f.gotID, f.gotDetail = &id, &p
	return f.detail, f.err
}

func (f *fakeSearcher) Search(_ context.Context, p hotel.SearchParams) ([]hotel.Result, error) {
	f.got = &p
	return f.results, f.err
}

func newTestRouter(s Hotels) http.Handler {
	return NewRouter(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:     fakePinger{},
		Hotels: s,
		Now:    func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) },
	})
}

// Spec 002 R1.
func TestSearchHotels_R1_OK(t *testing.T) {
	s := &fakeSearcher{results: []hotel.Result{{ID: 1, Name: "Riverside", City: "Bangkok", Stars: 4, FromPrice: "2400.00"}}}
	rec := httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=2", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		Data []hotel.Result `json:"data"`
		Meta struct {
			Count  int `json:"count"`
			Nights int `json:"nights"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Meta.Count != 1 || body.Meta.Nights != 2 || body.Data[0].Name != "Riverside" {
		t.Fatalf("unexpected body: %+v", body)
	}
	if s.got == nil || s.got.Guests != 2 {
		t.Fatalf("searcher got %+v, want guests=2", s.got)
	}
}

// Spec 002 R10: invalid input is a 400 and never reaches the database.
func TestSearchHotels_R10_BadRequest(t *testing.T) {
	tests := map[string]string{
		"missing city":       "/hotels?checkIn=2027-01-10&checkOut=2027-01-12",
		"NUL in city":        "/hotels?city=a%00b&checkIn=2027-01-10&checkOut=2027-01-12",
		"city not UTF-8":     "/hotels?city=a%ffb&checkIn=2027-01-10&checkOut=2027-01-12",
		"guests not numeric": "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=two",
		"past check-in":      "/hotels?city=Bangkok&checkIn=2026-12-01&checkOut=2027-01-12",
		"guests decimal":     "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=2.5",
	}
	for name, url := range tests {
		t.Run(name, func(t *testing.T) {
			s := &fakeSearcher{}
			rec := httptest.NewRecorder()
			newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			var body struct {
				Error   string `json:"error"`
				Details struct {
					Field   string `json:"field"`
					Message string `json:"message"`
				} `json:"details"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Error != "invalid_request" || body.Details.Field == "" || body.Details.Message == "" {
				t.Fatalf("body = %s, want invalid_request with field and message", rec.Body)
			}
			if s.got != nil {
				t.Fatal("searcher should not be called for invalid input")
			}
		})
	}
}

// Spec 002 R11: database errors are a 500 that leaks nothing.
func TestSearchHotels_R11_InternalError(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestRouter(&fakeSearcher{err: errors.New("pq: relation inventory does not exist")}).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"error":"internal_error"}` {
		t.Fatalf("body = %s, want only {\"error\":\"internal_error\"}", body)
	}
}

// Spec 002 R9: guests defaults to 1.
func TestSearchHotels_R9_GuestsDefaultsToOne(t *testing.T) {
	s := &fakeSearcher{}
	rec := httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if s.got == nil || s.got.Guests != 1 {
		t.Fatalf("searcher got %+v, want guests=1", s.got)
	}
}

// Spec 002 R8: no results is "data": [] with count 0, never null.
func TestSearchHotels_R8_EmptyIsArray(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestRouter(&fakeSearcher{results: nil}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12", nil))
	if !strings.Contains(rec.Body.String(), `"data":[]`) || !strings.Contains(rec.Body.String(), `"count":0`) {
		t.Fatalf("body = %s, want \"data\":[] and \"count\":0", rec.Body)
	}
}

// Spec 003 R12: invalid new parameters are a 400 on their field and never
// reach the database.
func TestSearchHotels_R12_BadRequest(t *testing.T) {
	base := "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12"
	cases := map[string]string{
		"minPrice":  "&minPrice=abc",
		"maxPrice":  "&minPrice=500&maxPrice=100",
		"stars":     "&stars=4,,5",
		"stars ":    "&stars=4&stars=5", // repeated key: 400, not silently "4"
		"limit":     "&limit=51",
		"limit ":    "&limit=10&limit=60",
		"cursor":    "&cursor=a&cursor=b",
		"minRating": "&minRating=11",
		"sort":      "&sort=name%3BDROP%20TABLE%20hotels",
	}
	for field, extra := range cases {
		t.Run(field, func(t *testing.T) {
			s := &fakeSearcher{}
			rec := httptest.NewRecorder()
			newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, base+extra, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if !strings.Contains(rec.Body.String(), `"field":"`+strings.TrimSpace(field)+`"`) {
				t.Fatalf("body = %s, want field %q", rec.Body, field)
			}
			if s.got != nil {
				t.Fatal("searcher should not be called for invalid input")
			}
		})
	}
}

// Spec 003 R1–R5: the handler passes every filter and the sort to the searcher.
func TestSearchHotels_R1_PassesFiltersAndSort(t *testing.T) {
	s := &fakeSearcher{}
	rec := httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&minPrice=1000&maxPrice=5000&stars=5,4&minRating=8&sort=price_asc", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	p := s.got
	if p == nil || p.MinPrice == nil || p.MaxPrice == nil || p.MinRating == nil {
		t.Fatalf("searcher got %+v, want every filter set", p)
	}
	if *p.MinPrice != "1000.00" || *p.MaxPrice != "5000.00" || len(p.Stars) != 2 || *p.MinRating != "8.0" || p.Sort != hotel.SortPriceAsc {
		t.Fatalf("searcher got %+v", p)
	}
}

// Spec 003 R11: a malformed cursor is a 400 and the database is never queried.
func TestSearchHotels_R11_BadCursorNeverQueries(t *testing.T) {
	for name, c := range map[string]string{
		"garbage": "not-a-cursor",
		"key abc": "eyJ2IjoxLCJrIjoiYWJjIiwiaWQiOjUsImYiOiJhYmMifQ", // {"v":1,"k":"abc","id":5,"f":"abc"}
	} {
		t.Run(name, func(t *testing.T) {
			s := &fakeSearcher{}
			rec := httptest.NewRecorder()
			newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
				"/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&cursor="+c, nil))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"field":"cursor"`) {
				t.Fatalf("status = %d, body = %s, want 400 on cursor", rec.Code, rec.Body)
			}
			if s.got != nil {
				t.Fatal("searcher should not be called for a bad cursor")
			}
		})
	}
}

// Spec 003 R15 and R8: meta gains nextCursor, null on the last page and a
// string when the searcher returned the extra row.
func TestSearchHotels_R15_MetaHasNextCursor(t *testing.T) {
	url := "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&limit=2"

	rec := httptest.NewRecorder()
	newTestRouter(&fakeSearcher{results: []hotel.Result{{ID: 1}, {ID: 2}}}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
	if !strings.Contains(rec.Body.String(), `"nextCursor":null`) || !strings.Contains(rec.Body.String(), `"count":2`) {
		t.Fatalf("last page body = %s, want count 2 and nextCursor null", rec.Body)
	}

	rec = httptest.NewRecorder()
	rows := []hotel.Result{{ID: 1, SortKey: "-9.0"}, {ID: 2, SortKey: "-8.5"}, {ID: 3, SortKey: "-8.0"}}
	newTestRouter(&fakeSearcher{results: rows}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
	var body struct {
		Data []hotel.Result `json:"data"`
		Meta struct {
			Count      int     `json:"count"`
			NextCursor *string `json:"nextCursor"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 2 || body.Meta.Count != 2 || body.Meta.NextCursor == nil || *body.Meta.NextCursor == "" {
		t.Fatalf("body = %s, want 2 rows (extra trimmed) and a nextCursor", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "-8.5") {
		t.Fatalf("body = %s, the sort key must not be sent", rec.Body)
	}

	// The cursor it handed out must be accepted when sent back, and point after row 2.
	s := &fakeSearcher{}
	rec = httptest.NewRecorder()
	newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url+"&cursor="+*body.Meta.NextCursor, nil))
	if rec.Code != http.StatusOK || s.got == nil || s.got.After == nil || s.got.After.ID != 2 || s.got.After.Key != "-8.5" {
		t.Fatalf("status = %d, body = %s, after = %+v; want the cursor accepted, after row 2", rec.Code, rec.Body, s.got)
	}
}
