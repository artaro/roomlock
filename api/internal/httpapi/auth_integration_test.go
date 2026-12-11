package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"sync"
	"testing"

	"github.com/artaro/roomlock/api/internal/auth"
)

// These tests use real Postgres and the real Argon2id hasher. They run in CI
// and are skipped locally unless TEST_DATABASE_URL is set.

const pw = "correct horse battery"

type userBody struct {
	Data struct {
		ID        int64  `json:"id"`
		Email     string `json:"email"`
		Role      string `json:"role"`
		CreatedAt string `json:"createdAt"`
	} `json:"data"`
}

func decodeUser(t *testing.T, b []byte) userBody {
	t.Helper()
	var u userBody
	if err := json.Unmarshal(b, &u); err != nil {
		t.Fatalf("body %s: %v", b, err)
	}
	return u
}

// Spec 008 R3: 20 logins at once all finish with 200 or 401, never 500.
func TestLogin_R3_ConcurrentSemaphoreBounded(t *testing.T) {
	it := newIntegration(t)
	email := it.email("rush")
	it.signUp(t, email, pw)

	codes := make([]int, 20)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			password := pw
			if i%2 == 1 {
				password = "wrong password!"
			}
			codes[i] = req{method: "POST", path: "/auth/login", body: credsBody(email, password)}.do(it.h).Code
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		want := http.StatusOK
		if i%2 == 1 {
			want = http.StatusUnauthorized
		}
		if c != want {
			t.Errorf("login %d: status %d, want %d", i, c, want)
		}
	}
}

// Spec 008 R5: signup creates a guest and a session, with a UTC createdAt.
func TestSignup_R5_CreatesGuestAndSession(t *testing.T) {
	it := newIntegration(t)
	rec := req{method: "POST", path: "/auth/signup", body: credsBody("  New.User@"+it.domain+" ", pw)}.do(it.h)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	u := decodeUser(t, rec.Body.Bytes())
	if u.Data.Email != it.email("new.user") || u.Data.Role != "guest" || u.Data.ID == 0 {
		t.Errorf("user = %+v", u.Data)
	}
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`).MatchString(u.Data.CreatedAt) {
		t.Errorf("createdAt = %q, want RFC 3339 UTC with Z", u.Data.CreatedAt)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("missing Cache-Control: no-store")
	}
	token := sessionFrom(rec)
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(token) {
		t.Errorf("cookie token %q is not 43 base64url characters", token)
	}
	if n := it.sessionCount(t, u.Data.Email); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
	var hash string
	if err := it.pool.QueryRow(context.Background(), `SELECT password_hash FROM users WHERE id = $1`, u.Data.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\$argon2id\$v=19\$m=19456,t=2,p=1\$`).MatchString(hash) {
		t.Errorf("stored hash %q is not Argon2id", hash)
	}

	// Signing up while signed in ends the old session.
	rec = req{method: "POST", path: "/auth/signup", body: credsBody(it.email("second"), pw), cookies: cookie(token)}.do(it.h)
	if rec.Code != http.StatusCreated {
		t.Fatalf("second signup: %d %s", rec.Code, rec.Body)
	}
	if n := it.sessionCount(t, u.Data.Email); n != 0 {
		t.Errorf("old session survived a new signup: %d sessions", n)
	}
}

// Spec 008 R5: a taken email (any case or padding) is 409 with no cookie.
func TestSignup_R5_DuplicateEmailConflict(t *testing.T) {
	it := newIntegration(t)
	it.signUp(t, it.email("art"), pw)
	rec := req{method: "POST", path: "/auth/signup", body: credsBody(" ART@"+it.domain, "another password")}.do(it.h)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409: %s", rec.Code, rec.Body)
	}
	want := `{"error":"conflict","details":{"field":"email","message":"an account with this email already exists"}}` + "\n"
	if rec.Body.String() != want {
		t.Errorf("body = %s, want %s", rec.Body, want)
	}
	if rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v, want no Set-Cookie and no-store", rec.Header())
	}
}

// Spec 008 R5: two signups for one email at once: one 201, one 409, no 500.
func TestSignup_R5_ConcurrentDuplicateEmail(t *testing.T) {
	it := newIntegration(t)
	for round := 0; round < 5; round++ {
		email := it.email("race" + string(rune('a'+round)))
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				codes[i] = req{method: "POST", path: "/auth/signup", body: credsBody(email, pw)}.do(it.h).Code
			}(i)
		}
		wg.Wait()
		sort.Ints(codes)
		if codes[0] != http.StatusCreated || codes[1] != http.StatusConflict {
			t.Errorf("round %d: statuses %v, want one 201 and one 409", round, codes)
		}
	}
}

// Spec 008 R6: login issues a new token and ends the session it was sent with.
func TestLogin_R6_ValidCredentialsRotatesSession(t *testing.T) {
	it := newIntegration(t)
	email := it.email("art")
	old := it.signUp(t, email, pw)

	rec := req{method: "POST", path: "/auth/login", body: credsBody(" Art@"+it.domain, pw), cookies: cookie(old)}.do(it.h)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if u := decodeUser(t, rec.Body.Bytes()); u.Data.Email != email || u.Data.Role != "guest" {
		t.Errorf("user = %+v", u.Data)
	}
	fresh := sessionFrom(rec)
	if fresh == "" || fresh == old {
		t.Fatalf("login token %q, want a new one", fresh)
	}
	if code := (req{method: "GET", path: "/auth/me", cookies: cookie(old)}).do(it.h).Code; code != http.StatusUnauthorized {
		t.Errorf("old token after login: %d, want 401", code)
	}
	if code := (req{method: "GET", path: "/auth/me", cookies: cookie(fresh)}).do(it.h).Code; code != http.StatusOK {
		t.Errorf("new token: %d, want 200", code)
	}
	if n := it.sessionCount(t, email); n != 1 {
		t.Errorf("%d sessions after login, want 1", n)
	}

	// A login without a cookie adds a second session (another device).
	req{method: "POST", path: "/auth/login", body: credsBody(email, pw)}.do(it.h)
	if n := it.sessionCount(t, email); n != 2 {
		t.Errorf("%d sessions after a second device, want 2", n)
	}
}

// Spec 008 R6: unknown email and wrong password both run Argon2id and get
// the identical 401, with no cookie.
func TestLogin_R6_InvalidCredentialsNoEnumeration(t *testing.T) {
	it := newIntegration(t)
	it.signUp(t, it.email("art"), pw)

	wrong := req{method: "POST", path: "/auth/login", body: credsBody(it.email("art"), "wrong password")}.do(it.h)
	unknown := req{method: "POST", path: "/auth/login", body: credsBody(it.email("nobody"), "wrong password")}.do(it.h)
	short := req{method: "POST", path: "/auth/login", body: credsBody(it.email("art"), "x")}.do(it.h)
	for name, rec := range map[string]*struct {
		code int
		body string
		h    http.Header
	}{
		"wrong password":       {wrong.Code, wrong.Body.String(), wrong.Header()},
		"unknown email":        {unknown.Code, unknown.Body.String(), unknown.Header()},
		"short wrong password": {short.Code, short.Body.String(), short.Header()},
	} {
		if rec.code != http.StatusUnauthorized || rec.body != "{\"error\":\"invalid_credentials\"}\n" {
			t.Errorf("%s: %d %s, want 401 invalid_credentials", name, rec.code, rec.body)
		}
		if rec.h.Get("Set-Cookie") != "" || rec.h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: headers %v", name, rec.h)
		}
	}
	if v, d := it.svc.verify.Load(), it.svc.dummy.Load(); v != 2 || d != 1 {
		t.Errorf("Verify ran %d times and VerifyDummy %d, want 2 and 1", v, d)
	}
}

// Spec 008 R7: logout deletes the session and clears the cookie, and is a
// 204 in every case except a failed delete.
func TestLogout_R7_RevokesSessionAndClearsCookie(t *testing.T) {
	it := newIntegration(t)
	email := it.email("art")
	token := it.signUp(t, email, pw)
	other := it.signUp(t, it.email("other"), pw)

	rec := req{method: "POST", path: "/auth/logout", cookies: cookie(token)}.do(it.h)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("logout: %d %q, want 204 and no body", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Set-Cookie"); got != "roomlock_session=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax" {
		t.Errorf("Set-Cookie = %q", got)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("missing Cache-Control: no-store")
	}
	if n := it.sessionCount(t, email); n != 0 {
		t.Errorf("%d sessions left after logout", n)
	}
	if code := (req{method: "GET", path: "/auth/me", cookies: cookie(token)}).do(it.h).Code; code != http.StatusUnauthorized {
		t.Errorf("/auth/me after logout: %d, want 401", code)
	}

	for name, q := range map[string]req{
		"again (already revoked)":                {cookies: cookie(token)},
		"no cookie":                              {},
		"malformed cookie":                       {cookies: []string{"roomlock_session=nope"}},
		"repeated cookies":                       {cookies: []string{"roomlock_session=" + other, "roomlock_session=" + other}},
		"a body without Content-Type is ignored": {body: "anything", contentTypes: []string{}},
	} {
		q.method, q.path = "POST", "/auth/logout"
		rec := q.do(it.h)
		if rec.Code != http.StatusNoContent || rec.Header().Get("Set-Cookie") == "" {
			t.Errorf("%s: %d, Set-Cookie %q; want 204 with a clearing cookie", name, rec.Code, rec.Header().Get("Set-Cookie"))
		}
	}
	if n := it.sessionCount(t, it.email("other")); n != 1 {
		t.Errorf("repeated cookies deleted a session: %d left, want 1", n)
	}

	// A failed delete is a 500 that leaves the cookie alone.
	down := newFakeAuth()
	down.err = errDBDown
	rec = req{method: "POST", path: "/auth/logout", cookies: cookie(token)}.do(authRouter(down, nil, true))
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("db down: %d, headers %v; want 500, no Set-Cookie, no-store", rec.Code, rec.Header())
	}
}

// Spec 008 R10: /auth/me returns the signed-in user, and sees role changes
// at once.
func TestAuthMe_R10_ReturnsCurrentUser(t *testing.T) {
	it := newIntegration(t)
	email := it.email("art")
	token := it.signUp(t, email, pw)

	rec := req{method: "GET", path: "/auth/me", cookies: cookie(token)}.do(it.h)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if u := decodeUser(t, rec.Body.Bytes()); u.Data.Email != email || u.Data.Role != "guest" {
		t.Errorf("user = %+v", u.Data)
	}
	if err := auth.NewRepository(it.pool).SetUserRole(context.Background(), email, "admin"); err != nil {
		t.Fatal(err)
	}
	rec = req{method: "GET", path: "/auth/me", cookies: cookie(token)}.do(it.h)
	if u := decodeUser(t, rec.Body.Bytes()); u.Data.Role != "admin" {
		t.Errorf("role after promotion = %q, want admin", u.Data.Role)
	}
}

// Spec 008 R11: /admin/summary is for admins only; demotion and deletion
// apply on the next request; public routes stay public.
func TestAdminSummary_R11_AdminOnlyAndPublicRoutesUnchanged(t *testing.T) {
	it := newIntegration(t)
	email := it.email("boss")
	token := it.signUp(t, email, pw)
	repo := auth.NewRepository(it.pool)
	ctx := context.Background()

	get := func(cookies []string) (int, string) {
		rec := req{method: "GET", path: "/admin/summary", cookies: cookies}.do(it.h)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("missing Cache-Control: no-store on %d", rec.Code)
		}
		return rec.Code, rec.Body.String()
	}
	if code, _ := get(nil); code != http.StatusUnauthorized {
		t.Errorf("no cookie: %d, want 401", code)
	}
	if code, body := get(cookie(token)); code != http.StatusForbidden || body != "{\"error\":\"forbidden\"}\n" {
		t.Errorf("guest: %d %s, want 403 forbidden", code, body)
	}

	if err := repo.SetUserRole(ctx, email, "admin"); err != nil {
		t.Fatal(err)
	}
	code, body := get(cookie(token))
	if code != http.StatusOK {
		t.Fatalf("admin: %d %s", code, body)
	}
	var s struct {
		Data struct{ Users, Admins, ActiveSessions int64 } `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatal(err)
	}
	var users, admins, active int64
	if err := it.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM users WHERE role = 'admin'),
		(SELECT count(*) FROM sessions WHERE expires_at > now())`).Scan(&users, &admins, &active); err != nil {
		t.Fatal(err)
	}
	// Other test packages may write at the same time, so compare loosely.
	if s.Data.Users < 1 || s.Data.Admins < 1 || s.Data.ActiveSessions < 1 || s.Data.Users > users+5 || s.Data.Admins > admins+5 {
		t.Errorf("summary = %+v; database has %d users, %d admins, %d active sessions", s.Data, users, admins, active)
	}

	if err := repo.SetUserRole(ctx, email, "guest"); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(cookie(token)); code != http.StatusForbidden {
		t.Errorf("after demotion: %d, want 403", code)
	}
	if _, err := it.pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(cookie(token)); code != http.StatusUnauthorized {
		t.Errorf("after deleting the user: %d, want 401", code)
	}

	// Public routes need no cookie.
	for _, path := range []string{"/healthz", "/readyz", "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12", "/hotels/1"} {
		rec := req{method: "GET", path: path}.do(it.h)
		if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden || rec.Header().Get("Cache-Control") == "no-store" {
			t.Errorf("GET %s: %d, Cache-Control %q; want public", path, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
}
