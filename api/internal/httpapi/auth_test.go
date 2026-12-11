package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/artaro/roomlock/api/internal/auth"
)

func errorOf(t *testing.T, rec *httptest.ResponseRecorder) (code, field string) {
	t.Helper()
	var b struct {
		Error   string      `json:"error"`
		Details *FieldError `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("body is not JSON: %s", rec.Body)
	}
	if b.Details != nil {
		field = b.Details.Field
	}
	return b.Error, field
}

// Spec 008 R4: the four checks run in order and the first failure answers.
func TestAuthValidation_R4_CheckOrderAndBoundaries(t *testing.T) {
	emoji := "\U0001F600"
	good := "validpassword12"
	cases := []struct {
		name  string
		q     req
		field string // "" means the request passes validation
	}{
		// Step 1: Content-Type.
		{"no Content-Type", req{body: credsBody("a@b.co", good), contentTypes: []string{}}, "body"},
		{"two Content-Types", req{body: credsBody("a@b.co", good), contentTypes: []string{"application/json", "application/json"}}, "body"},
		{"text/plain", req{body: credsBody("a@b.co", good), contentTypes: []string{"text/plain"}}, "body"},
		{"form", req{body: "email=a@b.co", contentTypes: []string{"application/x-www-form-urlencoded"}}, "body"},
		{"JSON with charset is fine", req{body: credsBody("a@b.co", good), contentTypes: []string{"application/json; charset=utf-8"}}, ""},
		{"JSON in capitals is fine", req{body: credsBody("a@b.co", good), contentTypes: []string{"Application/JSON"}}, ""},
		{"bad Content-Type beats bad email", req{body: credsBody("nope", good), contentTypes: []string{"text/plain"}}, "body"},

		// Step 2: body.
		{"empty body", req{body: "", contentTypes: []string{"application/json"}}, "body"},
		{"4097 bytes", req{body: `{"email":"a@b.co","password":"` + strings.Repeat("a", 4097-32) + `"}`}, "body"},
		{"invalid UTF-8", req{body: "{\"email\":\"a@b.co\",\"password\":\"validpasswor\xff\"}"}, "body"},
		{"null", req{body: "null"}, "body"},
		{"array", req{body: "[]"}, "body"},
		{"string", req{body: `"hello"`}, "body"},
		{"numeric email", req{body: `{"email":123,"password":"validpassword12"}`}, "body"},
		{"numeric password beats bad email", req{body: `{"email":"bad","password":123}`}, "body"},
		{"unknown field role", req{body: `{"email":"a@b.co","password":"validpassword12","role":"admin"}`}, "body"},
		{"trailing object", req{body: `{"email":"a@b.co","password":"validpassword12"} {"extra":1}`}, "body"},
		{"trailing garbage", req{body: `{"email":"a@b.co","password":"validpassword12"} x`}, "body"},
		{"leading whitespace is fine", req{body: " \n\t" + credsBody("a@b.co", good) + "\n"}, ""},
		{"duplicate key: last wins", req{body: `{"email":"x","email":"a@b.co","password":"validpassword12"}`}, ""},

		// Step 3: email.
		{"empty object", req{body: `{}`}, "email"},
		{"null email", req{body: `{"email":null,"password":"validpassword12"}`}, "email"},
		{"NBSP is not trimmed", req{body: credsBody("\u00a0a@b.co", good)}, "email"},
		{"4-byte email", req{body: credsBody("a@b.", good)}, "email"},
		{"bad email beats bad password", req{body: credsBody("nope", "")}, "email"},
		{"padded mixed-case email is fine", req{body: credsBody("  Art@Example.COM ", good)}, ""},

		// Step 4: password.
		{"missing password", req{body: `{"email":"a@b.co"}`}, "password"},
		{"null password", req{body: `{"email":"a@b.co","password":null}`}, "password"},
		{"NUL in password", req{body: `{"email":"a@b.co","password":"validpassword\u000012"}`}, "password"},
		{"129-byte password", req{body: credsBody("a@b.co", strings.Repeat("a", 129))}, "password"},
		{"33 emoji (132 bytes)", req{body: credsBody("a@b.co", strings.Repeat(emoji, 33))}, "password"},
		{"12 emoji (48 bytes) is fine", req{body: credsBody("a@b.co", strings.Repeat(emoji, 12))}, ""},
		{"spaces kept: 12 runes", req{body: credsBody("a@b.co", "   123456789")}, ""},
	}
	for _, path := range []string{"/auth/signup", "/auth/login"} {
		for _, tc := range cases {
			t.Run(path+" "+tc.name, func(t *testing.T) {
				svc := newFakeAuth()
				svc.addUser("a@b.co", good, "guest")
				q := tc.q
				q.method, q.path = "POST", path
				rec := q.do(authRouter(svc, nil, true))
				if got := rec.Header().Get("Cache-Control"); got != "no-store" {
					t.Errorf("Cache-Control = %q, want no-store", got)
				}
				if tc.field == "" {
					if rec.Code == http.StatusBadRequest {
						t.Fatalf("rejected a valid request: %s", rec.Body)
					}
					return
				}
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body)
				}
				if code, field := errorOf(t, rec); code != "invalid_request" || field != tc.field {
					t.Errorf("error = %s on %q, want invalid_request on %q", code, field, tc.field)
				}
				if rec.Header().Get("Set-Cookie") != "" {
					t.Error("a 400 set a cookie")
				}
				if svc.dbCalls.Load() != 0 {
					t.Error("a 400 reached the database")
				}
			})
		}
	}

	// The 12-character minimum is for signup only.
	for path, want := range map[string]int{"/auth/signup": http.StatusBadRequest, "/auth/login": http.StatusUnauthorized} {
		svc := newFakeAuth()
		svc.addUser("a@b.co", good, "guest")
		rec := req{method: "POST", path: path, body: credsBody("a@b.co", "short")}.do(authRouter(svc, nil, true))
		if rec.Code != want {
			t.Errorf("%s with a 5-character password: %d, want %d", path, rec.Code, want)
		}
	}
}

// Spec 008 R9: the session cookie's attributes, with Secure on and off.
func TestCookie_R9_Attributes(t *testing.T) {
	for _, secure := range []bool{true, false} {
		svc := newFakeAuth()
		h := authRouter(svc, nil, secure)
		rec := req{method: "POST", path: "/auth/signup", body: credsBody("a@b.co", "validpassword12")}.do(h)
		if rec.Code != http.StatusCreated {
			t.Fatalf("signup: %d %s", rec.Code, rec.Body)
		}
		set := rec.Header().Values("Set-Cookie")
		if len(set) != 1 {
			t.Fatalf("Set-Cookie headers = %q, want one", set)
		}
		token := sessionFrom(rec)
		want := "roomlock_session=" + token + "; Path=/; Max-Age=604800; HttpOnly; SameSite=Lax"
		if secure {
			want = "roomlock_session=" + token + "; Path=/; Max-Age=604800; HttpOnly; Secure; SameSite=Lax"
		}
		if set[0] != want {
			t.Errorf("secure=%v: Set-Cookie = %q, want %q", secure, set[0], want)
		}

		rec = req{method: "POST", path: "/auth/logout", cookies: cookie(token)}.do(h)
		want = "roomlock_session=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax"
		if secure {
			want = "roomlock_session=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax"
		}
		if got := rec.Header().Get("Set-Cookie"); got != want {
			t.Errorf("secure=%v: logout Set-Cookie = %q, want %q", secure, got, want)
		}
	}
}

// Spec 008 R10: bad cookies are turned away without a database query, and a
// database error is a 500. Every answer is no-store.
func TestRequireAuth_R10_RejectsBadCookiesWithoutDB(t *testing.T) {
	svc := newFakeAuth()
	svc.addUser("a@b.co", "validpassword12", "guest")
	token := svc.addSession(t, "a@b.co")

	for name, cookies := range map[string][]string{
		"missing":       nil,
		"empty":         {"roomlock_session="},
		"repeated":      {"roomlock_session=" + token, "roomlock_session=" + token},
		"42 characters": {"roomlock_session=" + token[:42]},
		"44 characters": {"roomlock_session=" + token + "A"},
		"bad alphabet":  {"roomlock_session=" + token[:42] + "+"},
		"other name":    {"session=" + token},
	} {
		t.Run(name, func(t *testing.T) {
			before := svc.dbCalls.Load()
			rec := req{method: "GET", path: "/auth/me", cookies: cookies}.do(authRouter(svc, nil, true))
			if rec.Code != http.StatusUnauthorized || rec.Body.String() != "{\"error\":\"unauthorized\"}\n" {
				t.Errorf("got %d %s, want 401 unauthorized", rec.Code, rec.Body)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("missing Cache-Control: no-store")
			}
			if svc.dbCalls.Load() != before {
				t.Error("a bad cookie reached the database")
			}
		})
	}

	// Unknown well-formed token: one lookup, then 401.
	unknown, _, _ := auth.NewToken()
	if rec := (req{method: "GET", path: "/auth/me", cookies: cookie(unknown)}).do(authRouter(svc, nil, true)); rec.Code != http.StatusUnauthorized {
		t.Errorf("unknown session: %d, want 401", rec.Code)
	}

	// Database error: 500, no details, no-store; the middleware alone too.
	down := newFakeAuth()
	down.err = errDBDown
	rec := req{method: "GET", path: "/auth/me", cookies: cookie(token)}.do(authRouter(down, nil, true))
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "{\"error\":\"internal_error\"}\n" {
		t.Errorf("db down: %d %s, want 500 internal_error", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("db down: missing Cache-Control: no-store")
	}
	standalone := RequireAuth(down, func() time.Time { return authNow }, slog.New(slog.NewTextHandler(io.Discard, nil)))(http.NotFoundHandler())
	rec = httptest.NewRecorder()
	standalone.ServeHTTP(rec, httptest.NewRequest("GET", "/bookings", nil))
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("RequireAuth outside /auth: %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

// Spec 008 R11: RequireRole fails closed and is no-store on its own.
func TestRequireRole_R11_EnforcesRoleAndFailsClosed(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := RequireRole("admin")(ok)
	for _, tc := range []struct {
		name string
		p    *auth.Principal
		want int
		body string
	}{
		{"no principal", nil, http.StatusUnauthorized, "{\"error\":\"unauthorized\"}\n"},
		{"guest", &auth.Principal{UserID: 1, Role: "guest"}, http.StatusForbidden, "{\"error\":\"forbidden\"}\n"},
		{"admin", &auth.Principal{UserID: 2, Role: "admin"}, http.StatusOK, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/admin/summary", nil)
			if tc.p != nil {
				r = r.WithContext(auth.WithPrincipal(r.Context(), *tc.p))
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.want || rec.Body.String() != tc.body {
				t.Errorf("got %d %q, want %d %q", rec.Code, rec.Body, tc.want, tc.body)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("missing Cache-Control: no-store")
			}
		})
	}
}

// Spec 008 R14: no password, hash, token or cookie in logs or JSON bodies.
func TestAuthLogs_R14_NoSecretsLoggedOrReturned(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	const password = "SuperSecretPassw0rd!"
	svc := newFakeAuth()
	h := authRouter(svc, logger, true)
	var bodies []string
	run := func(q req) *httptest.ResponseRecorder {
		rec := q.do(h)
		bodies = append(bodies, rec.Body.String())
		return rec
	}

	signup := run(req{method: "POST", path: "/auth/signup", body: credsBody("art@example.com", password)})
	token := sessionFrom(signup)
	if token == "" {
		t.Fatalf("signup: %d %s", signup.Code, signup.Body)
	}
	login := run(req{method: "POST", path: "/auth/login", body: credsBody("art@example.com", password), cookies: cookie(token)})
	token2 := sessionFrom(login)
	run(req{method: "POST", path: "/auth/login", body: credsBody("art@example.com", password+"x")})
	run(req{method: "POST", path: "/auth/login", body: credsBody("nobody@example.com", password)})
	run(req{method: "POST", path: "/auth/signup", body: credsBody("art@example.com", password)}) // 409
	run(req{method: "GET", path: "/auth/me", cookies: cookie(token2)})
	run(req{method: "GET", path: "/auth/me", cookies: []string{"roomlock_session=garbage-" + password}})
	run(req{method: "POST", path: "/auth/logout", cookies: cookie(token2)})

	svc.err = errDBDown // every database call fails from here
	run(req{method: "POST", path: "/auth/signup", body: credsBody("new@example.com", password)})
	run(req{method: "POST", path: "/auth/login", body: credsBody("art@example.com", password)})
	run(req{method: "GET", path: "/auth/me", cookies: cookie(token)})
	run(req{method: "POST", path: "/auth/logout", cookies: cookie(token)})
	run(req{method: "GET", path: "/admin/summary", cookies: cookie(token)})

	if !strings.Contains(logs.String(), errDBDown.Error()) {
		t.Fatal("the database errors were not logged, so this test checks nothing")
	}
	secrets := []string{password, "hash:" + password, token, token2, "Cookie", "Set-Cookie", "roomlock_session", "password_hash", "passwordHash"}
	for _, s := range secrets {
		if strings.Contains(logs.String(), s) {
			t.Errorf("logs contain %q:\n%s", s, logs.String())
		}
		for _, b := range bodies {
			if strings.Contains(b, s) {
				t.Errorf("a response body contains %q: %s", s, b)
			}
		}
	}
}
