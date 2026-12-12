package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/hold"
)

// holdNow is the fake clock of the unit tests: 15:30 UTC on 2027-01-10.
var holdNow = time.Date(2027, 1, 10, 15, 30, 0, 0, time.UTC)

// fakeHolds is a HoldService that returns canned answers and counts calls.
type fakeHolds struct {
	mu      sync.Mutex
	res     hold.CreateResult
	got     hold.Hold
	err     error
	creates []hold.CreateInput
	gets    int
}

func (f *fakeHolds) CreateHold(_ context.Context, in hold.CreateInput, _ time.Time) (hold.CreateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, in)
	return f.res, f.err
}

func (f *fakeHolds) GetHold(_ context.Context, _, _ int64, _ time.Time) (hold.Hold, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	return f.got, f.err
}

func sampleHold() hold.Hold {
	created := time.Date(2027, 1, 10, 15, 30, 0, 0, time.UTC)
	return hold.Hold{
		ID: 11, HotelID: 3, RoomTypeID: 7,
		CheckIn: time.Date(2027, 1, 20, 0, 0, 0, 0, time.UTC), CheckOut: time.Date(2027, 1, 23, 0, 0, 0, 0, time.UTC),
		Nights: 3, Guests: 2, TotalPrice: "7200.00", Status: hold.StatusActive,
		CreatedAt: created, ExpiresAt: created.Add(hold.HoldTTL),
	}
}

// holdRouter is a router with a fake guest session, for handler tests.
func holdRouter(t *testing.T, holds HoldService, logger *slog.Logger) (http.Handler, string) {
	t.Helper()
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	svc := newFakeAuth()
	svc.addUser("guest@example.com", "validpassword12", "guest")
	token := svc.addSession(t, "guest@example.com")
	return NewRouter(Deps{
		Logger: logger, DB: fakePinger{}, Hotels: &fakeSearcher{}, Auth: svc,
		Now: func() time.Time { return holdNow }, Holds: holds,
	}), token
}

const holdBody = `{"roomTypeId":7,"checkIn":"2027-01-20","checkOut":"2027-01-23","guests":2}`

func key(k ...string) http.Header { return http.Header{"Idempotency-Key": k} }

func postHold(token, body string, h http.Header) req {
	q := req{method: "POST", path: "/holds", body: body, header: h}
	if token != "" {
		q.cookies = cookie(token)
	}
	return q
}

func decodeError(t *testing.T, rec interface{ Bytes() []byte }) errorBody {
	t.Helper()
	var e errorBody
	if err := json.Unmarshal(rec.Bytes(), &e); err != nil {
		t.Fatalf("body %s: %v", rec.Bytes(), err)
	}
	return e
}

// Spec 009 R2: 401 before anything else, then steps (1) to (8) in order.
func TestHTTPHoldValidation_R2_CheckOrderAndBoundaries(t *testing.T) {
	holds := &fakeHolds{res: hold.CreateResult{Hold: sampleHold(), Created: true}}
	h, token := holdRouter(t, holds, nil)
	long := strings.Repeat("k", 128)
	big := `{"roomTypeId":7,"checkIn":"2027-01-20","checkOut":"2027-01-23","guests":2,"x":"` + strings.Repeat("a", 4096) + `"}`
	with := func(field, value string) string {
		m := map[string]json.RawMessage{
			"roomTypeId": json.RawMessage(`7`), "checkIn": json.RawMessage(`"2027-01-20"`),
			"checkOut": json.RawMessage(`"2027-01-23"`), "guests": json.RawMessage(`2`),
		}
		if value == "" {
			delete(m, field)
		} else {
			m[field] = json.RawMessage(value)
		}
		b, _ := json.Marshal(m)
		return string(b)
	}

	for _, tc := range []struct {
		name  string
		q     req
		code  int
		field string
	}{
		// Authentication comes first: no key and a bad body still give 401.
		{"no cookie", postHold("", "nope", nil), 401, ""},
		{"unknown session", postHold("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "nope", nil), 401, ""},
		{"two session cookies", req{method: "POST", path: "/holds", body: holdBody, header: key("k"), cookies: append(cookie(token), cookie(token)...)}, 401, ""},
		// (1) Idempotency-Key.
		{"missing key", postHold(token, "nope", nil), 400, "Idempotency-Key"},
		{"two keys", postHold(token, holdBody, key("a", "b")), 400, "Idempotency-Key"},
		{"empty key", postHold(token, holdBody, key("")), 400, "Idempotency-Key"},
		{"spaces key", postHold(token, holdBody, key("   ")), 400, "Idempotency-Key"},
		{"padded key", postHold(token, holdBody, key(" key-1")), 400, "Idempotency-Key"},
		{"key with space", postHold(token, holdBody, key("key with space")), 400, "Idempotency-Key"},
		{"non-ASCII key", postHold(token, holdBody, key("kéy")), 400, "Idempotency-Key"},
		{"129-byte key", postHold(token, holdBody, key(long+"k")), 400, "Idempotency-Key"},
		{"key before body", postHold(token, "[]", key("")), 400, "Idempotency-Key"},
		// (2) Content-Type.
		{"no Content-Type", req{method: "POST", path: "/holds", body: holdBody, header: key("k"), cookies: cookie(token), contentTypes: []string{}}, 400, "body"},
		{"two Content-Types", req{method: "POST", path: "/holds", body: holdBody, header: key("k"), cookies: cookie(token), contentTypes: []string{"application/json", "application/json"}}, 400, "body"},
		{"text/plain", req{method: "POST", path: "/holds", body: holdBody, header: key("k"), cookies: cookie(token), contentTypes: []string{"text/plain"}}, 400, "body"},
		// (3) The body.
		{"over 4 KiB", postHold(token, big, key("k")), 400, "body"},
		{"invalid UTF-8", postHold(token, "{\"checkIn\":\"\xff\"}", key("k")), 400, "body"},
		{"empty body", req{method: "POST", path: "/holds", header: key("k"), cookies: cookie(token), contentTypes: []string{"application/json"}}, 400, "body"},
		{"null", postHold(token, "null", key("k")), 400, "body"},
		{"array", postHold(token, "[]", key("k")), 400, "body"},
		{"unknown field", postHold(token, with("status", `"active"`), key("k")), 400, "body"},
		{"userId field", postHold(token, with("userId", `1`), key("k")), 400, "body"},
		{"roomTypeId as string", postHold(token, with("roomTypeId", `"7"`), key("k")), 400, "body"},
		{"roomTypeId float", postHold(token, with("roomTypeId", `7.5`), key("k")), 400, "body"},
		{"roomTypeId exponent", postHold(token, with("roomTypeId", `1e2`), key("k")), 400, "body"},
		{"roomTypeId overflow", postHold(token, with("roomTypeId", `9223372036854775808`), key("k")), 400, "body"},
		{"guests as string", postHold(token, with("guests", `"2"`), key("k")), 400, "body"},
		{"checkIn as number", postHold(token, with("checkIn", `20270120`), key("k")), 400, "body"},
		{"trailing token", postHold(token, holdBody+"{}", key("k")), 400, "body"},
		// (4) to (8) the fields, in order.
		{"roomTypeId missing", postHold(token, with("roomTypeId", ""), key("k")), 400, "roomTypeId"},
		{"roomTypeId null", postHold(token, with("roomTypeId", "null"), key("k")), 400, "roomTypeId"},
		{"roomTypeId 0", postHold(token, with("roomTypeId", "0"), key("k")), 400, "roomTypeId"},
		{"roomTypeId negative", postHold(token, with("roomTypeId", "-1"), key("k")), 400, "roomTypeId"},
		{"checkIn missing", postHold(token, with("checkIn", ""), key("k")), 400, "checkIn"},
		{"checkIn null", postHold(token, with("checkIn", "null"), key("k")), 400, "checkIn"},
		{"checkIn empty", postHold(token, with("checkIn", `""`), key("k")), 400, "checkIn"},
		{"checkIn impossible", postHold(token, with("checkIn", `"2027-02-30"`), key("k")), 400, "checkIn"},
		{"checkIn padded", postHold(token, with("checkIn", `" 2027-01-20"`), key("k")), 400, "checkIn"},
		{"checkOut missing", postHold(token, with("checkOut", ""), key("k")), 400, "checkOut"},
		{"checkOut malformed", postHold(token, with("checkOut", `"23/01/2027"`), key("k")), 400, "checkOut"},
		{"checkIn yesterday (UTC)", postHold(token, with("checkIn", `"2027-01-09"`), key("k")), 400, "checkIn"},
		{"checkOut == checkIn", postHold(token, with("checkOut", `"2027-01-20"`), key("k")), 400, "checkOut"},
		{"31 nights", postHold(token, with("checkOut", `"2027-02-20"`), key("k")), 400, "checkOut"},
		{"guests missing", postHold(token, with("guests", ""), key("k")), 400, "guests"},
		{"guests null", postHold(token, with("guests", "null"), key("k")), 400, "guests"},
		{"guests 0", postHold(token, with("guests", "0"), key("k")), 400, "guests"},
		{"guests 11", postHold(token, with("guests", "11"), key("k")), 400, "guests"},
		{"stay before guests", postHold(token, `{"roomTypeId":7,"checkIn":"2027-01-09","checkOut":"2027-01-23","guests":0}`, key("k")), 400, "checkIn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := tc.q.do(h)
			if rec.Code != tc.code {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.code, rec.Body)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", cc)
			}
			e := decodeError(t, rec.Body)
			want := "invalid_request"
			if tc.code == 401 {
				want = "unauthorized"
			}
			if e.Error != want {
				t.Errorf("error = %q, want %q", e.Error, want)
			}
			if got := ""; e.Details != nil {
				got = e.Details.Field
				if got != tc.field {
					t.Errorf("field = %q, want %q (%s)", got, tc.field, e.Details.Message)
				}
			} else if tc.field != "" {
				t.Errorf("no details, want field %q", tc.field)
			}
		})
	}
	if len(holds.creates) != 0 {
		t.Errorf("CreateHold called %d times by invalid requests", len(holds.creates))
	}

	// Boundaries that pass: checkIn today (UTC), 30 nights, guests 1 and 10,
	// a 1-byte and a 128-byte key, Content-Type with a charset.
	for _, tc := range []struct {
		name string
		q    req
	}{
		{"today, 30 nights, guests 1", postHold(token, `{"roomTypeId":7,"checkIn":"2027-01-10","checkOut":"2027-02-09","guests":1}`, key("a"))},
		{"guests 10, 128-byte key", postHold(token, `{"roomTypeId":7,"checkIn":"2027-01-20","checkOut":"2027-01-23","guests":10}`, key(long))},
		{"charset", req{method: "POST", path: "/holds", body: holdBody, header: key("Key-1"), cookies: cookie(token), contentTypes: []string{"application/json; charset=utf-8"}}},
		{"stray query parameter", req{method: "POST", path: "/holds?debug=1", body: holdBody, header: key("key-1"), cookies: cookie(token)}},
	} {
		t.Run("accepts "+tc.name, func(t *testing.T) {
			if rec := tc.q.do(h); rec.Code != http.StatusCreated {
				t.Fatalf("status = %d; body %s", rec.Code, rec.Body)
			}
		})
	}
	last := holds.creates[len(holds.creates)-1]
	if last.UserID != 1 || last.IdempotencyKey != "key-1" || last.RoomTypeID != 7 || last.Guests != 2 {
		t.Errorf("CreateHold input = %+v, want the session's user, the key and the body", last)
	}
}

// Spec 009 R4 (and R5, R15 codes): each repository error maps to its status.
func TestHTTPCreateHold_R4_MapsErrorsAndNoStore(t *testing.T) {
	for _, tc := range []struct {
		err    error
		code   int
		errStr string
		field  string
	}{
		{hold.ErrNotFound, 404, "not_found", ""},
		{hold.ErrCapacityExceeded, 400, "invalid_request", "guests"},
		{hold.ErrNoAvailability, 409, "no_availability", ""},
		{hold.ErrIdempotencyConflict, 409, "idempotency_conflict", "Idempotency-Key"},
		{hold.ErrTooManyHolds, 409, "too_many_holds", ""},
		{errors.New(`pq: relation "holds" does not exist`), 500, "internal_error", ""},
	} {
		t.Run(tc.errStr, func(t *testing.T) {
			h, token := holdRouter(t, &fakeHolds{err: tc.err}, nil)
			rec := postHold(token, holdBody, key("k")).do(h)
			if rec.Code != tc.code || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status %d, Cache-Control %q; want %d, no-store", rec.Code, rec.Header().Get("Cache-Control"), tc.code)
			}
			e := decodeError(t, rec.Body)
			field := ""
			if e.Details != nil {
				field = e.Details.Field
			}
			if e.Error != tc.errStr || field != tc.field {
				t.Errorf("body %s, want error %q field %q", rec.Body, tc.errStr, tc.field)
			}
			if strings.Contains(rec.Body.String(), "pq:") {
				t.Errorf("raw database error in the body: %s", rec.Body)
			}
		})
	}
}

// Spec 009 R12: no cookie, session token or raw database error leaks into
// logs or bodies, across both endpoints, auth failures and the expiry loop.
func TestHoldLogs_R12_NoSecretsLoggedOrReturned(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	dbErr := errors.New(`pq: password authentication failed for user "roomlock"`)
	ok, token := holdRouter(t, &fakeHolds{res: hold.CreateResult{Hold: sampleHold(), Created: true}, got: sampleHold()}, logger)
	failing, failToken := holdRouter(t, &fakeHolds{err: dbErr}, logger)

	var bodies []string
	for _, c := range []struct {
		h http.Handler
		q req
	}{
		{ok, postHold(token, holdBody, key("k"))},
		{ok, req{method: "GET", path: "/holds/11", cookies: cookie(token)}},
		{ok, postHold("bogus-cookie-value", holdBody, key("k"))},
		{ok, req{method: "GET", path: "/holds/11", cookies: []string{sessionCookie + "=bogus-cookie-value"}}},
		{failing, postHold(failToken, holdBody, key("k"))},
		{failing, req{method: "GET", path: "/holds/11", cookies: cookie(failToken)}},
	} {
		rec := c.q.do(c.h)
		bodies = append(bodies, rec.Body.String())
		if v := rec.Header().Get("Set-Cookie"); v != "" {
			t.Errorf("%s %s set a cookie: %s", c.q.method, c.q.path, v)
		}
	}

	// The expiry loop logs its errors too.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		hold.RunExpiry(ctx, expirerFunc(func() (int, error) { cancel(); return 0, errors.New("sweep failed") }), time.Hour, 0, time.Now, logger)
		close(done)
	}()
	<-done
	hold.RunExpiry(canceledCtx(), expirerFunc(func() (int, error) { return 0, dbErr }), time.Hour, 0, time.Now, logger)

	for _, secret := range []string{token, failToken, "bogus-cookie-value", "Cookie", "Set-Cookie", sessionCookie} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("logs contain %q:\n%s", secret, logs.String())
		}
		for _, b := range bodies {
			if strings.Contains(b, secret) {
				t.Errorf("body contains %q: %s", secret, b)
			}
		}
	}
	for _, b := range bodies {
		if strings.Contains(b, "pq:") || strings.Contains(b, "password authentication") {
			t.Errorf("raw database error in a body: %s", b)
		}
	}
	if !strings.Contains(logs.String(), "create hold") || !strings.Contains(logs.String(), "get hold") {
		t.Errorf("handler errors were not logged:\n%s", logs.String())
	}
}

type expirerFunc func() (int, error)

func (f expirerFunc) ExpireHolds(context.Context, time.Time, int) (int, error) { return f() }

func canceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// holdContractCases produce every documented status of the spec 009 endpoints.
func holdContractCases(t *testing.T) []contractCase {
	t.Helper()
	expired := sampleHold()
	expired.Status = hold.StatusExpired
	router := func(f *fakeHolds) (http.Handler, string) { return holdRouter(t, f, nil) }
	created, ct := router(&fakeHolds{res: hold.CreateResult{Hold: sampleHold(), Created: true}, got: sampleHold()})
	replay, rt := router(&fakeHolds{res: hold.CreateResult{Hold: expired}, got: expired})
	errRouter := func(err error) (http.Handler, string) { return router(&fakeHolds{err: err}) }
	notFound, nt := errRouter(hold.ErrNotFound)
	full, ft := errRouter(hold.ErrNoAvailability)
	conflict, cft := errRouter(hold.ErrIdempotencyConflict)
	capped, cpt := errRouter(hold.ErrTooManyHolds)
	down, dt := errRouter(errDBDown)
	post := func(name string, h http.Handler, token string, code int) contractCase {
		return contractCase{"holds: " + name, "/holds", h, postHold(token, holdBody, key("k")), code}
	}
	get := func(name string, h http.Handler, token, id string, code int) contractCase {
		q := req{method: "GET", path: "/holds/" + id}
		if token != "" {
			q.cookies = cookie(token)
		}
		return contractCase{"hold: " + name, "/holds/{id}", h, q, code}
	}
	return []contractCase{
		post("created", created, ct, 201),
		post("replay of an expired hold", replay, rt, 200),
		{"holds: bad key", "/holds", created, postHold(ct, holdBody, key("no spaces allowed")), 400},
		post("no cookie", created, "", 401),
		post("unknown room type", notFound, nt, 404),
		post("no availability", full, ft, 409),
		post("idempotency conflict", conflict, cft, 409),
		post("too many holds", capped, cpt, 409),
		post("database error", down, dt, 500),
		get("ok", created, ct, "11", 200),
		get("expired", replay, rt, "11", 200),
		get("bad id", created, ct, "011", 400),
		get("no cookie", created, "", "11", 401),
		get("not the owner", notFound, nt, "11", 404),
		get("database error", down, dt, "11", 500),
	}
}

// Spec 009 R13: the hold endpoints match the contract (0.7.0), including all
// three 409 codes, and the contract rejects drift in them.
func TestContract_R13_HoldEndpoints(t *testing.T) {
	c := loadContract(t)
	info, _ := c.doc["info"].(map[string]any)
	if info["version"] != "0.7.0" {
		t.Errorf("info.version = %v, want 0.7.0", info["version"])
	}
	for _, tc := range holdContractCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			runContractCase(t, c, tc)
			if tc.want == http.StatusConflict {
				e := decodeError(t, tc.q.do(tc.h).Body)
				if e.Error != "no_availability" && e.Error != "idempotency_conflict" && e.Error != "too_many_holds" {
					t.Errorf("409 error = %q", e.Error)
				}
			}
		})
	}

	const good = `"id":1,"hotelId":2,"roomTypeId":3,"checkIn":"2027-01-20","checkOut":"2027-01-23","nights":3,"guests":2,"createdAt":"2027-01-10T15:30:00Z","expiresAt":"2027-01-10T15:40:00Z"`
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
		{"price as a number", "POST", "/holds", respond(201, `{"data":{`+good+`,"totalPrice":7200,"status":"active"}}`)},
		{"unknown status", "POST", "/holds", respond(201, `{"data":{`+good+`,"totalPrice":"7200.00","status":"confirmed"}}`)},
		{"user id in the hold", "GET", "/holds/{id}", respond(200, `{"data":{`+good+`,"totalPrice":"7200.00","status":"active","userId":5}}`)},
		{"idempotency key in the hold", "GET", "/holds/{id}", respond(200, `{"data":{`+good+`,"totalPrice":"7200.00","status":"active","idempotencyKey":"k"}}`)},
		{"409 on get", "GET", "/holds/{id}", respond(409, `{"error":"no_availability"}`)},
		{"unknown 409 code", "POST", "/holds", respond(409, `{"error":"sold_out"}`)},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			if err := c.check(tc.path, tc.method, tc.rec); err == nil {
				t.Fatal("the contract accepted it")
			}
		})
	}
}
