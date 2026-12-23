package httpapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Spec 021: per-client limits on sign-in and sign-up. Each test builds its own
// router, limiters and clock, so no test sees another's buckets.

func limitedRouter(svc AuthService, now func() time.Time) http.Handler {
	return NewRouter(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), DB: fakePinger{}, Hotels: &fakeSearcher{},
		Now: now, Auth: svc, SignInLimit: NewSignInLimit(), SignUpLimit: NewSignUpLimit(),
	})
}

// limitClient sends requests to one limited API with a clock the test moves.
type limitClient struct {
	t   *testing.T
	h   http.Handler
	now time.Time
}

func newLimitClient(t *testing.T) *limitClient {
	c := &limitClient{t: t, now: authNow}
	c.h = limitedRouter(newFakeAuth(), func() time.Time { return c.now })
	return c
}

func realIP(ip string) http.Header { return http.Header{"X-Real-Ip": {ip}} }

// post sends an empty JSON object: 400 when served, 429 when refused.
func (c *limitClient) post(path string, header http.Header) *httptest.ResponseRecorder {
	return req{method: "POST", path: path, body: "{}", header: header}.do(c.h)
}

// served checks that n requests get through.
func (c *limitClient) served(path string, header http.Header, n int) {
	c.t.Helper()
	for i := range n {
		if rec := c.post(path, header); rec.Code != http.StatusBadRequest {
			c.t.Fatalf("%s %v, request %d of %d: %d %s, want it served (400)", path, header, i+1, n, rec.Code, rec.Body)
		}
	}
}

// refused checks that the next request gets a 429, and its Retry-After when given.
func (c *limitClient) refused(path string, header http.Header, retryAfter string) {
	c.t.Helper()
	rec := c.post(path, header)
	if rec.Code != http.StatusTooManyRequests || rec.Body.String() != `{"error":"too_many_requests"}`+"\n" {
		c.t.Fatalf("%s %v: %d %s, want a 429 too_many_requests", path, header, rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Retry-After"); retryAfter != "" && got != retryAfter {
		c.t.Fatalf("%s: Retry-After = %q, want %q", path, got, retryAfter)
	}
}

func TestAuthLimit_R4_SignInBurstThenOnePerMinute(t *testing.T) {
	c, me := newLimitClient(t), realIP("203.0.113.7")
	c.served("/auth/login", me, 10)
	c.refused("/auth/login", me, "60")
	c.now = c.now.Add(59*time.Second + 500*time.Millisecond)
	c.refused("/auth/login", me, "1") // half a second, rounded up
	c.now = c.now.Add(500 * time.Millisecond)
	c.served("/auth/login", me, 1) // refusals took nothing
	c.refused("/auth/login", me, "60")
	c.now = c.now.Add(time.Hour) // refills to 10, not to 60
	c.served("/auth/login", me, 10)
	c.refused("/auth/login", me, "60")
}

// unreadBody fails the test when the API reads it.
type unreadBody struct{ t *testing.T }

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Error("the body of a refused request was read")
	return 0, errors.New("unread")
}

func TestAuthLimit_R4_RefusedBeforeBodyIsRead(t *testing.T) {
	svc := newFakeAuth()
	svc.addUser("guest@example.com", "validpassword12", "guest")
	h := limitedRouter(svc, func() time.Time { return authNow })
	login := req{method: "POST", path: "/auth/login", body: credsBody("guest@example.com", "validpassword12")}
	for range 10 { // successful sign-ins count too
		if rec := login.do(h); rec.Code != http.StatusOK {
			t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
		}
	}
	r := httptest.NewRequest("POST", "/auth/login", unreadBody{t})
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("11th sign-in: %d, want 429", rec.Code)
	}
	if n := svc.verifyCalls.Load() + svc.dummyCalls.Load(); n != 10 {
		t.Errorf("%d password checks, want the 10 served ones only", n)
	}
}

func TestAuthLimit_R5_SignUpBurstThenOnePer12Minutes(t *testing.T) {
	c, me := newLimitClient(t), realIP("203.0.113.7")
	c.served("/auth/signup", me, 5)
	c.refused("/auth/signup", me, "720")
	c.now = c.now.Add(12*time.Minute - time.Second)
	c.refused("/auth/signup", me, "1")
	c.now = c.now.Add(time.Second)
	c.served("/auth/signup", me, 1)
	c.refused("/auth/signup", me, "720")
}

func TestAuthLimit_R6_BucketsAreSeparate(t *testing.T) {
	c, me, other := newLimitClient(t), realIP("203.0.113.7"), realIP("203.0.113.8")
	others := func() {
		t.Helper()
		for range 20 {
			if rec := (req{method: "GET", path: "/auth/me", header: me}).do(c.h); rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET /auth/me: %d, want 401", rec.Code)
			}
			if rec := (req{method: "POST", path: "/auth/logout", header: me}).do(c.h); rec.Code != http.StatusNoContent {
				t.Fatalf("POST /auth/logout: %d, want 204", rec.Code)
			}
		}
	}
	others() // not counted: both buckets are still full after them
	c.served("/auth/login", me, 10)
	c.refused("/auth/login", me, "")
	c.served("/auth/signup", me, 5)
	c.refused("/auth/signup", me, "")
	others() // not refused, with both buckets empty
	c.served("/auth/login", other, 10)
	c.served("/auth/signup", other, 5)
}

func TestAuthLimit_R7_KeyFromRealIP(t *testing.T) {
	forwarded := func(ip string, h http.Header) http.Header {
		h = h.Clone()
		h.Set("X-Forwarded-For", ip)
		return h
	}
	for _, tc := range []struct {
		name          string
		first, second http.Header
		same          bool // whether both are one client
	}{
		{"two IPv4 addresses", realIP("203.0.113.7"), realIP("203.0.113.8"), false},
		{"an IPv4 address and its mapped form", realIP("203.0.113.7"), realIP("::ffff:203.0.113.7"), true},
		{"two mapped IPv4 addresses", realIP("::ffff:203.0.113.7"), realIP("::ffff:203.0.113.8"), false},
		{"one IPv6 /64", realIP("2001:db8:1:2::1"), realIP("2001:db8:1:2:ffff::9"), true},
		{"two IPv6 /64s", realIP("2001:db8:1:2::1"), realIP("2001:db8:1:3::1"), false},
		{"X-Forwarded-For changes", forwarded("198.51.100.1", realIP("203.0.113.7")), forwarded("198.51.100.2", realIP("203.0.113.7")), true},
		{"only X-Forwarded-For", forwarded("198.51.100.1", http.Header{}), forwarded("198.51.100.2", http.Header{}), true},
		// Without one valid address, the connection's address counts (192.0.2.1 in httptest).
		{"missing", http.Header{}, realIP("192.0.2.1"), true},
		{"empty", realIP(""), realIP("192.0.2.1"), true},
		{"malformed", realIP("not-an-ip"), realIP("203.0.113.7:80"), true},
		{"a list", realIP("203.0.113.7, 203.0.113.8"), http.Header{}, true},
		{"repeated", http.Header{"X-Real-Ip": {"203.0.113.7", "203.0.113.8"}}, http.Header{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newLimitClient(t)
			c.served("/auth/login", tc.first, 10)
			c.refused("/auth/login", tc.first, "")
			if tc.same {
				c.refused("/auth/login", tc.second, "")
			} else {
				c.served("/auth/login", tc.second, 10)
			}
		})
	}
}
