package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/payment"
)

// These tests run the real router, booking service and fake provider on
// real Postgres, with spec 009's fixture rules (holds_integration_test.go).

func (it *holdIntegration) booked(roomType int64, nights int) []int {
	it.t.Helper()
	var got []int
	rows, err := it.pool.Query(context.Background(),
		`SELECT booked FROM inventory WHERE room_type_id = $1 AND night >= $2 AND night < $3 ORDER BY night`,
		roomType, night(0), night(nights))
	it.must(err)
	for rows.Next() {
		var n int
		it.must(rows.Scan(&n))
		got = append(got, n)
	}
	it.must(rows.Err())
	return got
}

// freeCancellation gives a room type the perk, so its cancels are refunded.
func (it *holdIntegration) freeCancellation(rt int64) int64 {
	it.t.Helper()
	_, err := it.pool.Exec(context.Background(), `UPDATE room_types SET free_cancellation = true WHERE id = $1`, rt)
	it.must(err)
	return rt
}

// newHold creates a hold over HTTP and returns its id.
func (it *holdIntegration) newHold(token string, rt int64, nights int) int64 {
	it.t.Helper()
	rec := postHold(token, holdJSONBody(rt, 0, nights, 2), key(fmt.Sprintf("hold-%d", time.Now().UnixNano()))).do(it.h)
	if rec.Code != http.StatusCreated {
		it.t.Fatalf("hold: %d %s", rec.Code, rec.Body)
	}
	return decodeHold(it.t, rec.Body.Bytes()).ID
}

func bookJSON(holdID int64, method string) string {
	return fmt.Sprintf(`{"holdId":%d,"paymentMethod":%q}`, holdID, method)
}

func decodeBooking(t *testing.T, b []byte) bookingJSON {
	t.Helper()
	var r struct {
		Data bookingJSON `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("body %s: %v", b, err)
	}
	return r.Data
}

// invariant is spec 010 section 6.6 for one room type: held and booked on
// every night match the live holds and bookings.
func (it *holdIntegration) invariant(rt int64) {
	it.t.Helper()
	n := it.count(`
		SELECT count(*) FROM inventory i
		WHERE i.room_type_id = $1 AND (
		  i.held <> (SELECT count(*) FROM holds h WHERE h.room_type_id = i.room_type_id
		             AND h.status = 'active' AND i.night >= h.check_in AND i.night < h.check_out)
		              + (SELECT count(*) FROM holds h JOIN bookings b ON b.hold_id = h.id
		             WHERE h.room_type_id = i.room_type_id AND h.status = 'booked' AND b.status = 'pending'
		               AND i.night >= h.check_in AND i.night < h.check_out)
		  OR i.booked <> (SELECT count(*) FROM holds h JOIN bookings b ON b.hold_id = h.id
		             WHERE h.room_type_id = i.room_type_id AND b.status = 'confirmed'
		               AND i.night >= h.check_in AND i.night < h.check_out))`, rt)
	if n != 0 {
		it.t.Errorf("inventory invariant broken on %d nights of room type %d", n, rt)
	}
}

// Spec 010 R10: concurrent bookings over HTTP.
func TestHTTPBooking_R10_ConcurrencyOverHTTP(t *testing.T) {
	t.Run("distinct keys, one hold", func(t *testing.T) {
		it := newHoldIntegration(t, false)
		rt := it.roomType(2, 5, 3, "100.00")
		_, token := it.user("guest")
		id := it.newHold(token, rt, 3)
		got := codes(raceHTTP(it.h, 20, func(i int) req {
			return postBooking(token, bookJSON(id, "pm_card_ok"), key(fmt.Sprint("k-", i)))
		}))
		if got["201"] != 1 || got["409 hold_booked"] != 19 || len(got) != 2 {
			t.Errorf("responses = %v, want 1 x 201 and 19 x 409 hold_booked", got)
		}
		if n := it.count(`SELECT count(*) FROM bookings WHERE hold_id = $1`, id); n != 1 {
			t.Errorf("%d bookings", n)
		}
		if n := it.count(`SELECT count(*) FROM fake_provider_charges c JOIN bookings b ON c.idempotency_key = 'booking-' || b.payment_key WHERE b.hold_id = $1`, id); n != 1 {
			t.Errorf("%d charges", n)
		}
		if h, b := it.held(rt, 3), it.booked(rt, 3); !slices.Equal(h, []int{0, 0, 0}) || !slices.Equal(b, []int{1, 1, 1}) {
			t.Errorf("held %v booked %v", h, b)
		}
	})

	t.Run("same key", func(t *testing.T) {
		it := newHoldIntegration(t, false)
		rt := it.roomType(2, 5, 3, "100.00")
		_, token := it.user("guest")
		id := it.newHold(token, rt, 3)
		rs := raceHTTP(it.h, 20, func(int) req { return postBooking(token, bookJSON(id, "pm_card_ok"), key("same")) })
		got := codes(rs)
		if got["201"] != 1 || got["200"]+got["202"] != 19 {
			t.Errorf("responses = %v, want 1 x 201 and 19 x 200 or 202", got)
		}
		ids := map[int64]bool{}
		for _, r := range rs {
			ids[decodeBooking(t, []byte(r.body)).ID] = true
		}
		if len(ids) != 1 {
			t.Errorf("booking ids %v, want one", ids)
		}
		if n := it.count(`SELECT count(*) FROM fake_provider_charges c JOIN bookings b ON c.idempotency_key = 'booking-' || b.payment_key WHERE b.hold_id = $1`, id); n != 1 {
			t.Errorf("%d charges", n)
		}
		for bid := range ids {
			if rec := authed("GET", fmt.Sprint("/bookings/", bid), token).do(it.h); decodeBooking(t, rec.Body.Bytes()).Status != "confirmed" {
				t.Errorf("GET after the race: %s", rec.Body)
			}
		}
	})

	t.Run("booking races the sweeper", func(t *testing.T) {
		it := newHoldIntegration(t, true)
		rt := it.roomType(2, 30, 3, "100.00")
		holdIDs := make([]int64, 20)
		tokens := make([]string, 20)
		for i := range holdIDs {
			var uid int64
			uid, tokens[i] = it.user("guest")
			// Created so that expires_at = T + 1 s.
			res, err := it.holds.CreateHold(context.Background(), hold.CreateInput{
				UserID: uid, RoomTypeID: rt, CheckIn: night(0), CheckOut: night(3), Guests: 2, IdempotencyKey: "race",
			}, pinnedNow.Add(time.Second-hold.HoldTTL))
			it.must(err)
			holdIDs[i] = res.Hold.ID
		}
		it.setNow(pinnedNow)
		var wg sync.WaitGroup
		sweepErrs := make([]error, 5)
		for w := range sweepErrs {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				_, sweepErrs[w] = it.holds.ExpireHolds(context.Background(), pinnedNow.Add(time.Second), 4)
			}(w)
		}
		rs := raceHTTP(it.h, 20, func(i int) req { return postBooking(tokens[i], bookJSON(holdIDs[i], "pm_card_ok"), key("k")) })
		wg.Wait()
		for w, err := range sweepErrs {
			if err != nil {
				t.Errorf("sweeper %d: %v", w, err)
			}
		}
		for i, r := range rs {
			status := ""
			it.must(it.pool.QueryRow(context.Background(), `SELECT status FROM holds WHERE id = $1`, holdIDs[i]).Scan(&status))
			switch {
			case r.code == 201 && status == "booked" && decodeBooking(t, []byte(r.body)).Status == "confirmed":
			case r.code == 409 && strings.Contains(r.body, "hold_not_active") && status == "expired":
			default:
				t.Errorf("hold %d: response %d %s, hold %s", i, r.code, r.body, status)
			}
		}
		it.invariant(rt)
	})
}

// Spec 010 R12: cancel over HTTP, every status, and 20 at once.
func TestHTTPCancel_R12_StatusesAndConcurrency(t *testing.T) {
	it := newHoldIntegration(t, false)
	free := it.freeCancellation(it.roomType(2, 5, 3, "100.00"))
	_, token := it.user("guest")
	_, other := it.user("guest")
	book := func(method string) bookingJSON {
		t.Helper()
		rec := postBooking(token, bookJSON(it.newHold(token, free, 3), method), key(fmt.Sprint("b-", time.Now().UnixNano()))).do(it.h)
		if rec.Code >= 300 {
			t.Fatalf("book: %d %s", rec.Code, rec.Body)
		}
		return decodeBooking(t, rec.Body.Bytes())
	}
	cancel := func(tok string, id int64) *responseRecorder {
		rec := authed("POST", fmt.Sprint("/bookings/", id, "/cancel?x=1"), tok).do(it.h)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("cancel without no-store")
		}
		return &responseRecorder{code: rec.Code, body: rec.Body.String()}
	}

	b := book("pm_card_ok")
	if r := cancel(other, b.ID); r.code != 404 {
		t.Errorf("another user's cancel: %d %s", r.code, r.body)
	}
	for _, id := range []string{"0", "01", "abc", "9223372036854775808"} {
		if rec := authed("POST", "/bookings/"+id+"/cancel", token).do(it.h); rec.Code != 400 {
			t.Errorf("id %s: %d", id, rec.Code)
		}
	}
	if rec := authed("POST", fmt.Sprint("/bookings/", b.ID, "/cancel"), "").do(it.h); rec.Code != 401 {
		t.Errorf("no cookie: %d", rec.Code)
	}
	rs := raceHTTP(it.h, 20, func(int) req { return authed("POST", fmt.Sprint("/bookings/", b.ID, "/cancel"), token) })
	first := decodeBooking(t, []byte(rs[0].body))
	for i, r := range rs {
		got := decodeBooking(t, []byte(r.body))
		if r.code != 200 || got.Status != "cancelled" || got.CancelledAt == nil || first.CancelledAt == nil ||
			*got.CancelledAt != *first.CancelledAt || got.Refund == nil || got.Refund.Amount != "300.00" {
			t.Errorf("cancel %d: %d %s", i, r.code, r.body)
		}
	}
	if bk := it.booked(free, 3); !slices.Equal(bk, []int{0, 0, 0}) {
		t.Errorf("booked after cancel: %v", bk)
	}
	if n := it.count(`SELECT count(*) FROM fake_provider_refunds f JOIN bookings b ON f.idempotency_key = 'refund-' || b.payment_key WHERE b.id = $1`, b.ID); n != 1 {
		t.Errorf("%d refunds", n)
	}

	pending := book("pm_provider_down")
	if r := cancel(token, pending.ID); r.code != 409 || !strings.Contains(r.body, "booking_not_cancellable") {
		t.Errorf("cancel pending: %d %s", r.code, r.body)
	}
	late := book("pm_card_ok")
	it.setNow(night(0).Add(time.Hour)) // check-in day
	if r := cancel(token, late.ID); r.code != 409 || !strings.Contains(r.body, "cancellation_closed") {
		t.Errorf("cancel on check-in day: %d %s", r.code, r.body)
	}
	it.invariant(free)
}

// Spec 010 R14: hotel detail and search follow bookings over HTTP.
func TestHTTPBookings_R14_SearchAndDetailReflectBookings(t *testing.T) {
	it := newHoldIntegration(t, true) // pinned clock: ExpireHolds runs below
	rt := it.roomType(2, 1, 3, "1500.00")
	_, token := it.user("guest")
	query := fmt.Sprintf("checkIn=%s&checkOut=%s&guests=2", date(0), date(3))
	left := func(step string, want int) {
		t.Helper()
		rec := req{method: "GET", path: fmt.Sprintf("/hotels/%d?%s", it.hotel, query)}.do(it.h)
		var body struct {
			Data hotel.HotelDetail `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 || len(body.Data.RoomTypes) != 1 {
			t.Fatalf("%s: detail %d %s", step, rec.Code, rec.Body)
		}
		if got := body.Data.RoomTypes[0].Availability.RoomsLeft; got != want {
			t.Errorf("%s: roomsLeft %d, want %d", step, got, want)
		}
		rec = req{method: "GET", path: "/hotels?city=" + it.city + "&" + query}.do(it.h)
		var list struct {
			Data []hotel.Result `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != 200 {
			t.Fatalf("%s: search %d %s", step, rec.Code, rec.Body)
		}
		if listed := len(list.Data) == 1; listed != (want > 0) {
			t.Errorf("%s: listed %v with %d left", step, listed, want)
		}
	}

	left("before", 1)
	rec := req{method: "GET", path: fmt.Sprintf("/hotels/%d?%s", it.hotel, query)}.do(it.h)
	var detail struct {
		Data hotel.HotelDetail `json:"data"`
	}
	it.must(json.Unmarshal(rec.Body.Bytes(), &detail))
	price := *detail.Data.RoomTypes[0].Availability.TotalPrice

	id := it.newHold(token, rt, 3)
	left("held", 0)
	rec = postBooking(token, bookJSON(id, "pm_card_ok"), key("c")).do(it.h)
	b := decodeBooking(t, rec.Body.Bytes())
	if rec.Code != 201 || b.TotalPrice != price {
		t.Errorf("book: %d %s; detail price %s", rec.Code, rec.Body, price)
	}
	left("confirmed", 0)
	if rec := authed("POST", fmt.Sprint("/bookings/", b.ID, "/cancel"), token).do(it.h); rec.Code != 200 {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	left("cancelled", 1)

	id = it.newHold(token, rt, 3)
	left("held again", 0)
	if rec := authed("POST", fmt.Sprint("/holds/", id, "/release"), token).do(it.h); rec.Code != 200 || decodeHold(t, rec.Body.Bytes()).Status != "released" {
		t.Fatalf("release: %d %s", rec.Code, rec.Body)
	}
	left("released", 1)

	id = it.newHold(token, rt, 3)
	if rec := postBooking(token, bookJSON(id, "pm_card_declined"), key("d")).do(it.h); rec.Code != 402 {
		t.Fatalf("declined: %d %s", rec.Code, rec.Body)
	}
	left("declined (hold active again)", 0)
	if _, err := it.holds.ExpireHolds(context.Background(), pinnedNow.Add(hold.HoldTTL), 100); err != nil {
		t.Fatal(err)
	}
	left("declined hold expired", 1)
	it.invariant(rt)
}

// lockedBuffer is a log sink safe for concurrent handlers.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// failingProvider fails every call with an error that names a secret-looking
// provider detail, so the test can see it never reaches a body.
type failingProvider struct{}

var errProviderRaw = errors.New("provider: upstream 503 for ch_fake_999 key=booking-secret")

func (failingProvider) Charge(context.Context, payment.ChargeRequest) (payment.Charge, error) {
	return payment.Charge{}, errProviderRaw
}

func (failingProvider) Refund(context.Context, payment.RefundRequest) (payment.Refund, error) {
	return payment.Refund{}, errProviderRaw
}

// failingBookings fails every database call, as when Postgres is down.
type failingBookings struct{}

var errDBRaw = errors.New(`ERROR: relation "bookings" does not exist (SQLSTATE 42P01)`)

func (failingBookings) Book(context.Context, booking.BookInput, time.Time) (booking.BookResult, error) {
	return booking.BookResult{}, errDBRaw
}
func (failingBookings) Cancel(context.Context, int64, int64, time.Time) (booking.Booking, error) {
	return booking.Booking{}, errDBRaw
}
func (failingBookings) Get(context.Context, int64, int64) (booking.Booking, error) {
	return booking.Booking{}, errDBRaw
}
func (failingBookings) List(context.Context, int64) ([]booking.Booking, error) {
	return nil, errDBRaw
}

// Spec 010 R16: no cookie or session in logs or bodies, and no raw database
// or provider error or provider reference in bodies, across the five
// endpoints, a database error, a provider error and a reconciler pass.
func TestBookingLogs_R16_NoSecretsLoggedOrReturned(t *testing.T) {
	// The reconciler pass below claims every due booking, so this test runs
	// at the pinned clock under the expiry test lock, like every test that
	// reconciles, and never takes another test's real-clock bookings.
	it := newHoldIntegration(t, true)
	rt := it.freeCancellation(it.roomType(2, 10, 3, "100.00"))
	_, token := it.user("guest")
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	h := it.router(logger, it.books)
	down := it.router(logger, failingBookings{})
	broken := booking.NewService(it.pool, failingProvider{}, 50*time.Millisecond)
	hBroken := it.router(logger, broken)

	var bodies []string
	send := func(handler http.Handler, q req) *responseRecorder {
		rec := q.do(handler)
		bodies = append(bodies, rec.Body.String())
		bodies = append(bodies, rec.Header().Values("Set-Cookie")...)
		return &responseRecorder{code: rec.Code, body: rec.Body.String()}
	}

	id := it.newHold(token, rt, 3)
	ok := send(h, postBooking(token, bookJSON(id, "pm_card_ok"), key("ok")))
	b := decodeBooking(t, []byte(ok.body))
	send(h, authed("GET", "/bookings", token))
	send(h, authed("GET", fmt.Sprint("/bookings/", b.ID), token))
	send(h, authed("POST", fmt.Sprint("/bookings/", b.ID, "/cancel"), token))
	send(h, authed("POST", fmt.Sprint("/holds/", it.newHold(token, rt, 3), "/release"), token))
	send(h, postBooking(token, bookJSON(it.newHold(token, rt, 3), "pm_card_declined"), key("no")))
	// A database error on every endpoint, and a provider error on a charge
	// (202) and a refund (refund left pending).
	for _, q := range []req{
		postBooking(token, bookingBody, key("db")), authed("GET", "/bookings", token),
		authed("GET", "/bookings/1", token), authed("POST", "/bookings/1/cancel", token),
	} {
		if r := send(down, q); r.code != 500 {
			t.Errorf("%s %s: %d", q.method, q.path, r.code)
		}
	}
	held := it.newHold(token, rt, 3)
	if r := send(hBroken, postBooking(token, bookJSON(held, "pm_card_ok"), key("down"))); r.code != 202 {
		t.Errorf("provider error: %d %s", r.code, r.body)
	}
	paid := decodeBooking(t, []byte(send(h, postBooking(token, bookJSON(it.newHold(token, rt, 3), "pm_card_ok"), key("paid"))).body))
	if r := send(hBroken, authed("POST", fmt.Sprint("/bookings/", paid.ID, "/cancel"), token)); r.code != 200 || !strings.Contains(r.body, `"status":"pending"`) {
		t.Errorf("refund error: %d %s", r.code, r.body)
	}
	// A reconciler pass whose provider fails, logged through RunReconciler.
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		booking.RunReconciler(ctx, reconcileOnce{broken, stop}, time.Hour, 0, func() time.Time { return pinnedNow.Add(time.Hour) }, logger, nil)
		close(done)
	}()
	<-done

	out := logs.String()
	for _, want := range []string{`"msg":"request"`, `"msg":"create booking"`, `"msg":"list bookings"`, `"msg":"cancel booking"`} {
		if !strings.Contains(out, want) {
			t.Errorf("logs have no %s", want)
		}
	}
	for _, secret := range []string{"Cookie", "Set-Cookie", sessionCookie, token} {
		if strings.Contains(out, secret) {
			t.Errorf("logs contain %q", secret)
		}
	}
	all := strings.Join(bodies, "\n")
	for _, secret := range []string{"Cookie", sessionCookie, token, "SQLSTATE", "relation", "upstream", "ch_fake_", "re_fake_", "booking-", "refund-", "payment_key", "pm_card"} {
		if strings.Contains(all, secret) {
			t.Errorf("a response contains %q", secret)
		}
	}
}

// reconcileOnce runs one real pass, then stops the loop.
type reconcileOnce struct {
	svc  *booking.Service
	stop func()
}

func (r reconcileOnce) Reconcile(ctx context.Context, now time.Time, batch int) (int, error) {
	defer r.stop()
	return r.svc.Reconcile(ctx, now, batch)
}
