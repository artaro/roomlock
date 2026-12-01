package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/hotel"
)

type fakeSearcher struct {
	results []hotel.Result
	err     error
	got     *hotel.SearchParams
}

func (f *fakeSearcher) Search(_ context.Context, p hotel.SearchParams) ([]hotel.Result, error) {
	f.got = &p
	return f.results, f.err
}

func newTestRouter(s HotelSearcher) http.Handler {
	return NewRouter(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:     fakePinger{},
		Hotels: s,
		Now:    func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) },
	})
}

func TestSearchHotelsOK(t *testing.T) {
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

func TestSearchHotelsBadRequest(t *testing.T) {
	tests := map[string]string{
		"missing city":       "/hotels?checkIn=2027-01-10&checkOut=2027-01-12",
		"guests not numeric": "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=two",
		"past check-in":      "/hotels?city=Bangkok&checkIn=2026-12-01&checkOut=2027-01-12",
	}
	for name, url := range tests {
		t.Run(name, func(t *testing.T) {
			s := &fakeSearcher{}
			rec := httptest.NewRecorder()
			newTestRouter(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			if s.got != nil {
				t.Fatal("searcher should not be called for invalid input")
			}
		})
	}
}

func TestSearchHotelsInternalError(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestRouter(&fakeSearcher{err: errors.New("boom")}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
}
