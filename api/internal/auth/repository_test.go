package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// These tests need a migrated Postgres. They run in CI and are skipped
// locally unless TEST_DATABASE_URL is set. Each runs in a transaction that is
// rolled back, so the database is left untouched.
// catalogTestLock: same value in cmd/seed, internal/hotel, internal/hold,
// internal/booking, internal/outbox and internal/httpapi.
const catalogTestLock = 20091

func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// Deleting a user checks holds, bookings and sent_emails for references,
	// so it can deadlock with cmd/seed's TRUNCATE of the catalog: hold the
	// catalog test lock shared for the connection's life, as every test
	// touching those tables does.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, catalogTestLock); err != nil {
		t.Fatalf("catalog test lock: %v", err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	t.Cleanup(func() {
		_ = tx.Rollback(ctx)
		_ = conn.Close(ctx)
	})
	return tx
}

// failsIn runs sql in a savepoint and reports whether Postgres rejected it.
func failsIn(t *testing.T, tx pgx.Tx, sql string, args ...any) bool {
	t.Helper()
	ctx := context.Background()
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sp.Exec(ctx, sql, args...)
	_ = sp.Rollback(ctx)
	return err != nil
}

func hashOf(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// Spec 008 R1: the email check, the sessions table's checks, and the cascade.
func TestMigration_R1_AuthSchemaConstraints(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()

	for _, email := range []string{"Art@example.com", " art@example.com", "art@example.com ", "a@b."[:3] + "c", "a@" + strings.Repeat("b", 249) + ".com"} {
		if !failsIn(t, tx, `INSERT INTO users (email, password_hash) VALUES ($1, 'x')`, email) {
			t.Errorf("users accepted unnormalized email %q", email)
		}
	}
	var userID int64
	if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('art@example.com', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("normalized email rejected: %v", err)
	}

	now := time.Now()
	if !failsIn(t, tx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`, make([]byte, 31), userID, now, now.Add(time.Hour)) {
		t.Error("sessions accepted a 31-byte token_hash")
	}
	if !failsIn(t, tx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`, make([]byte, 33), userID, now, now.Add(time.Hour)) {
		t.Error("sessions accepted a 33-byte token_hash")
	}
	if !failsIn(t, tx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $3)`, hashOf("a"), userID, now) {
		t.Error("sessions accepted expires_at = created_at")
	}
	if !failsIn(t, tx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`, hashOf("a"), userID+1000000, now, now.Add(time.Hour)) {
		t.Error("sessions accepted an unknown user_id")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`, hashOf("a"), userID, now, now.Add(time.Hour)); err != nil {
		t.Fatalf("valid session rejected: %v", err)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id = $1`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("deleting the user left %d sessions, want 0 (ON DELETE CASCADE)", n)
	}

	var indexes int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE tablename = 'sessions' AND indexname IN ('sessions_user_id_idx', 'sessions_expires_at_idx')`).Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if indexes != 2 {
		t.Errorf("found %d of the 2 sessions indexes", indexes)
	}
}

// Spec 008 R5 (repository part): one transaction for user and session, the
// old session goes, and a duplicate email is ErrEmailTaken.
func TestRepository_R5_CreateUserWithSession(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	repo := NewRepository(tx)
	now := time.Now()

	first, err := repo.CreateUserWithSession(ctx, "old@example.com", "h", hashOf("old"), nil, now, now.Add(SessionTTL))
	if err != nil {
		t.Fatal(err)
	}
	u, err := repo.CreateUserWithSession(ctx, "new@example.com", "h", hashOf("new"), hashOf("old"), now, now.Add(SessionTTL))
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != "guest" || u.Email != "new@example.com" || u.CreatedAt.Location() != time.UTC {
		t.Errorf("user = %+v, want a guest with a UTC createdAt", u)
	}
	if _, err := repo.SessionUser(ctx, hashOf("old"), now); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("old session still active after signup: %v", err)
	}
	if got, err := repo.SessionUser(ctx, hashOf("new"), now); err != nil || got.ID != u.ID {
		t.Errorf("new session user = %+v, %v; want user %d", got, err, u.ID)
	}

	_, err = repo.CreateUserWithSession(ctx, "old@example.com", "h", hashOf("dup"), nil, now, now.Add(SessionTTL))
	if !errors.Is(err, ErrEmailTaken) {
		t.Errorf("duplicate email err = %v, want ErrEmailTaken", err)
	}
	if _, err := repo.SessionUser(ctx, hashOf("dup"), now); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("a failed signup left a session behind: %v", err)
	}
	if got, err := repo.UserByEmail(ctx, "old@example.com"); err != nil || got.ID != first.ID || got.PasswordHash != "h" {
		t.Errorf("UserByEmail = %+v, %v", got, err)
	}
	if _, err := repo.UserByEmail(ctx, "nobody@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("UserByEmail(unknown) err = %v, want ErrNotFound", err)
	}
}

// Spec 008 R8: Postgres holds SHA-256(token), never the token; expires_at ==
// now is expired; role changes and user deletion take effect at once.
func TestSession_R8_HashedAtRestAndExpiryBoundary(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	repo := NewRepository(tx)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	raw, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	u, err := repo.CreateUserWithSession(ctx, "art@example.com", "h", hash, nil, now, now.Add(SessionTTL))
	if err != nil {
		t.Fatal(err)
	}

	var stored []byte
	var expires time.Time
	if err := tx.QueryRow(ctx, `SELECT token_hash, expires_at FROM sessions WHERE user_id = $1`, u.ID).Scan(&stored, &expires); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(raw)) || !bytes.Equal(stored, hashOf(raw)) {
		t.Errorf("token_hash = %x, want SHA-256 of the token", stored)
	}
	if !expires.Equal(now.Add(7 * 24 * time.Hour)) {
		t.Errorf("expires_at = %v, want now + 7 days", expires)
	}

	if _, err := repo.SessionUser(ctx, hash, expires.Add(-time.Microsecond)); err != nil {
		t.Errorf("session rejected just before expiry: %v", err)
	}
	if _, err := repo.SessionUser(ctx, hash, expires); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("session at expires_at == now: err = %v, want ErrUnauthorized", err)
	}
	if _, err := repo.SessionUser(ctx, hashOf(raw+"x"), now); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("unknown token: err = %v, want ErrUnauthorized", err)
	}

	if err := repo.SetUserRole(ctx, "art@example.com", "admin"); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.SessionUser(ctx, hash, now); got.Role != "admin" {
		t.Errorf("role after promotion = %q, want admin", got.Role)
	}
	if err := repo.SetUserRole(ctx, "art@example.com", "admin"); err != nil {
		t.Errorf("setting the same role again: %v", err)
	}
	if err := repo.SetUserRole(ctx, "nobody@example.com", "admin"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetUserRole(unknown) err = %v, want ErrNotFound", err)
	}

	// A new login replaces the old session.
	_, newHash, _ := NewToken()
	if err := repo.ReplaceSession(ctx, u.ID, newHash, hash, now, now.Add(SessionTTL)); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SessionUser(ctx, hash, now); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("replaced session still active: %v", err)
	}
	sum, err := repo.AdminSummary(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Admins < 1 || sum.Users < 1 || sum.ActiveSessions < 1 {
		t.Errorf("AdminSummary = %+v, want at least 1 of each", sum)
	}

	if err := repo.DeleteSession(ctx, hashOf("never existed")); err != nil {
		t.Errorf("deleting an unknown session: %v", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SessionUser(ctx, newHash, now); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("session of a deleted user: err = %v, want ErrUnauthorized", err)
	}
}

type countingDeleter struct {
	calls atomic.Int32
	err   error
}

func (c *countingDeleter) DeleteExpiredSessions(context.Context, time.Time) (int64, error) {
	c.calls.Add(1)
	return 0, c.err
}

// Spec 008 R13: expired sessions are deleted (expires_at <= now), and the
// cleanup loop stops when its context is cancelled.
func TestSessionCleanup_R13_DeletesExpiredAndStopsOnCancel(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// The loop: runs at start and on every tick, survives errors, stops on cancel.
	store := &countingDeleter{err: errors.New("db down")}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		RunSessionCleanup(ctx, store, 5*time.Millisecond, time.Now, logger)
		close(done)
	}()
	time.Sleep(40 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanup loop did not stop after cancel")
	}
	if n := store.calls.Load(); n < 2 {
		t.Errorf("cleanup ran %d times in 40 ms at a 5 ms interval, want several", n)
	}
	if CleanupInterval != time.Hour {
		t.Errorf("CleanupInterval = %v, want 1h", CleanupInterval)
	}

	// The query, against Postgres.
	tx := testTx(t)
	bg := context.Background()
	repo := NewRepository(tx)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	var userID int64
	if err := tx.QueryRow(bg, `INSERT INTO users (email, password_hash) VALUES ('art@example.com', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(bg, `DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	for name, exp := range map[string]time.Time{"past": now.Add(-time.Hour), "now": now, "future": now.Add(time.Second)} {
		if _, err := tx.Exec(bg, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
			hashOf(name), userID, now.Add(-2*time.Hour), exp); err != nil {
			t.Fatal(err)
		}
	}
	n, err := repo.DeleteExpiredSessions(bg, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("deleted %d sessions, want 2 (past and expires_at == now)", n)
	}
	if _, err := repo.SessionUser(bg, hashOf("future"), now); err != nil {
		t.Errorf("the active session was deleted: %v", err)
	}
}
