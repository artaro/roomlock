package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Spec 008 R12: flags are checked in order before the database; the role is
// set, re-setting it is fine, and an unknown email fails.
func TestPromote_R12_UpdatesRoleAndValidatesFlags(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	const noDB = "postgres://nobody@127.0.0.1:1/none" // never reached by a failing check

	for _, tc := range []struct {
		name, url, want string
		args            []string
	}{
		{"extra argument", noDB, "unexpected arguments", []string{"-email", "a@b.co", "-role", "admin", "extra"}},
		{"extra argument beats a bad email", noDB, "unexpected arguments", []string{"-email", "bad", "extra"}},
		{"missing email", noDB, "-email", []string{"-role", "admin"}},
		{"invalid email", noDB, "-email", []string{"-email", "not-an-email", "-role", "admin"}},
		{"bad email beats a bad role", noDB, "-email", []string{"-email", "bad", "-role", "owner"}},
		{"missing role", noDB, "-role", []string{"-email", "a@b.co"}},
		{"unknown role", noDB, "-role", []string{"-email", "a@b.co", "-role", "owner"}},
		{"role in capitals", noDB, "-role", []string{"-email", "a@b.co", "-role", "Admin"}},
		{"missing DATABASE_URL", "", "DATABASE_URL", []string{"-email", "a@b.co", "-role", "admin"}},
		{"unknown flag", noDB, "flag provided but not defined", []string{"-email", "a@b.co", "-role", "admin", "-force"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := run(ctx, tc.args, tc.url, logger, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}

	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close) // runs after the delete below: cleanups run last-in first-out
	// Deleting the user checks holds, bookings and sent_emails for
	// references, so it can deadlock with cmd/seed's TRUNCATE of the
	// catalog: hold the catalog test lock (20091) shared until the end.
	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lockConn.Conn().Close(ctx); lockConn.Release() })
	if _, err := lockConn.Exec(ctx, `SELECT pg_advisory_lock_shared(20091)`); err != nil {
		t.Fatal(err)
	}
	email := fmt.Sprintf("promote@t%d.example.com", time.Now().UnixNano())
	if _, err := pool.Exec(ctx, `INSERT INTO users (email, password_hash) VALUES ($1, 'x')`, email); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email) })
	roleOf := func() string {
		var r string
		if err := pool.QueryRow(ctx, `SELECT role FROM users WHERE email = $1`, email).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	for _, step := range []struct {
		args []string
		want string
	}{
		{[]string{"-email", "  PROMOTE@" + strings.TrimPrefix(email, "promote@") + " ", "-role", "admin"}, "admin"}, // normalized like R4
		{[]string{"-email", email, "-role", "admin"}, "admin"},                                                      // idempotent
		{[]string{"-email", email, "-role", "guest"}, "guest"},                                                      // demote
	} {
		if err := run(ctx, step.args, url, logger, io.Discard); err != nil {
			t.Fatalf("run %v: %v", step.args, err)
		}
		if got := roleOf(); got != step.want {
			t.Errorf("after %v: role = %q, want %q", step.args, got, step.want)
		}
	}
	if err := run(ctx, []string{"-email", "nobody@" + strings.TrimPrefix(email, "promote@"), "-role", "admin"}, url, logger, io.Discard); err == nil || !strings.Contains(err.Error(), "no user") {
		t.Errorf("unknown email: err = %v, want 'no user'", err)
	}
}
