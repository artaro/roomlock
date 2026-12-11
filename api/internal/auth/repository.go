package auth

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrEmailTaken: signup with an email that already has an account (R5).
	ErrEmailTaken = errors.New("email already registered")
	// ErrNotFound: no user with that email.
	ErrNotFound = errors.New("user not found")
	// ErrUnauthorized: no active session for the token (R8, R10).
	ErrUnauthorized = errors.New("no active session")
)

// User is an account as the API shows it. It never carries the password hash.
type User struct {
	ID        int64
	Email     string
	Role      string
	CreatedAt time.Time // always UTC
}

// UserWithPassword is a User plus its hash, for login only.
type UserWithPassword struct {
	User
	PasswordHash string
}

// AdminSummary is the body of GET /admin/summary (R11).
type AdminSummary struct {
	Users          int64
	Admins         int64
	ActiveSessions int64
}

// DB is the subset of pgx used here. *pgxpool.Pool and pgx.Tx both satisfy
// it, so tests can run inside a rolled-back transaction.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Repository stores users and sessions in Postgres.
type Repository struct {
	db DB
}

// NewRepository returns a Repository backed by db.
func NewRepository(db DB) *Repository { return &Repository{db: db} }

// CreateUserWithSession adds a guest and its first session in one
// transaction, after deleting the session of oldTokenHash if given (R5).
func (r *Repository) CreateUserWithSession(ctx context.Context, email, passwordHash string, tokenHash, oldTokenHash []byte, now, expiresAt time.Time) (User, error) {
	var u User
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if err := deleteSession(ctx, tx, oldTokenHash); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx,
			`INSERT INTO users (email, password_hash, role) VALUES ($1, $2, 'guest')
			 RETURNING id, email, role, created_at`,
			email, passwordHash).Scan(&u.ID, &u.Email, &u.Role, &u.CreatedAt); err != nil {
			return err
		}
		return insertSession(ctx, tx, tokenHash, u.ID, now, expiresAt)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "users_email_key" {
		return User{}, ErrEmailTaken
	}
	if err != nil {
		return User{}, err
	}
	u.CreatedAt = u.CreatedAt.UTC() // pgx scans into time.Local
	return u, nil
}

// UserByEmail returns the user with this (normalized) email, or ErrNotFound.
func (r *Repository) UserByEmail(ctx context.Context, email string) (UserWithPassword, error) {
	var u UserWithPassword
	err := r.db.QueryRow(ctx,
		`SELECT id, email, password_hash, role, created_at FROM users WHERE email = $1`,
		email).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserWithPassword{}, ErrNotFound
	}
	if err != nil {
		return UserWithPassword{}, err
	}
	u.CreatedAt = u.CreatedAt.UTC()
	return u, nil
}

// ReplaceSession deletes the session of oldTokenHash (if given) and adds a
// new one in one transaction, so a login never keeps a planted session (R6).
func (r *Repository) ReplaceSession(ctx context.Context, userID int64, newTokenHash, oldTokenHash []byte, now, expiresAt time.Time) error {
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if err := deleteSession(ctx, tx, oldTokenHash); err != nil {
			return err
		}
		return insertSession(ctx, tx, newTokenHash, userID, now, expiresAt)
	})
}

// SessionUser returns the user of an active session, or ErrUnauthorized. A
// session expiring exactly at now is already expired (R8). The join means a
// role change or a deleted user takes effect on the next request.
func (r *Repository) SessionUser(ctx context.Context, tokenHash []byte, now time.Time) (User, error) {
	var u User
	err := r.db.QueryRow(ctx, `
		SELECT u.id, u.email, u.role, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > $2`,
		tokenHash, now).Scan(&u.ID, &u.Email, &u.Role, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUnauthorized
	}
	if err != nil {
		return User{}, err
	}
	u.CreatedAt = u.CreatedAt.UTC()
	return u, nil
}

// DeleteSession removes a session. Deleting one that doesn't exist is fine (R7).
func (r *Repository) DeleteSession(ctx context.Context, tokenHash []byte) error {
	return deleteSession(ctx, r.db, tokenHash)
}

// DeleteExpiredSessions removes sessions that expired at or before now (R13).
func (r *Repository) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= $1`, now)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// AdminSummary counts users, admins and active sessions (R11).
func (r *Repository) AdminSummary(ctx context.Context, now time.Time) (AdminSummary, error) {
	var s AdminSummary
	err := r.db.QueryRow(ctx, `
		SELECT
		    (SELECT count(*) FROM users) AS users,
		    (SELECT count(*) FROM users WHERE role = 'admin') AS admins,
		    (SELECT count(*) FROM sessions WHERE expires_at > $1) AS active_sessions`,
		now).Scan(&s.Users, &s.Admins, &s.ActiveSessions)
	return s, err
}

// SetUserRole sets the role of the user with this email, or returns
// ErrNotFound (R12). Setting the role a user already has succeeds.
func (r *Repository) SetUserRole(ctx context.Context, email, role string) error {
	tag, err := r.db.Exec(ctx, `UPDATE users SET role = $1 WHERE email = $2`, role, email)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func deleteSession(ctx context.Context, db execer, tokenHash []byte) error {
	if tokenHash == nil {
		return nil
	}
	_, err := db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

func insertSession(ctx context.Context, db execer, tokenHash []byte, userID int64, now, expiresAt time.Time) error {
	_, err := db.Exec(ctx,
		`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		tokenHash, userID, now, expiresAt)
	return err
}

// CleanupInterval is how often cmd/api deletes expired sessions (R13).
const CleanupInterval = time.Hour

// ExpiredSessionDeleter is what RunSessionCleanup needs from the repository.
type ExpiredSessionDeleter interface {
	DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error)
}

// RunSessionCleanup deletes expired sessions once at start and then every
// interval, until ctx is cancelled (R13). A failed run is logged and retried
// at the next tick.
func RunSessionCleanup(ctx context.Context, store ExpiredSessionDeleter, interval time.Duration, now func() time.Time, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		n, err := store.DeleteExpiredSessions(ctx, now())
		switch {
		case err != nil && ctx.Err() == nil:
			logger.Error("delete expired sessions", "err", err)
		case n > 0:
			logger.Info("deleted expired sessions", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
