package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/artaro/roomlock/api/internal/auth"
)

// AuthService is what the auth handlers and middleware need (spec 008).
// auth.Service implements it with Postgres and Argon2id.
type AuthService interface {
	Hash(ctx context.Context, password string) (string, error)
	Verify(ctx context.Context, password, encodedHash string) (bool, error)
	VerifyDummy(ctx context.Context, password string) error

	CreateUserWithSession(ctx context.Context, email, passwordHash string, tokenHash, oldTokenHash []byte, now, expiresAt time.Time) (auth.User, error)
	UserByEmail(ctx context.Context, email string) (auth.UserWithPassword, error)
	ReplaceSession(ctx context.Context, userID int64, newTokenHash, oldTokenHash []byte, now, expiresAt time.Time) error
	SessionUser(ctx context.Context, tokenHash []byte, now time.Time) (auth.User, error)
	DeleteSession(ctx context.Context, tokenHash []byte) error
	AdminSummary(ctx context.Context, now time.Time) (auth.AdminSummary, error)
}

const (
	sessionCookie = "roomlock_session"
	maxJSONBody   = 4096
)

type userJSON struct {
	ID        int64  `json:"id"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	CreatedAt string `json:"createdAt"`
}

func toUserJSON(u auth.User) userJSON {
	return userJSON{ID: u.ID, Email: u.Email, Role: u.Role, CreatedAt: u.CreatedAt.UTC().Format(time.RFC3339)}
}

type dataBody struct {
	Data any `json:"data"`
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func bodyError(msg string) *FieldError { return &FieldError{Field: "body", Message: msg} }

// decodeJSONObject reads a strict JSON object body into dst: exactly one
// Content-Type: application/json, at most 4096 bytes, valid UTF-8, a single
// object with no unknown fields and nothing after it. shape is the message
// for a body that does not decode into dst. Shared by auth (spec 008 R4
// steps 1 and 2) and holds (spec 009 R2 steps 2 and 3).
func decodeJSONObject(w http.ResponseWriter, r *http.Request, dst any, shape string) *FieldError {
	cts := r.Header.Values("Content-Type")
	if len(cts) != 1 {
		return bodyError("send exactly one Content-Type: application/json header")
	}
	if mt, _, err := mime.ParseMediaType(cts[0]); err != nil || mt != "application/json" {
		return bodyError("Content-Type must be application/json")
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
	if err != nil {
		return bodyError("must be at most 4096 bytes")
	}
	// encoding/json would quietly turn invalid UTF-8 into U+FFFD.
	if !utf8.Valid(b) {
		return bodyError("must be valid UTF-8")
	}
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return bodyError("must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return bodyError(shape)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return bodyError("must contain a single JSON object")
	}
	return nil
}

// decodeCredentials reads a signup or login body: R4 steps 1 and 2. Missing
// fields and JSON null decode as "" and fail on their own field later.
func decodeCredentials(w http.ResponseWriter, r *http.Request, dst *credentials) *FieldError {
	return decodeJSONObject(w, r, dst, "must be a JSON object with only string fields email and password")
}

// cookieState says what extractSessionCookie found.
type cookieState int

const (
	cookieAbsent cookieState = iota
	cookieInvalid
	cookieValid
)

// extractSessionCookie returns the hash of the one well-formed session
// cookie. Two cookies of the same name are invalid: we don't guess which
// one the browser meant (R10).
func extractSessionCookie(r *http.Request) ([]byte, cookieState) {
	var value string
	n := 0
	for _, c := range r.Cookies() {
		if c.Name == sessionCookie {
			value = c.Value
			n++
		}
	}
	if n == 0 {
		return nil, cookieAbsent
	}
	if n > 1 {
		return nil, cookieInvalid
	}
	hash, ok := auth.HashToken(value)
	if !ok {
		return nil, cookieInvalid
	}
	return hash, cookieValid
}

// oldSessionHash is the session a signup or login replaces, if any.
func oldSessionHash(r *http.Request) []byte {
	if hash, state := extractSessionCookie(r); state == cookieValid {
		return hash
	}
	return nil
}

// setSessionCookie and clearSessionCookie write R9's attributes.
func setSessionCookie(w http.ResponseWriter, token string, secure bool) {
	// G124: Secure follows COOKIE_SECURE (off only for local http); HttpOnly and SameSite are always set.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124, see above
		Name: sessionCookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: int(auth.SessionTTL / time.Second),
	})
}

func clearSessionCookie(w http.ResponseWriter, secure bool) {
	// MaxAge -1 is written as Max-Age=0; MaxAge 0 would omit it.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124, as in setSessionCookie
		Name: sessionCookie, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: -1,
	})
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// RequireAuth answers 401 unless the request has an active session, and
// puts its auth.Principal on the context (R10). Bad cookies never reach
// Postgres. Logs carry the error only, never the cookie.
func RequireAuth(store AuthService, now func() time.Time, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			hash, state := extractSessionCookie(r)
			if state != cookieValid {
				writeError(w, http.StatusUnauthorized, "unauthorized", nil)
				return
			}
			u, err := store.SessionUser(r.Context(), hash, now())
			if errors.Is(err, auth.ErrUnauthorized) {
				writeError(w, http.StatusUnauthorized, "unauthorized", nil)
				return
			}
			if err != nil {
				logger.ErrorContext(r.Context(), "session lookup failed", "err", err)
				writeError(w, http.StatusInternalServerError, "internal_error", nil)
				return
			}
			p := auth.Principal{UserID: u.ID, Email: u.Email, Role: u.Role, CreatedAt: u.CreatedAt}
			next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
		})
	}
}

// RequireRole answers 401 without a Principal and 403 for another role (R11).
func RequireRole(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			p, ok := auth.PrincipalFromContext(r.Context())
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized", nil)
				return
			}
			if p.Role != role {
				writeError(w, http.StatusForbidden, "forbidden", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// readCredentials runs R4's checks in order and answers 400 on the first
// failure. ok is false when a response was written.
func readCredentials(w http.ResponseWriter, r *http.Request, signup bool) (email, password string, ok bool) {
	var c credentials
	if fe := decodeCredentials(w, r, &c); fe != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", fe)
		return "", "", false
	}
	email, err := auth.NormalizeAndValidateEmail(c.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", &FieldError{Field: "email", Message: err.Error()})
		return "", "", false
	}
	check := auth.ValidateLoginPassword
	if signup {
		check = auth.ValidateSignupPassword
	}
	if err := check(c.Password); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", &FieldError{Field: "password", Message: err.Error()})
		return "", "", false
	}
	return email, c.Password, true
}

// signUp creates a guest and signs it in (R5).
func signUp(logger *slog.Logger, svc AuthService, now func() time.Time, secure bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		email, password, ok := readCredentials(w, r, true)
		if !ok {
			return
		}
		hash, err := svc.Hash(r.Context(), password)
		if err != nil {
			logger.ErrorContext(r.Context(), "hash password", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}
		token, tokenHash, err := auth.NewToken()
		if err != nil {
			logger.ErrorContext(r.Context(), "new session token", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}
		t := now()
		u, err := svc.CreateUserWithSession(r.Context(), email, hash, tokenHash, oldSessionHash(r), t, t.Add(auth.SessionTTL))
		if errors.Is(err, auth.ErrEmailTaken) {
			writeError(w, http.StatusConflict, "conflict", &FieldError{Field: "email", Message: "an account with this email already exists"})
			return
		}
		if err != nil {
			logger.ErrorContext(r.Context(), "create user", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}
		setSessionCookie(w, token, secure)
		writeJSON(w, http.StatusCreated, dataBody{Data: toUserJSON(u)})
	}
}

// logIn starts a fresh session. Unknown email and wrong password give the
// same 401 after the same Argon2id work (R6).
func logIn(logger *slog.Logger, svc AuthService, now func() time.Time, secure bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		email, password, ok := readCredentials(w, r, false)
		if !ok {
			return
		}
		fail := func(err error) {
			logger.ErrorContext(r.Context(), "log in", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
		}
		u, err := svc.UserByEmail(r.Context(), email)
		if errors.Is(err, auth.ErrNotFound) {
			if err := svc.VerifyDummy(r.Context(), password); err != nil {
				fail(err)
				return
			}
			writeError(w, http.StatusUnauthorized, "invalid_credentials", nil)
			return
		}
		if err != nil {
			fail(err)
			return
		}
		match, err := svc.Verify(r.Context(), password, u.PasswordHash)
		if err != nil {
			fail(err)
			return
		}
		if !match {
			writeError(w, http.StatusUnauthorized, "invalid_credentials", nil)
			return
		}
		token, tokenHash, err := auth.NewToken()
		if err != nil {
			fail(err)
			return
		}
		t := now()
		if err := svc.ReplaceSession(r.Context(), u.ID, tokenHash, oldSessionHash(r), t, t.Add(auth.SessionTTL)); err != nil {
			fail(err)
			return
		}
		setSessionCookie(w, token, secure)
		writeJSON(w, http.StatusOK, dataBody{Data: toUserJSON(u.User)})
	}
}

// logOut deletes the session, if there is a well-formed one, and always
// clears the cookie: 204 every time unless the delete itself fails (R7).
func logOut(logger *slog.Logger, svc AuthService, secure bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hash, state := extractSessionCookie(r); state == cookieValid {
			if err := svc.DeleteSession(r.Context(), hash); err != nil {
				logger.ErrorContext(r.Context(), "delete session", "err", err)
				writeError(w, http.StatusInternalServerError, "internal_error", nil)
				return
			}
		}
		clearSessionCookie(w, secure)
		w.WriteHeader(http.StatusNoContent)
	}
}

// getMe returns the signed-in user (R10).
func getMe(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	writeJSON(w, http.StatusOK, dataBody{Data: toUserJSON(auth.User{ID: p.UserID, Email: p.Email, Role: p.Role, CreatedAt: p.CreatedAt})})
}

type adminSummaryJSON struct {
	Users          int64 `json:"users"`
	Admins         int64 `json:"admins"`
	ActiveSessions int64 `json:"activeSessions"`
}

// getAdminSummary counts accounts and active sessions (R11).
func getAdminSummary(logger *slog.Logger, svc AuthService, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := svc.AdminSummary(r.Context(), now())
		if err != nil {
			logger.ErrorContext(r.Context(), "admin summary", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", nil)
			return
		}
		writeJSON(w, http.StatusOK, dataBody{Data: adminSummaryJSON{Users: s.Users, Admins: s.Admins, ActiveSessions: s.ActiveSessions}})
	}
}
