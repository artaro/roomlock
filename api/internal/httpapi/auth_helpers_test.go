package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/artaro/roomlock/api/internal/auth"
)

var authNow = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

// fakeAuth is an in-memory AuthService. Hash is "hash:" + password, so unit
// tests don't pay for Argon2id. err, when set, is what every database call
// returns.
type fakeAuth struct {
	mu       sync.Mutex
	users    map[string]auth.UserWithPassword // by email
	sessions map[string]int64                 // token hash -> user id
	nextID   int64
	err      error

	dbCalls, verifyCalls, dummyCalls atomic.Int32
}

func newFakeAuth() *fakeAuth {
	return &fakeAuth{users: map[string]auth.UserWithPassword{}, sessions: map[string]int64{}}
}

func (f *fakeAuth) Hash(_ context.Context, pw string) (string, error) { return "hash:" + pw, nil }

func (f *fakeAuth) Verify(_ context.Context, pw, h string) (bool, error) {
	f.verifyCalls.Add(1)
	return h == "hash:"+pw, nil
}

func (f *fakeAuth) VerifyDummy(context.Context, string) error {
	f.dummyCalls.Add(1)
	return nil
}

func (f *fakeAuth) db() error {
	f.dbCalls.Add(1)
	return f.err
}

func (f *fakeAuth) CreateUserWithSession(_ context.Context, email, hash string, th, old []byte, _, _ time.Time) (auth.User, error) {
	if err := f.db(); err != nil {
		return auth.User{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[email]; ok {
		return auth.User{}, auth.ErrEmailTaken
	}
	delete(f.sessions, string(old))
	f.nextID++
	u := auth.User{ID: f.nextID, Email: email, Role: "guest", CreatedAt: authNow}
	f.users[email] = auth.UserWithPassword{User: u, PasswordHash: hash}
	f.sessions[string(th)] = u.ID
	return u, nil
}

func (f *fakeAuth) UserByEmail(_ context.Context, email string) (auth.UserWithPassword, error) {
	if err := f.db(); err != nil {
		return auth.UserWithPassword{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[email]
	if !ok {
		return auth.UserWithPassword{}, auth.ErrNotFound
	}
	return u, nil
}

func (f *fakeAuth) ReplaceSession(_ context.Context, id int64, th, old []byte, _, _ time.Time) error {
	if err := f.db(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, string(old))
	f.sessions[string(th)] = id
	return nil
}

func (f *fakeAuth) SessionUser(_ context.Context, th []byte, _ time.Time) (auth.User, error) {
	if err := f.db(); err != nil {
		return auth.User{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.sessions[string(th)]
	if !ok {
		return auth.User{}, auth.ErrUnauthorized
	}
	for _, u := range f.users {
		if u.ID == id {
			return u.User, nil
		}
	}
	return auth.User{}, auth.ErrUnauthorized
}

func (f *fakeAuth) DeleteSession(_ context.Context, th []byte) error {
	if err := f.db(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, string(th))
	return nil
}

func (f *fakeAuth) AdminSummary(context.Context, time.Time) (auth.AdminSummary, error) {
	if err := f.db(); err != nil {
		return auth.AdminSummary{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s := auth.AdminSummary{Users: int64(len(f.users)), ActiveSessions: int64(len(f.sessions))}
	for _, u := range f.users {
		if u.Role == "admin" {
			s.Admins++
		}
	}
	return s, nil
}

// addSession gives a fake user a session and returns its cookie value.
func (f *fakeAuth) addSession(t *testing.T, email string) string {
	t.Helper()
	raw, hash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[string(hash)] = f.users[email].ID
	return raw
}

func (f *fakeAuth) addUser(email, password, role string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	f.users[email] = auth.UserWithPassword{
		User:         auth.User{ID: f.nextID, Email: email, Role: role, CreatedAt: authNow},
		PasswordHash: "hash:" + password,
	}
}

func authRouter(svc AuthService, logger *slog.Logger, secure bool) http.Handler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return NewRouter(Deps{
		Logger: logger, DB: fakePinger{}, Hotels: &fakeSearcher{},
		Now: func() time.Time { return authNow }, Auth: svc, CookieSecure: secure,
	})
}

// req describes one request in a test.
type req struct {
	method, path, body string
	contentTypes       []string    // nil means application/json when there is a body
	cookies            []string    // raw "name=value" pairs, sent in one Cookie header
	header             http.Header // extra headers, e.g. Idempotency-Key (spec 009)
}

func (q req) do(h http.Handler) *httptest.ResponseRecorder {
	r := httptest.NewRequest(q.method, q.path, strings.NewReader(q.body))
	if q.contentTypes == nil && q.body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, ct := range q.contentTypes {
		r.Header.Add("Content-Type", ct)
	}
	if len(q.cookies) > 0 {
		r.Header.Set("Cookie", strings.Join(q.cookies, "; "))
	}
	for name, values := range q.header {
		for _, v := range values {
			r.Header.Add(name, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func credsBody(email, password string) string {
	return fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)
}

// sessionFrom returns the roomlock_session value a response set, or "".
func sessionFrom(rec *httptest.ResponseRecorder) string {
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			return c.Value
		}
	}
	return ""
}

func cookie(token string) []string { return []string{sessionCookie + "=" + token} }

// integration gives a test a router on real Postgres with the real Argon2id
// hasher. Each test uses its own email domain, and its users (and, through
// ON DELETE CASCADE, their sessions) are deleted afterwards.
type integration struct {
	h      http.Handler
	pool   *pgxpool.Pool
	svc    *countingService
	domain string
}

// countingService counts Argon2id calls on the real service.
type countingService struct {
	auth.Service
	verify, dummy atomic.Int32
}

func (c *countingService) Verify(ctx context.Context, pw, h string) (bool, error) {
	c.verify.Add(1)
	return c.Service.Verify(ctx, pw, h)
}

func (c *countingService) VerifyDummy(ctx context.Context, pw string) error {
	c.dummy.Add(1)
	return c.Service.VerifyDummy(ctx, pw)
}

func newIntegration(t *testing.T) *integration {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	// Deleting a user checks holds, bookings and sent_emails for references,
	// so it can deadlock with cmd/seed's TRUNCATE of the catalog: hold the
	// catalog test lock shared, as every test touching those tables does.
	advisoryLock(t, url, `SELECT pg_advisory_lock_shared($1)`, catalogTestLock)
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	hasher, err := auth.NewHasher()
	if err != nil {
		t.Fatal(err)
	}
	it := &integration{
		pool:   pool,
		svc:    &countingService{Service: auth.Service{Repository: auth.NewRepository(pool), Hasher: hasher}},
		domain: fmt.Sprintf("t%d.example.com", time.Now().UnixNano()),
	}
	it.h = NewRouter(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), DB: pool, Hotels: &fakeSearcher{},
		Auth: it.svc, CookieSecure: true,
	})
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE email LIKE '%@' || $1`, it.domain)
		pool.Close()
	})
	return it
}

func (it *integration) email(local string) string { return local + "@" + it.domain }

// signUp creates an account and returns its session token.
func (it *integration) signUp(t *testing.T, email, password string) string {
	t.Helper()
	rec := req{method: "POST", path: "/auth/signup", body: credsBody(email, password)}.do(it.h)
	if rec.Code != http.StatusCreated {
		t.Fatalf("signup %s: %d %s", email, rec.Code, rec.Body)
	}
	return sessionFrom(rec)
}

func (it *integration) sessionCount(t *testing.T, email string) int {
	t.Helper()
	var n int
	if err := it.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.email = $1`, email).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var errDBDown = errors.New("db down: connection refused")
