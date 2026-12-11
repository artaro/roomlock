// Command promote sets a user's role (spec 008 R12). Operators sign up with
// their own password, then run it, so no admin password is ever committed:
//
//	DATABASE_URL=... go run ./cmd/promote -email art@example.com -role admin
//
// On staging it runs inside the API pod, which already has DATABASE_URL:
//
//	sudo k3s kubectl -n roomlock-staging exec deploy/api -- /promote -email art@example.com -role admin
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/artaro/roomlock/api/internal/auth"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(context.Background(), os.Args[1:], os.Getenv("DATABASE_URL"), logger, os.Stderr); err != nil {
		logger.Error("promote failed", "err", err)
		os.Exit(1)
	}
}

// run checks its inputs in R12's order (extra arguments, email, role,
// DATABASE_URL) before it touches the database.
func run(ctx context.Context, args []string, databaseURL string, logger *slog.Logger, usage io.Writer) error {
	fs := flag.NewFlagSet("promote", flag.ContinueOnError)
	fs.SetOutput(usage)
	rawEmail := fs.String("email", "", "email of the user to change (required)")
	role := fs.String("role", "", "new role: guest or admin (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q: use -email and -role", fs.Args())
	}
	email, err := auth.NormalizeAndValidateEmail(*rawEmail)
	if err != nil {
		return fmt.Errorf("-email %w", err)
	}
	if *role != "guest" && *role != "admin" {
		return fmt.Errorf("-role must be guest or admin, got %q", *role)
	}
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := auth.NewRepository(pool).SetUserRole(ctx, email, *role); err != nil {
		if errors.Is(err, auth.ErrNotFound) {
			return fmt.Errorf("no user with email %s: sign up first", email)
		}
		return err
	}
	logger.Info("role set", "email", email, "role", *role)
	return nil
}
