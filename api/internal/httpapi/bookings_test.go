package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/hold"
)

// fakeBookings is a BookingService that returns canned answers and records
// what it was asked.
type fakeBookings struct {
	mu      sync.Mutex
	res     booking.BookResult
	got     booking.Booking
	list    []booking.Booking
	err     error
	books   []booking.BookInput
	cancels int
	gets    int
}

func (f *fakeBookings) Book(_ context.Context, in booking.BookInput, _ time.Time) (booking.BookResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.books = append(f.books, in)
	return f.res, f.err
}

func (f *fakeBookings) Cancel(context.Context, int64, int64, time.Time) (booking.Booking, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels++
	return f.got, f.err
}

func (f *fakeBookings) Get(context.Context, int64, int64) (booking.Booking, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	return f.got, f.err
}

func (f *fakeBookings) List(context.Context, int64) ([]booking.Booking, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.list, f.err
}

func (f *fakeBookings) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.books) + f.cancels + f.gets
}

func sampleBooking(status booking.Status) booking.Booking {
	created := time.Date(2027, 1, 10, 15, 30, 0, 0, time.UTC)
	b := booking.Booking{
		ID: 42, HoldID: 11, HotelID: 3, RoomTypeID: 7, HotelName: "Harbour Bangkok Residence", RoomTypeName: "Standard Double",
		CheckIn: time.Date(2027, 1, 20, 0, 0, 0, 0, time.UTC), CheckOut: time.Date(2027, 1, 23, 0, 0, 0, 0, time.UTC),
		Nights: 3, Guests: 2, TotalPrice: "7200.00", Status: status, FreeCancellation: true, CreatedAt: created,
	}
	switch status {
	case booking.StatusConfirmed:
		b.ConfirmedAt = &created
	case booking.StatusCancelled:
		cancelled := created.Add(time.Hour)
		b.ConfirmedAt, b.CancelledAt = &created, &cancelled
		b.Refund = &booking.Refund{Amount: "7200.00", Status: "succeeded"}
	case booking.StatusFailed:
		reason := "insufficient_funds"
		b.FailureReason = &reason
	}
	return b
}

// bookingRouter is a router with a fake guest session, for handler tests.
func bookingRouter(t *testing.T, bookings BookingService, holds HoldService, logger *slog.Logger) (http.Handler, string) {
	t.Helper()
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if holds == nil {
		holds = &fakeHolds{}
	}
	svc := newFakeAuth()
	svc.addUser("guest@example.com", "validpassword12", "guest")
	token := svc.addSession(t, "guest@example.com")
	return NewRouter(Deps{
		Logger: logger, DB: fakePinger{}, Hotels: &fakeSearcher{}, Auth: svc,
		Now: func() time.Time { return holdNow }, Holds: holds, Bookings: bookings,
	}), token
}

const bookingBody = `{"holdId":11,"paymentMethod":"pm_card_ok"}`

func postBooking(token, body string, h http.Header) req {
	q := req{method: "POST", path: "/bookings", body: body, header: h}
	if token != "" {
		q.cookies = cookie(token)
	}
	return q
}

func authed(method, path, token string) req {
	q := req{method: method, path: path}
	if token != "" {
		q.cookies = cookie(token)
	}
	return q
}

// Spec 010 R2: 401 before anything else, then steps (1) to (5) in order,
// all before the service is called.
func TestHTTPBooking_R2_CheckOrderAndBoundaries(t *testing.T) {
	svc := &fakeBookings{res: booking.BookResult{Booking: sampleBooking(booking.StatusConfirmed), Outcome: booking.Confirmed}}
	h, token := bookingRouter(t, svc, nil, nil)
	long := strings.Repeat("k", 128)
	big := `{"holdId":11,"paymentMethod":"pm_card_ok","x":"` + strings.Repeat("a", 4096) + `"}`
	pm64 := "pm_" + strings.Repeat("a", 64)

	for _, tc := range []struct {
		name  string
		q     req
		code  int
		field string
	}{
		{"no cookie", postBooking("", "nope", nil), 401, ""},
		{"unknown session", postBooking("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "nope", nil), 401, ""},
		// (1) Idempotency-Key.
		{"missing key", postBooking(token, "nope", nil), 400, "Idempotency-Key"},
		{"two keys", postBooking(token, bookingBody, key("a", "b")), 400, "Idempotency-Key"},
		{"empty key", postBooking(token, bookingBody, key("")), 400, "Idempotency-Key"},
		{"padded key", postBooking(token, bookingBody, key(" k")), 400, "Idempotency-Key"},
		{"key with space", postBooking(token, bookingBody, key("a b")), 400, "Idempotency-Key"},
		{"non-ASCII key", postBooking(token, bookingBody, key("kéy")), 400, "Idempotency-Key"},
		{"129-byte key", postBooking(token, bookingBody, key(long+"k")), 400, "Idempotency-Key"},
		{"key before a bad body", postBooking(token, "[]", nil), 400, "Idempotency-Key"},
		// (2) Content-Type.
		{"no Content-Type", req{method: "POST", path: "/bookings", body: bookingBody, header: key("k"), cookies: cookie(token), contentTypes: []string{}}, 400, "body"},
		{"two Content-Types", req{method: "POST", path: "/bookings", body: bookingBody, header: key("k"), cookies: cookie(token), contentTypes: []string{"application/json", "application/json"}}, 400, "body"},
		{"text/plain", req{method: "POST", path: "/bookings", body: bookingBody, header: key("k"), cookies: cookie(token), contentTypes: []string{"text/plain"}}, 400, "body"},
		// (3) The body.
		{"empty body", req{method: "POST", path: "/bookings", header: key("k"), cookies: cookie(token), contentTypes: []string{"application/json"}}, 400, "body"},
		{"null", postBooking(token, "null", key("k")), 400, "body"},
		{"array", postBooking(token, "[]", key("k")), 400, "body"},
		{"primitive", postBooking(token, "7", key("k")), 400, "body"},
		{"over 4 KiB", postBooking(token, big, key("k")), 400, "body"},
		{"invalid UTF-8", postBooking(token, "{\"paymentMethod\":\"\xff\"}", key("k")), 400, "body"},
		{"unknown field status", postBooking(token, `{"holdId":11,"paymentMethod":"pm_card_ok","status":"confirmed"}`, key("k")), 400, "body"},
		{"unknown field userId", postBooking(token, `{"holdId":11,"paymentMethod":"pm_card_ok","userId":1}`, key("k")), 400, "body"},
		{"unknown field totalPrice", postBooking(token, `{"holdId":11,"paymentMethod":"pm_card_ok","totalPrice":"0.00"}`, key("k")), 400, "body"},
		{"trailing tokens", postBooking(token, bookingBody+"{}", key("k")), 400, "body"},
		{"holdId as a string", postBooking(token, `{"holdId":"7","paymentMethod":"pm_card_ok"}`, key("k")), 400, "body"},
		{"holdId 7.5", postBooking(token, `{"holdId":7.5,"paymentMethod":"pm_card_ok"}`, key("k")), 400, "body"},
		{"holdId 1e2", postBooking(token, `{"holdId":1e2,"paymentMethod":"pm_card_ok"}`, key("k")), 400, "body"},
		{"holdId past int64", postBooking(token, `{"holdId":9223372036854775808,"paymentMethod":"pm_card_ok"}`, key("k")), 400, "body"},
		{"paymentMethod as a number", postBooking(token, `{"holdId":11,"paymentMethod":5}`, key("k")), 400, "body"},
		// (4) holdId.
		{"holdId missing", postBooking(token, `{"paymentMethod":"pm_card_ok"}`, key("k")), 400, "holdId"},
		{"holdId null", postBooking(token, `{"holdId":null,"paymentMethod":"pm_card_ok"}`, key("k")), 400, "holdId"},
		{"holdId 0", postBooking(token, `{"holdId":0,"paymentMethod":"pm_card_ok"}`, key("k")), 400, "holdId"},
		{"holdId -1", postBooking(token, `{"holdId":-1,"paymentMethod":"pm_card_ok"}`, key("k")), 400, "holdId"},
		{"holdId before paymentMethod", postBooking(token, `{"holdId":0,"paymentMethod":"card"}`, key("k")), 400, "holdId"},
		// (5) paymentMethod.
		{"paymentMethod missing", postBooking(token, `{"holdId":11}`, key("k")), 400, "paymentMethod"},
		{"paymentMethod null", postBooking(token, `{"holdId":11,"paymentMethod":null}`, key("k")), 400, "paymentMethod"},
		{"paymentMethod empty", postBooking(token, `{"holdId":11,"paymentMethod":""}`, key("k")), 400, "paymentMethod"},
		{"upper case", postBooking(token, `{"holdId":11,"paymentMethod":"PM_CARD_OK"}`, key("k")), 400, "paymentMethod"},
		{"no prefix", postBooking(token, `{"holdId":11,"paymentMethod":"card"}`, key("k")), 400, "paymentMethod"},
		{"prefix only", postBooking(token, `{"holdId":11,"paymentMethod":"pm_"}`, key("k")), 400, "paymentMethod"},
		{"dash", postBooking(token, `{"holdId":11,"paymentMethod":"pm_card-ok"}`, key("k")), 400, "paymentMethod"},
		{"68 bytes", postBooking(token, `{"holdId":11,"paymentMethod":"`+pm64+`a"}`, key("k")), 400, "paymentMethod"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := tc.q.do(h)
			if rec.Code != tc.code || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status %d, Cache-Control %q; want %d, no-store; body %s", rec.Code, rec.Header().Get("Cache-Control"), tc.code, rec.Body)
			}
			e := decodeError(t, rec.Body)
			if tc.code == 401 {
				if e.Error != "unauthorized" {
					t.Errorf("error %q", e.Error)
				}
				return
			}
			if e.Error != "invalid_request" || e.Details == nil || e.Details.Field != tc.field {
				t.Errorf("body %s, want field %s", rec.Body, tc.field)
			}
		})
	}
	if n := svc.calls(); n != 0 {
		t.Errorf("the service was called %d times by invalid requests", n)
	}

	// The boundaries that pass, with the key and user passed through.
	for i, body := range []string{
		`{"holdId":1,"paymentMethod":"pm_a"}`,
		`{"holdId":9223372036854775807,"paymentMethod":"` + pm64 + `"}`,
		`{"holdId":11,"paymentMethod":"pm_card_unknown"}`, // the provider declines it, not R2
		`{"holdId":11,"paymentMethod":"pm_card_ok"} `,
	} {
		k := []string{"k", long, "A.b_c:d-1", "K"}[i]
		if rec := postBooking(token, body, key(k)).do(h); rec.Code != http.StatusCreated {
			t.Errorf("%s with key %q: %d %s", body, k, rec.Code, rec.Body)
		}
	}
	if len(svc.books) != 4 || svc.books[1].HoldID != 9223372036854775807 || svc.books[1].IdempotencyKey != long || svc.books[0].UserID == 0 {
		t.Errorf("service saw %+v", svc.books)
	}
	// Stray query parameters are ignored.
	if rec := (req{method: "POST", path: "/bookings?status=confirmed", body: bookingBody, header: key("q"), cookies: cookie(token)}).do(h); rec.Code != http.StatusCreated {
		t.Errorf("with a query: %d %s", rec.Code, rec.Body)
	}
}

// Spec 010 R3: 201, no-store, and the exact JSON shape with its nulls.
func TestHTTPBooking_R3_Returns201(t *testing.T) {
	b := sampleBooking(booking.StatusConfirmed)
	h, token := bookingRouter(t, &fakeBookings{res: booking.BookResult{Booking: b, Outcome: booking.Confirmed}}, nil, nil)
	rec := postBooking(token, bookingBody, key("r3")).do(h)
	if rec.Code != http.StatusCreated || rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status %d, headers %v; body %s", rec.Code, rec.Header(), rec.Body)
	}
	const want = `{"data":{"id":42,"holdId":11,"hotelId":3,"hotelName":"Harbour Bangkok Residence","roomTypeId":7,` +
		`"roomTypeName":"Standard Double","checkIn":"2027-01-20","checkOut":"2027-01-23","nights":3,"guests":2,` +
		`"totalPrice":"7200.00","status":"confirmed","freeCancellation":true,"failureReason":null,` +
		`"createdAt":"2027-01-10T15:30:00Z","confirmedAt":"2027-01-10T15:30:00Z","cancelledAt":null,"refund":null}}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
}

// Spec 010 R4: hold and cap errors map to 404 and the three 409 codes, and
// any other error to a bare 500.
func TestHTTPBooking_R4_MapsErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
		want string
	}{
		{booking.ErrNotFound, 404, "not_found"},
		{booking.ErrHoldBooked, 409, "hold_booked"},
		{booking.ErrHoldNotActive, 409, "hold_not_active"},
		{booking.ErrTooManyBookings, 409, "too_many_bookings"},
		{errDBDown, 500, "internal_error"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			h, token := bookingRouter(t, &fakeBookings{err: tc.err}, nil, nil)
			rec := postBooking(token, bookingBody, key("k")).do(h)
			e := decodeError(t, rec.Body)
			if rec.Code != tc.code || e.Error != tc.want || e.Details != nil || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%d %s, want %d %s with no details", rec.Code, rec.Body, tc.code, tc.want)
			}
			if strings.Contains(rec.Body.String(), "refused") {
				t.Errorf("raw error in the body: %s", rec.Body)
			}
		})
	}
}

// Spec 010 R5: a decline is 402 with the message for its reason.
func TestHTTPBooking_R5_Returns402WithMessage(t *testing.T) {
	for reason, msg := range map[string]string{
		"card_declined":          "The card was declined.",
		"insufficient_funds":     "The card has insufficient funds.",
		"invalid_payment_method": "This payment method is not accepted.",
		"provider_unavailable":   "The payment could not be completed. No money was taken.",
	} {
		t.Run(reason, func(t *testing.T) {
			b := sampleBooking(booking.StatusFailed)
			b.FailureReason = &reason
			h, token := bookingRouter(t, &fakeBookings{res: booking.BookResult{Booking: b, Outcome: booking.Declined}}, nil, nil)
			rec := postBooking(token, bookingBody, key("k")).do(h)
			e := decodeError(t, rec.Body)
			if rec.Code != http.StatusPaymentRequired || e.Error != "payment_declined" || e.Details == nil ||
				e.Details.Field != "paymentMethod" || e.Details.Message != msg {
				t.Errorf("%d %s, want 402 %q", rec.Code, rec.Body, msg)
			}
		})
	}
}

// Spec 010 R6: an unknown outcome is 202 with the pending booking; a failure
// after the charge (transaction 2) is a 500.
func TestHTTPBooking_R6_Returns202Pending(t *testing.T) {
	pending := sampleBooking(booking.StatusPending)
	h, token := bookingRouter(t, &fakeBookings{res: booking.BookResult{Booking: pending, Outcome: booking.Pending}}, nil, nil)
	rec := postBooking(token, bookingBody, key("k")).do(h)
	var got struct{ Data bookingJSON }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusAccepted ||
		got.Data.Status != "pending" || got.Data.ConfirmedAt != nil || got.Data.ID != 42 {
		t.Errorf("%d %s, want 202 pending", rec.Code, rec.Body)
	}
	h, token = bookingRouter(t, &fakeBookings{err: errors.New("record charge result: deadline exceeded")}, nil, nil)
	if rec := postBooking(token, bookingBody, key("k")).do(h); rec.Code != 500 || decodeError(t, rec.Body).Error != "internal_error" {
		t.Errorf("transaction 2 failed: %d %s, want 500", rec.Code, rec.Body)
	}
}

// Spec 010 R7: a replay answers from the booking's state; a changed request
// is 409 idempotency_conflict.
func TestHTTPBooking_R7_ReplayStatuses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		res    booking.BookResult
		err    error
		code   int
		status string
	}{
		{"confirmed", booking.BookResult{Booking: sampleBooking(booking.StatusConfirmed), Outcome: booking.Replayed}, nil, 200, "confirmed"},
		{"cancelled", booking.BookResult{Booking: sampleBooking(booking.StatusCancelled), Outcome: booking.Replayed}, nil, 200, "cancelled"},
		{"pending", booking.BookResult{Booking: sampleBooking(booking.StatusPending), Outcome: booking.Pending}, nil, 202, "pending"},
		{"failed", booking.BookResult{Booking: sampleBooking(booking.StatusFailed), Outcome: booking.Declined}, nil, 402, ""},
		{"conflict", booking.BookResult{}, booking.ErrIdempotencyConflict, 409, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, token := bookingRouter(t, &fakeBookings{res: tc.res, err: tc.err}, nil, nil)
			rec := postBooking(token, bookingBody, key("k")).do(h)
			if rec.Code != tc.code {
				t.Fatalf("%d %s, want %d", rec.Code, rec.Body, tc.code)
			}
			switch tc.code {
			case 402:
				if e := decodeError(t, rec.Body); e.Details == nil || e.Details.Message != "The card has insufficient funds." {
					t.Errorf("body %s", rec.Body)
				}
			case 409:
				e := decodeError(t, rec.Body)
				if e.Error != "idempotency_conflict" || e.Details == nil || e.Details.Field != "Idempotency-Key" ||
					e.Details.Message != "this idempotency key was already used with different request parameters" {
					t.Errorf("body %s", rec.Body)
				}
			default:
				var got struct{ Data bookingJSON }
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Data.Status != tc.status {
					t.Errorf("body %s, want status %s", rec.Body, tc.status)
				}
			}
		})
	}
}

// Spec 010 R11: release answers 200, 400 before the service, 401, 404, both
// 409 codes and 500, all no-store.
func TestHTTPRelease_R11_StatusesAndNoStore(t *testing.T) {
	released := sampleHold()
	released.Status = hold.StatusReleased
	for _, tc := range []struct {
		name, id string
		holds    *fakeHolds
		anon     bool
		code     int
		want     string
	}{
		{"released", "11", &fakeHolds{got: released}, false, 200, ""},
		{"bad id", "011", &fakeHolds{}, false, 400, "invalid_request"},
		{"id past int64", "9223372036854775808", &fakeHolds{}, false, 400, "invalid_request"},
		{"no cookie", "11", &fakeHolds{}, true, 401, "unauthorized"},
		{"not the owner", "11", &fakeHolds{err: hold.ErrNotFound}, false, 404, "not_found"},
		{"booked", "11", &fakeHolds{err: hold.ErrBooked}, false, 409, "hold_booked"},
		{"expired", "11", &fakeHolds{err: hold.ErrNotActive}, false, 409, "hold_not_active"},
		{"database error", "11", &fakeHolds{err: errDBDown}, false, 500, "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, token := bookingRouter(t, &fakeBookings{}, tc.holds, nil)
			if tc.anon {
				token = ""
			}
			q := authed("POST", "/holds/"+tc.id+"/release?x=1", token)
			q.body = `{"ignored":true}`
			rec := q.do(h)
			if rec.Code != tc.code || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%d %q %s, want %d no-store", rec.Code, rec.Header().Get("Cache-Control"), rec.Body, tc.code)
			}
			if tc.code == 200 {
				if got := decodeHold(t, rec.Body.Bytes()); got.Status != "released" || got.ID != 11 {
					t.Errorf("hold %+v", got)
				}
				return
			}
			if e := decodeError(t, rec.Body); e.Error != tc.want {
				t.Errorf("error %q, want %q", e.Error, tc.want)
			}
			if tc.code == 400 && tc.holds.releases != 0 {
				t.Error("a bad id reached the service")
			}
		})
	}
}

// Spec 010 R13: GET /bookings and /bookings/{id}.
func TestHTTPBookings_R13_GetAndList(t *testing.T) {
	// An empty list is [], never null.
	h, token := bookingRouter(t, &fakeBookings{}, nil, nil)
	rec := authed("GET", "/bookings?limit=1", token).do(h)
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"data":[]}` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("empty list: %d %q %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body)
	}
	list := []booking.Booking{sampleBooking(booking.StatusCancelled), sampleBooking(booking.StatusPending)}
	list[1].ID = 41
	h, token = bookingRouter(t, &fakeBookings{list: list, got: sampleBooking(booking.StatusFailed)}, nil, nil)
	rec = authed("GET", "/bookings", token).do(h)
	var got struct{ Data []bookingJSON }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 ||
		!slices.Equal([]int64{got.Data[0].ID, got.Data[1].ID}, []int64{42, 41}) || got.Data[0].Refund == nil {
		t.Errorf("list: %d %s", rec.Code, rec.Body)
	}
	// A failed booking is still readable by its owner.
	rec = authed("GET", "/bookings/42", token).do(h)
	var one struct{ Data bookingJSON }
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil || rec.Code != 200 || one.Data.Status != "failed" ||
		one.Data.FailureReason == nil || *one.Data.FailureReason != "insufficient_funds" {
		t.Errorf("get: %d %s", rec.Code, rec.Body)
	}

	for _, tc := range []struct {
		name, path string
		svc        *fakeBookings
		anon       bool
		code       int
	}{
		{"get: bad id", "/bookings/01", &fakeBookings{}, false, 400},
		{"get: id abc", "/bookings/abc", &fakeBookings{}, false, 400},
		{"get: no cookie", "/bookings/42", &fakeBookings{}, true, 401},
		{"get: another user's", "/bookings/42", &fakeBookings{err: booking.ErrNotFound}, false, 404},
		{"get: database error", "/bookings/42", &fakeBookings{err: errDBDown}, false, 500},
		{"list: no cookie", "/bookings", &fakeBookings{}, true, 401},
		{"list: database error", "/bookings", &fakeBookings{err: errDBDown}, false, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, token := bookingRouter(t, tc.svc, nil, nil)
			if tc.anon {
				token = ""
			}
			rec := authed("GET", tc.path, token).do(h)
			if rec.Code != tc.code || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%d %s, want %d no-store", rec.Code, rec.Body, tc.code)
			}
			if tc.code == 400 && tc.svc.calls() != 0 {
				t.Error("a bad id reached the service")
			}
		})
	}
}

// bookingContractCases produce every documented status of the five spec 010
// endpoints, every 409 code included.
func bookingContractCases(t *testing.T) []contractCase {
	t.Helper()
	with := func(res booking.BookResult, err error) (http.Handler, string) {
		released := sampleHold()
		released.Status = hold.StatusReleased
		return bookingRouter(t, &fakeBookings{res: res, err: err, got: res.Booking,
			list: []booking.Booking{sampleBooking(booking.StatusCancelled), sampleBooking(booking.StatusPending)}},
			&fakeHolds{got: released, err: holdErr(err)}, nil)
	}
	result := func(s booking.Status, o booking.Outcome) booking.BookResult {
		return booking.BookResult{Booking: sampleBooking(s), Outcome: o}
	}
	var cases []contractCase
	add := func(name, path string, h http.Handler, q req, code int) {
		cases = append(cases, contractCase{name, path, h, q, code})
	}
	post := func(name string, res booking.BookResult, err error, code int) {
		h, token := with(res, err)
		add("bookings: "+name, "/bookings", h, postBooking(token, bookingBody, key("k")), code)
	}
	post("replay", result(booking.StatusCancelled, booking.Replayed), nil, 200)
	post("confirmed", result(booking.StatusConfirmed, booking.Confirmed), nil, 201)
	post("pending", result(booking.StatusPending, booking.Pending), nil, 202)
	post("declined", result(booking.StatusFailed, booking.Declined), nil, 402)
	post("unknown hold", booking.BookResult{}, booking.ErrNotFound, 404)
	post("hold booked", booking.BookResult{}, booking.ErrHoldBooked, 409)
	post("hold not active", booking.BookResult{}, booking.ErrHoldNotActive, 409)
	post("too many bookings", booking.BookResult{}, booking.ErrTooManyBookings, 409)
	post("idempotency conflict", booking.BookResult{}, booking.ErrIdempotencyConflict, 409)
	post("database error", booking.BookResult{}, errDBDown, 500)
	h, token := with(result(booking.StatusConfirmed, booking.Confirmed), nil)
	add("bookings: bad body", "/bookings", h, postBooking(token, `{"holdId":0,"paymentMethod":"pm_card_ok"}`, key("k")), 400)
	add("bookings: no cookie", "/bookings", h, postBooking("", bookingBody, key("k")), 401)
	add("bookings list: ok", "/bookings", h, authed("GET", "/bookings", token), 200)
	add("bookings list: no cookie", "/bookings", h, authed("GET", "/bookings", ""), 401)
	add("booking: failed", "/bookings/{id}", h, authed("GET", "/bookings/42", token), 200)
	add("booking: bad id", "/bookings/{id}", h, authed("GET", "/bookings/0", token), 400)
	add("booking: no cookie", "/bookings/{id}", h, authed("GET", "/bookings/42", ""), 401)
	add("cancel: bad id", "/bookings/{id}/cancel", h, authed("POST", "/bookings/-1/cancel", token), 400)
	add("cancel: no cookie", "/bookings/{id}/cancel", h, authed("POST", "/bookings/42/cancel", ""), 401)
	add("release: ok", "/holds/{id}/release", h, authed("POST", "/holds/11/release", token), 200)
	add("release: bad id", "/holds/{id}/release", h, authed("POST", "/holds/+1/release", token), 400)
	add("release: no cookie", "/holds/{id}/release", h, authed("POST", "/holds/11/release", ""), 401)
	h, token = with(result(booking.StatusCancelled, booking.Replayed), nil)
	add("cancel: cancelled with refund", "/bookings/{id}/cancel", h, authed("POST", "/bookings/42/cancel", token), 200)
	for _, e := range []struct {
		err  error
		code int
	}{
		{booking.ErrNotFound, 404}, {booking.ErrNotCancellable, 409}, {booking.ErrCancellationClosed, 409}, {errDBDown, 500},
	} {
		h, token := with(booking.BookResult{}, e.err)
		add("cancel: "+e.err.Error(), "/bookings/{id}/cancel", h, authed("POST", "/bookings/42/cancel", token), e.code)
	}
	for _, e := range []struct {
		err  error
		code int
	}{{booking.ErrNotFound, 404}, {errDBDown, 500}} {
		h, token := with(booking.BookResult{}, e.err)
		add("booking: "+e.err.Error(), "/bookings/{id}", h, authed("GET", "/bookings/42", token), e.code)
		if e.code == 500 {
			add("bookings list: "+e.err.Error(), "/bookings", h, authed("GET", "/bookings", token), 500)
		}
	}
	for _, e := range []struct {
		err  error
		code int
	}{{hold.ErrNotFound, 404}, {hold.ErrBooked, 409}, {hold.ErrNotActive, 409}, {errDBDown, 500}} {
		h, token := bookingRouter(t, &fakeBookings{}, &fakeHolds{err: e.err}, nil)
		add("release: "+e.err.Error(), "/holds/{id}/release", h, authed("POST", "/holds/11/release", token), e.code)
	}
	return cases
}

// holdErr gives the fake hold service no error for the booking errors, so
// the release cases of a booking router succeed.
func holdErr(err error) error {
	if errors.Is(err, errDBDown) {
		return err
	}
	return nil
}

// Spec 010 R17: the five endpoints match the contract (0.9.0), with every
// 409 code, and the contract rejects drift in them.
func TestContract_R17_BookingEndpoints(t *testing.T) {
	c := loadContract(t)
	info, _ := c.doc["info"].(map[string]any)
	if info["version"] != "0.9.0" {
		t.Errorf("info.version = %v, want 0.9.0", info["version"])
	}
	conflicts := map[string]bool{}
	for _, tc := range bookingContractCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			runContractCase(t, c, tc)
			if tc.want == http.StatusConflict {
				conflicts[decodeError(t, tc.q.do(tc.h).Body).Error] = true
			}
		})
	}
	for _, code := range []string{"hold_booked", "hold_not_active", "too_many_bookings", "idempotency_conflict", "booking_not_cancellable", "cancellation_closed"} {
		if !conflicts[code] {
			t.Errorf("no case produced 409 %s", code)
		}
	}

	const good = `"id":42,"holdId":11,"hotelId":3,"hotelName":"H","roomTypeId":7,"roomTypeName":"R","checkIn":"2027-01-20",` +
		`"checkOut":"2027-01-23","nights":3,"guests":2,"freeCancellation":true,"createdAt":"2027-01-10T15:30:00Z","cancelledAt":null`
	respond := func(status int, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		rec.WriteHeader(status)
		_, _ = rec.WriteString(body)
		return rec
	}
	for _, tc := range []struct {
		name, method, path string
		rec                *httptest.ResponseRecorder
	}{
		{"price as a number", "POST", "/bookings", respond(201, `{"data":{`+good+`,"totalPrice":7200,"status":"confirmed","failureReason":null,"confirmedAt":null,"refund":null}}`)},
		{"unknown status", "GET", "/bookings/{id}", respond(200, `{"data":{`+good+`,"totalPrice":"7200.00","status":"paid","failureReason":null,"confirmedAt":null,"refund":null}}`)},
		{"refund missing", "GET", "/bookings/{id}", respond(200, `{"data":{`+good+`,"totalPrice":"7200.00","status":"confirmed","failureReason":null,"confirmedAt":null}}`)},
		{"charge ref leaked", "GET", "/bookings/{id}", respond(200, `{"data":{`+good+`,"totalPrice":"7200.00","status":"confirmed","failureReason":null,"confirmedAt":null,"refund":null,"chargeRef":"ch_fake_1"}}`)},
		{"unknown failure reason", "GET", "/bookings/{id}", respond(200, `{"data":{`+good+`,"totalPrice":"7200.00","status":"failed","failureReason":"stolen","confirmedAt":null,"refund":null}}`)},
		{"refund with a ref", "POST", "/bookings/{id}/cancel", respond(200, `{"data":{`+good+`,"totalPrice":"7200.00","status":"cancelled","failureReason":null,"confirmedAt":null,"refund":{"amount":"7200.00","status":"succeeded","ref":"re_fake_1"}}}`)},
		{"null list", "GET", "/bookings", respond(200, `{"data":null}`)},
		{"unknown 409 code", "POST", "/bookings", respond(409, `{"error":"already_paid"}`)},
		{"403 on release", "POST", "/holds/{id}/release", respond(403, `{"error":"forbidden"}`)},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			if err := c.check(tc.path, tc.method, tc.rec); err == nil {
				t.Fatal("the contract accepted it")
			}
		})
	}
}
