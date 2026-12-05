package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/hotel"
)

func getPath(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// Spec 004 R1: 200 with data and meta.nights; dates and guests reach the repository.
func TestGetHotel_R1_OK(t *testing.T) {
	total := "4800.00"
	s := &fakeSearcher{detail: hotel.HotelDetail{ID: 42, Name: "Riverside", City: "Bangkok", Stars: 4, RoomTypes: []hotel.RoomType{
		{ID: 7, Name: "Deluxe", Capacity: 2, BasePrice: "2400.00", Availability: &hotel.Availability{Available: true, RoomsLeft: 3, TotalPrice: &total}},
	}}}
	rec := getPath(newTestRouter(s), "/hotels/42?checkIn=2027-01-10&checkOut=2027-01-12&guests=2")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		Data map[string]any `json:"data"`
		Meta map[string]any `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "name", "city", "stars", "rating", "description", "lat", "lng", "roomTypes"} {
		if _, ok := body.Data[k]; !ok {
			t.Fatalf("data has no %q: %s", k, rec.Body)
		}
	}
	if body.Data["rating"] != nil || body.Data["lat"] != nil {
		t.Fatalf("unknown rating/lat should be null: %s", rec.Body)
	}
	if body.Meta["nights"] != float64(2) {
		t.Fatalf("meta.nights = %v, want 2", body.Meta["nights"])
	}
	if !strings.Contains(rec.Body.String(), `"availability":{"available":true,"roomsLeft":3,"totalPrice":"4800.00"}`) {
		t.Fatalf("availability missing: %s", rec.Body)
	}
	if *s.gotID != 42 || s.gotDetail.Guests != 2 || s.gotDetail.Stay == nil || s.gotDetail.Stay.Nights() != 2 {
		t.Fatalf("repository got id %v params %+v", *s.gotID, s.gotDetail)
	}

	// Without dates: meta.nights is null, guests defaults to 1, roomTypes is [] not null.
	s = &fakeSearcher{detail: hotel.HotelDetail{ID: 42}}
	rec = getPath(newTestRouter(s), "/hotels/42?checkIn=&checkOut=")
	if rec.Code != http.StatusOK {
		t.Fatalf("no dates: status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"meta":{"nights":null}`) || !strings.Contains(rec.Body.String(), `"roomTypes":[]`) {
		t.Fatalf("no dates: body = %s", rec.Body)
	}
	if s.gotDetail.Stay != nil || s.gotDetail.Guests != 1 {
		t.Fatalf("no dates: repository got %+v", s.gotDetail)
	}
}

// Spec 004 R2: unknown hotel is 404 not_found.
func TestGetHotel_R2_NotFound(t *testing.T) {
	rec := getPath(newTestRouter(&fakeSearcher{err: hotel.ErrNotFound}), "/hotels/999999")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"error":"not_found"}` {
		t.Fatalf("body = %s", body)
	}
}

// Spec 004 R3: a malformed id is 400 on id and never reaches the repository.
func TestGetHotel_R3_BadIDNeverQueries(t *testing.T) {
	for _, id := range []string{"0", "-1", "abc", "1.5", "+1", "%2B1", "007", "9223372036854775808", "99999999999999999999"} {
		s := &fakeSearcher{}
		rec := getPath(newTestRouter(s), "/hotels/"+id)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", id, rec.Code)
		}
		var body struct {
			Error   string                `json:"error"`
			Details hotel.ValidationError `json:"details"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error != "invalid_request" || body.Details.Field != "id" {
			t.Fatalf("%s: body = %s", id, rec.Body)
		}
		if s.gotID != nil {
			t.Fatalf("%s: repository was queried", id)
		}
	}
	s := &fakeSearcher{}
	if rec := getPath(newTestRouter(s), "/hotels/9223372036854775807"); rec.Code != http.StatusOK || *s.gotID != 9223372036854775807 {
		t.Fatalf("largest id: status %d, repository got %v", rec.Code, s.gotID)
	}
}

// Spec 004 R11: database errors are a logged 500 that leaks nothing.
func TestGetHotel_R11_InternalError(t *testing.T) {
	var logs strings.Builder
	h := NewRouter(Deps{
		Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
		DB:     fakePinger{},
		Hotels: &fakeSearcher{err: errors.New("pq: relation room_types does not exist")},
		Now:    func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) },
	})
	rec := getPath(h, "/hotels/1")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"error":"internal_error"}` {
		t.Fatalf("body = %s", body)
	}
	if !strings.Contains(logs.String(), "room_types does not exist") {
		t.Fatalf("error was not logged: %s", logs.String())
	}
}

// Spec 004 R12: repeated checkIn, checkOut or guests is 400; others are ignored.
func TestGetHotel_R12_RepeatedParameter(t *testing.T) {
	for _, tc := range []struct{ query, field string }{
		{"checkIn=2027-01-10&checkIn=2027-01-11&checkOut=2027-01-12", "checkIn"},
		{"checkIn=2027-01-10&checkOut=2027-01-12&checkOut=2027-01-13", "checkOut"},
		{"guests=2&guests=3", "guests"},
	} {
		s := &fakeSearcher{}
		rec := getPath(newTestRouter(s), "/hotels/1?"+tc.query)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"field":"`+tc.field+`"`) {
			t.Fatalf("%s: status %d body %s", tc.query, rec.Code, rec.Body)
		}
		if s.gotID != nil {
			t.Fatalf("%s: repository was queried", tc.query)
		}
	}
	if rec := getPath(newTestRouter(&fakeSearcher{}), "/hotels/1?city=a&city=b&sort=x"); rec.Code != http.StatusOK {
		t.Fatalf("unknown repeated params: status %d body %s", rec.Code, rec.Body)
	}
}
