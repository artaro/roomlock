# 008: Accounts and auth

| | |
| --- | --- |
| Status | Done |
| Depends on | 001, 002, 006, 007 |
| Implementation PRs | [#73](https://github.com/artaro/roomlock/pull/73), [#74](https://github.com/artaro/roomlock/pull/74), [#75](https://github.com/artaro/roomlock/pull/75) |

## 1. Summary

Roomlock gains user accounts, password hashing with Argon2id, database-backed opaque sessions carried in an `HttpOnly` cookie, and authentication and role-authorization middleware for `guest` and `admin` roles. Guests can sign up, log in, inspect their current account (`GET /auth/me`), and log out; admins can access admin-only endpoints (`GET /admin/summary`), promoted via a small operator CLI (`cmd/promote`) without hardcoded passwords in git.

**At a glance**

- **Key decision:** Opaque sessions stored in the database instead of JWTs, so signing out and losing a role take effect at once. Passwords use Argon2id behind a 4-slot concurrency limit, and session tokens are stored only as SHA-256 hashes.
- **Result:** `GET /auth/me` p95 of 1.0 to 1.1 ms (target under 15 ms) and `POST /auth/login` p95 of 31 to 41 ms (target under 300 ms).
- **Read first:** 6.3 Package layout (`api/internal/auth`).

## 2. Why

Every feature in Milestone 2 (search, hotel details, photos) is public and read-only. Milestone 3 (booking core) cannot start without knowing who is holding a room (009), who owns a booking or cancels it (010), and who can access admin screens for experiments (016). Putting accounts, password security, sessions, and authorization middleware in one dedicated spec lets us verify the security boundary cleanly before layering transactional room holds on top.

## 3. Concepts

**Password hashing with Argon2id.** Databases get leaked. Storing plaintext passwords or fast hashes (SHA-256) lets an attacker crack millions of passwords per second on a GPU. Argon2id is a memory-hard key derivation function: each hash deliberately uses both CPU time (`t`) and megabytes of RAM (`m`), plus a unique random salt per user so identical passwords never produce the same hash. Parameters and salt are encoded alongside the hash in the standard PHC string format (`$argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>`), so parameters can be upgraded later without invalidating existing accounts. Read: [OWASP Password Storage Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html).

**Sessions vs JWTs.** A stateless JWT signs user claims (`userId`, `role`, `exp`) into a token the client holds; the server verifies the signature without touching a database, which makes immediate logout or role demotion impossible until the token expires unless you add a revocation list (which reintroduces server state). A database-backed opaque session stores a random token's hash in Postgres and joins `users` on lookup: logging out deletes one row and takes effect immediately, demoting an admin takes effect on the very next request, and the lookup is a single primary-key index hit (~1 ms). Read: [OWASP Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html).

**Hashing session tokens at rest.** A session token is a bearer credential—anyone who steals it can impersonate the user. Storing only `SHA-256(token)` in Postgres (never the raw 32-byte random token) means a read-only SQL leak or database backup cannot be used to hijack active sessions. Unlike passwords, a 256-bit cryptographically random token has full entropy and cannot be brute-forced, so fast SHA-256 is sufficient and keeps every authenticated request fast. Read: [CWE-522: Insufficiently Protected Credentials](https://cwe.mitre.org/data/definitions/522.html).

**`HttpOnly`, `SameSite`, and `Secure` cookies, and session fixation.** Putting the session token in an `HttpOnly` cookie keeps browser JavaScript from reading it if XSS occurs; `SameSite=Lax` stops cross-site `POST` forms from attaching the cookie (mitigating CSRF); `Secure` ensures the browser sends it only over HTTPS. Session fixation happens when an attacker plants a known session ID before login and the server keeps using it after authentication—always minting a fresh token on login (and deleting any prior session) eliminates it. Read: [MDN: Using HTTP cookies](https://developer.mozilla.org/en-US/docs/Web/HTTP/Guides/Cookies).

**Authentication vs authorization middleware.** Authentication answers "who is making this request?" (`401 Unauthorized` when missing or invalid). Authorization answers "is this authenticated principal allowed to perform this action?" (`403 Forbidden` when authenticated as `guest` on an `admin` route). Separating them into composable `chi` middleware (`RequireAuth` and `RequireRole`) lets later specs (009, 010, 016) protect routes declaratively and prevents accidentally returning `403` to unauthenticated callers. Read: [RFC 9110: 401 vs 403](https://httpwg.org/specs/rfc9110.html#status.401).

**Constant-time comparison and timing side-channels.** Comparing secret byte slices with `==` returns early on the first differing byte; `crypto/subtle.ConstantTimeCompare` always scans the full slice. Similarly, if `POST /auth/login` skips Argon2id when an email does not exist, an attacker can measure response time (~1 ms vs ~30 ms) to enumerate registered emails. Running Argon2id against a dummy PHC hash on unknown emails keeps both failure paths statistically indistinguishable. Read: [OWASP Authentication Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html).

## 4. Scope

**In scope**

- Migration `000003_auth_sessions`: email normalization constraint on `users`, new `sessions` table with indexes on `user_id` and `expires_at`.
- Password hashing and verification with Argon2id (`golang.org/x/crypto/argon2`), PHC encoding, and a 4-slot concurrency semaphore; `deploy/base/api.yaml` memory limit raised from `128Mi` to `256Mi`.
- Endpoints: `POST /auth/signup`, `POST /auth/login`, `POST /auth/logout`, `GET /auth/me`, and `GET /admin/summary`.
- Reusable `chi` middleware: `RequireAuth` and `RequireRole(role string)`, attaching `Principal` to request context.
- Config: `COOKIE_SECURE` environment variable (default `true`; `false` in `docker-compose.yml`).
- Background expired-session cleanup goroutine in `cmd/api` with graceful shutdown.
- Operator CLI `api/cmd/promote` (shipped in `api/Dockerfile` as `/promote`) to set a user's role (`guest` or `admin`), plus staging runbook documentation.
- OpenAPI `0.6.0` with `sessionCookie` security scheme, extended `contract_test.go` (all HTTP methods and `204` responses), and regenerated `web/src/lib/api/schema.ts`.

**Out of scope**

- Sign-up, sign-in, and account UI pages in Next.js: spec 011 (`Checkout and account pages`).
- Per-IP or per-account rate limiting, account lockout, and Cloudflare Turnstile on signup: spec 017 (`Production release`).
- Email verification, welcome emails, and password reset emails: requires transactional email consumer from spec 012 (`Events with a transactional outbox`).
- OAuth / social login, MFA, or "log out all devices" endpoint: not planned for the core demo.
- Resource-level ownership checks (e.g., "this booking belongs to this user"): specs 009 and 010.
- Admin product endpoints (experiments): specs 015 and 016.

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | THE system SHALL add migration `000003_auth_sessions` that adds `CHECK (email = lower(btrim(email)) AND octet_length(email) BETWEEN 5 AND 254)` (`users_email_normalized`) to `users` and creates `sessions` (`token_hash BYTEA PRIMARY KEY CHECK (octet_length(token_hash) = 32)`, `user_id BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE`, `created_at TIMESTAMPTZ NOT NULL DEFAULT now()`, `expires_at TIMESTAMPTZ NOT NULL`, `CHECK (expires_at > created_at)`) with indexes `sessions_user_id_idx (user_id)` and `sessions_expires_at_idx (expires_at)`. Its down migration SHALL drop `sessions` and `users_email_normalized` while keeping `users` intact. |
| R2 | THE system SHALL hash passwords with Argon2id (`m=19456` KiB, `t=2`, `p=1`, 16-byte `crypto/rand` salt, 32-byte key) encoded as a PHC string `$argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>` using `base64.RawStdEncoding` (no padding). Verification SHALL parse `m`, `t`, `p`, salt and key (via `base64.RawStdEncoding`) from the stored PHC string (rejecting malformed strings, unsupported versions/algorithms, or parameters outside safe bounds `m ∈ [8192, 65536]`, `t ∈ [1, 10]`, `p ∈ [1, 4]`, salt/key length 16–64 bytes) and compare keys with `crypto/subtle.ConstantTimeCompare`. |
| R3 | THE API SHALL bound concurrent Argon2id hash and verify calls to at most 4 in flight using a context-aware semaphore, and `deploy/base/api.yaml` SHALL raise the `api` container memory limit from `128Mi` to `256Mi` (keeping total namespace limits at 1,152 MiB, within spec 007 R21's 1,536 MiB budget). WHEN 20 concurrent `POST /auth/login` requests arrive at once against a local API and Postgres, all 20 SHALL finish with their expected status (`200` or `401`) and zero `500` errors. |
| R4 | `POST /auth/signup` and `POST /auth/login` SHALL validate requests in this exact order, returning `400 {"error":"invalid_request","details":{"field":...,"message":...}}` with `Cache-Control: no-store` on the first failure: (1) exactly one `Content-Type` header (`len(r.Header.Values("Content-Type")) == 1`) whose media type (`mime.ParseMediaType`) is `application/json` (`field: "body"`); (2) raw body must be at most 4,096 bytes (`http.MaxBytesReader`), valid UTF-8 (`utf8.Valid(bodyBytes)`), and decode as a single JSON object (rejecting `null`, arrays, primitives, wrong JSON field types such as numeric `email`/`password`, unknown fields via `DisallowUnknownFields`, and trailing JSON tokens) (`field: "body"`); (3) `email` (missing or JSON `null` treated as empty; trimmed of leading/trailing ASCII whitespace ` \t\r\n` via `strings.Trim(raw, " \t\r\n")` and lowercased) must be 5–254 UTF-8 bytes, contain only printable ASCII with no whitespace or control characters, contain one `@`, local part 1–64 bytes, domain part with at least one `.` and no empty labels (no leading `.`, trailing `.`, or `..`), and match `net/mail.ParseAddress` with `addr.Address == email` (`field: "email"`); (4) `password` (missing or JSON `null` treated as empty; never trimmed) must be valid UTF-8, contain no NUL byte (`\x00`), be non-empty, and be at most 128 UTF-8 bytes—and on `POST /auth/signup` only, at least 12 Unicode runes (`utf8.RuneCountInString >= 12`) (`field: "password"`). |
| R5 | WHEN `POST /auth/signup` receives valid `email` and `password`, THE API SHALL insert a `users` row (`role = 'guest'`) and a new `sessions` row (R8) in one database transaction (also deleting any single valid-format existing `roomlock_session` cookie's session row in the same transaction), set the `roomlock_session` cookie (R9), set `Cache-Control: no-store`, and return `201 Created` with `{"data": {"id", "email", "role", "createdAt"}}` (`createdAt` normalized with `.UTC()` to RFC 3339 UTC `Z`). WHEN the normalized email already exists (Postgres unique violation `23505`, including under concurrent signups), THE API SHALL return `409 Conflict` with `{"error": "conflict", "details": {"field": "email", "message": "an account with this email already exists"}}`, `Cache-Control: no-store`, and no `Set-Cookie`. |
| R6 | WHEN `POST /auth/login` receives a valid `email` and `password` matching an existing user, THE API SHALL delete any single valid-format existing `roomlock_session` cookie's session row and insert a brand-new `sessions` row (R8) in one transaction (preventing session fixation), set the `roomlock_session` cookie (R9), set `Cache-Control: no-store`, and return `200 OK` with `{"data": User}`. WHEN the email is not found OR the password does not match, THE API SHALL still run Argon2id verification against a precomputed valid dummy PHC hash (same `m=19456,t=2,p=1` parameters) for unknown emails and return the identical `401 Unauthorized` response `{"error": "invalid_credentials"}` with `Cache-Control: no-store`, no `details`, and no `Set-Cookie`. |
| R7 | WHEN `POST /auth/logout` is called (requiring no `Content-Type` header and ignoring any request body), IF the request carries a single valid-format `roomlock_session` cookie, THE API SHALL delete the matching `sessions` row; if that database delete fails with an unexpected error, THE API SHALL return `500 {"error": "internal_error"}` with `Cache-Control: no-store` and no `Set-Cookie`. Otherwise, THE API SHALL send a clearing `Set-Cookie` (`roomlock_session=; Path=/; HttpOnly; SameSite=Lax; Max-Age=0`, plus `; Secure` when `COOKIE_SECURE=true`), set `Cache-Control: no-store`, and return `204 No Content` with an empty body—idempotently even with no cookie, a malformed cookie, repeated cookies, or an unknown/expired session. |
| R8 | Each session token SHALL be 32 random bytes from `crypto/rand`, encoded with `base64.RawURLEncoding` (43 ASCII characters matching `^[A-Za-z0-9_-]{43}$`). Postgres SHALL store only `SHA-256(token)` (32 raw bytes in `sessions.token_hash`). Sessions SHALL expire after 7 days (`expires_at = now + 7*24h`). Session lookup SHALL require `s.expires_at > now` (using `Deps.Now`, rejecting the boundary `expires_at == now`) and SHALL join `users` so `email`, `role`, and user deletion take effect immediately. |
| R9 | THE API SHALL emit `roomlock_session` cookies with `Path=/`, `HttpOnly`, `SameSite=Lax`, `Max-Age=604800` (login/signup) or `Max-Age=0` (logout), and `Secure` controlled by `COOKIE_SECURE` in `config.Load()`. `COOKIE_SECURE` unset or `""` SHALL default to `true`; `"true"` SHALL set `true`; `"false"` SHALL set `false`; any other value SHALL return a startup error. `docker-compose.yml` SHALL set `COOKIE_SECURE: "false"`; `deploy/base/api.yaml` SHALL set `COOKIE_SECURE: "true"`. |
| R10 | THE API SHALL provide `RequireAuth` middleware that reads `roomlock_session` cookies, rejects missing, empty, repeated (`> 1` cookies named `roomlock_session`), or malformed (not matching `^[A-Za-z0-9_-]{43}$`) values without querying Postgres, loads the active session and user from Postgres, attaches `Principal` (`UserID`, `Email`, `Role`, `CreatedAt`) to `r.Context()`, returns `401 {"error": "unauthorized"}` on missing/invalid/unknown/expired sessions, and returns `500 {"error": "internal_error"}` on unexpected Postgres errors (all with `Cache-Control: no-store`). `GET /auth/me` SHALL sit behind `RequireAuth` and return `200 OK` with `{"data": User}` and `Cache-Control: no-store`. |
| R11 | THE API SHALL provide `RequireRole(role string)` middleware that returns `401 {"error": "unauthorized"}` if no `Principal` is in context, returns `403 {"error": "forbidden"}` if `Principal.Role != role`, and calls `next` otherwise (with `Cache-Control: no-store` on all `/auth/*` and `/admin/*` responses, including `500`). `GET /admin/summary` SHALL sit behind `RequireAuth` + `RequireRole("admin")` and return `200 OK` with `{"data": {"users": int, "admins": int, "activeSessions": int}}` and `Cache-Control: no-store`. Existing public routes (`/healthz`, `/readyz`, `/hotels`, `/hotels/{id}`) SHALL remain public and unchanged. |
| R12 | THE system SHALL add `api/cmd/promote` (built into `api/Dockerfile` as `/promote`) accepting required flags `-email` and `-role` (`guest` or `admin`; both default to `""`). It SHALL validate in order: (1) reject extra positional arguments (`flag.NArg() > 0`), (2) normalize and validate `-email` with R4's rule, (3) verify `-role` is `"guest"` or `"admin"`, (4) require non-empty `DATABASE_URL`, then update `users.role` in Postgres—exiting `0` on success (idempotent if the user already has that role) and exiting non-zero if any check fails or no user matches `-email`. No hardcoded admin password SHALL be committed or seeded. |
| R13 | `cmd/api` SHALL run a background loop every 1 hour deleting expired sessions (`DELETE FROM sessions WHERE expires_at <= $1`), stopping cleanly when the server's signal context cancels (spec 001 R10). Running `seed -reset` SHALL preserve all `users` and `sessions` rows untouched. |
| R14 | Neither plaintext passwords, `password_hash`, raw session tokens, `Cookie`, nor `Set-Cookie` SHALL appear in structured `slog` logs or JSON response bodies of any endpoint. |
| R15 | `api/openapi.yaml` SHALL bump `info.version` to `0.6.0`, declare `components.securitySchemes.sessionCookie` (`apiKey` in `cookie`, name `roomlock_session`), document `/auth/signup`, `/auth/login`, `/auth/logout`, `/auth/me`, and `/admin/summary`, and extend `Error.error` with `unauthorized`, `invalid_credentials`, `forbidden`, and `conflict`. Redocly lint SHALL pass. `contract_test.go` SHALL be extended to check all HTTP methods (not only `GET`) and `204` empty responses, covering every documented status of every endpoint. `web/src/lib/api/schema.ts` SHALL be regenerated in the same PR so `main`'s web job stays green. |
| R16 | Against a local API and Postgres 17 holding 1,000 rows in `users` and 1,000 active rows in `sessions`: (a) `GET /auth/me` with a valid `roomlock_session` cookie (5 uncounted warm-up requests, then 100 sequential requests) SHALL complete with **p95 < 15 ms**; (b) `POST /auth/login` with a valid email and password (5 uncounted warm-up requests, then 20 sequential requests) SHALL complete with **p50 between 15 ms and 250 ms** and **p95 < 300 ms**. |

### Edge cases and failure modes

- **Mixed-case or padded email:** `"  Art@Example.COM  "` normalizes to `"art@example.com"` on both signup and login; signing up with `"ART@example.com"` afterwards returns `409 conflict` (R4, R5). Non-ASCII whitespace such as `U+00A0` (NBSP) is not trimmed and fails step (3) (`field: "email"`).
- **Concurrent signups with the same email:** two simultaneous `POST /auth/signup` requests both pass Go validation and race to `INSERT INTO users`; Postgres's unique constraint returns SQLSTATE `23505` to the loser, which maps to `409 conflict` instead of `500` (R5).
- **Repeated `Content-Type` headers:** sending two `Content-Type` headers fails step (1) with `400 invalid_request` (`field: "body"`) (R4).
- **Mass assignment (`{"email": "...", "password": "...", "role": "admin"}`):** rejected at step (2) with `400 invalid_request` (`field: "body"`) by `DisallowUnknownFields` (R4).
- **JSON `null`, arrays, wrong field types, invalid raw UTF-8, or trailing garbage:** raw invalid UTF-8 bytes in the body, `null`, `[]`, `"hello"`, `{"email": 123, "password": "validpassword12"}`, `{"email": "bad", "password": 123}`, or `{"email":"a@b.c","password":"..."} {"extra":1}` all fail step (2) with `400 invalid_request` (`field: "body"`) (R4).
- **Missing or `null` JSON fields:** `{}` or `{"email": null, "password": "validpassword12"}` fail step (3) (`field: "email"`); `{"email": "a@b.c"}` or `{"email": "a@b.c", "password": null}` fail step (4) (`field: "password"`) (R4).
- **Duplicate JSON keys and lone UTF-16 surrogates:** Go's `encoding/json` uses last-key-wins for duplicate keys (`{"email":"a@b.c","email":"d@e.f"}`) and replaces lone `\uD800` escape sequences with `U+FFFD`; both are accepted as standard `encoding/json` behavior.
- **Unicode and whitespace in passwords:** leading/trailing spaces are preserved (`"   123456789"` is 12 runes and accepted); 12 four-byte emoji (48 bytes) pass signup; 33 four-byte emoji (132 bytes) fail the 128-byte cap; `\x00` fails step (4) (`field: "password"`); raw invalid UTF-8 bytes fail step (2) (`field: "body"`) before JSON decoding (R4).
- **Login with a short password (< 12 runes):** login checks only non-empty and <= 128 bytes, not the 12-rune signup minimum, so future minimum-length increases never lock out existing accounts; a wrong short password still goes through Argon2id verify and returns `401 invalid_credentials` (R4, R6).
- **Unknown email vs wrong password on login:** both execute Argon2id with `m=19456,t=2,p=1` and return `401 {"error": "invalid_credentials"}` with no `details` (R6).
- **Session fixation:** logging in while carrying a single valid-format existing `roomlock_session` cookie deletes that old session row and issues a brand-new 43-char token (R6).
- **Session expiry boundary (`expires_at == now`):** `s.expires_at > $2` rejects the session at the exact expiry instant (R8).
- **Repeated `roomlock_session` cookies (cookie tossing):** if a request sends two `roomlock_session` cookies in the `Cookie` header, `RequireAuth` rejects the request with `401 unauthorized` without guessing which cookie wins (R10).
- **Live role demotion or user deletion:** demoting an admin via `/promote -email ... -role guest` or deleting the user row causes the next `GET /admin/summary` to return `403` (demotion) or `401` (deletion, via `ON DELETE CASCADE` on `sessions`) immediately without waiting for session expiry (R8, R11).
- **Database down during auth requests:** `/auth/signup`, `/auth/login`, `/auth/logout` (when a single valid-format cookie triggers a DB delete), `/auth/me`, and `/admin/summary` return `500 {"error": "internal_error"}` with `Cache-Control: no-store`, no internal details, and no `Set-Cookie`.
- **Context cancelled while waiting on the Argon2id semaphore:** the semaphore acquire respects `ctx.Done()`, returning immediately rather than blocking or leaking goroutines (R3).
- **Staging zero-downtime rollout:** migration `000003` only adds a table and a constraint on the empty `users` table; the running API ignores `sessions` until the new pod rolls out.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: every input (`Content-Type`, JSON body, `email`, `password`, `roomlock_session` cookie, `COOKIE_SECURE`, and `cmd/promote` flags) specifies empty, repeated, malformed, oversized, and boundary behavior plus the exact check order when several fail at once (R4, R7, R8, R9, R10, R12).
- [x] P4: R16 names the exact requests (`GET /auth/me`, `POST /auth/login`), dataset (1,000 users, 1,000 active sessions on local API + Postgres 17), warm-up (5 uncounted requests), and measured counts (100 and 20 sequential requests); R3 names the 20-request concurrency test.

### Assumptions

- The Go API stays internal-only behind Next.js (`deploy/base/ingress.yaml`, spec 007 R14). In spec 011, Next.js Server Actions and Server Components forward `Cookie: roomlock_session=...` to `http://api:8080` and relay `Set-Cookie` back to the browser via `response.headers.getSetCookie()`.
- `users` in staging is empty when migration `000003` runs for the first time (no spec has written to `users` yet), so adding `users_email_normalized` cannot fail on pre-existing rows.
- Adding `golang.org/x/crypto` to `api/go.mod` is acceptable; it is the official Go extended cryptography module and already aligns with `golang.org/x/sync` and `golang.org/x/text` in `api/go.mod`.

## 6. Design

### 6.1 Migration (`api/migrations/000003_auth_sessions.{up,down}.sql`)

`000003_auth_sessions.up.sql`:

```sql
ALTER TABLE users
    ADD CONSTRAINT users_email_normalized
    CHECK (email = lower(btrim(email)) AND octet_length(email) BETWEEN 5 AND 254);

CREATE TABLE sessions (
    token_hash BYTEA PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    CHECK (expires_at > created_at)
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);
```

`000003_auth_sessions.down.sql`:

```sql
DROP TABLE IF EXISTS sessions;

ALTER TABLE users
    DROP CONSTRAINT IF EXISTS users_email_normalized;
```

Because `users.email` already has `UNIQUE` from migration `000001` and `users_email_normalized` enforces `email = lower(btrim(email))`, the existing unique index on `users (email)` enforces case-insensitive uniqueness without a redundant index.

### 6.2 Null handling (P3)

| Value | Can be NULL or missing? | Go representation | JSON / HTTP output |
| --- | --- | --- | --- |
| `users.id`, `email`, `password_hash`, `role`, `created_at` | No (`NOT NULL` in `000001`) | `int64`, `string`, `string`, `string`, `time.Time` (converted with `.UTC()`) | `User` fields always present (`password_hash` never serialized; `createdAt` RFC 3339 UTC `Z`) |
| `sessions.token_hash`, `user_id`, `created_at`, `expires_at` | No (`NOT NULL`) | `[]byte`, `int64`, `time.Time`, `time.Time` | Never serialized in JSON; cookie carries raw token via `Set-Cookie` |
| `Error.details` | Optional (present on `400`, `409`; absent on `401`, `403`, `404`, `500`) | `*FieldError` with `json:"details,omitempty"` | Omitted when `nil`; `{"field":"...","message":"..."}` when set |
| `AdminSummary` counts (`users`, `admins`, `activeSessions`) | No (Postgres `count(*)` returns `0` even on empty tables) | `int64` | Always non-negative integers (`0` when empty) |
| Missing `roomlock_session` cookie or `pgx.ErrNoRows` on session/user lookup | Missing at runtime | `ErrUnauthorized` / `ErrInvalidCredentials` | `401` JSON error body, never nil dereference |

### 6.3 Package layout (`api/internal/auth`)

New domain package `api/internal/auth` (keeps `internal/auth` independent of `internal/hotel`):

- `password.go`: `Hasher` holding a `sem chan struct{}` (capacity 4) and `dummyHash string` (precomputed once with `m=19456, t=2, p=1` in `NewHasher()`).
  - `Hash(ctx context.Context, password string) (string, error)` acquires a semaphore slot (respecting `ctx.Done()`), generates a 16-byte `crypto/rand` salt, runs `argon2.IDKey([]byte(password), salt, 2, 19456, 1, 32)`, and formats `$argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>` using `base64.RawStdEncoding` (standard unpadded base64 per PHC, distinct from `base64.RawURLEncoding` used for session tokens).
  - `Verify(ctx context.Context, password, encodedHash string) (bool, error)` parses and validates PHC fields (`$argon2id`, `v=19`, `m ∈ [8192, 65536]`, `t ∈ [1, 10]`, `p ∈ [1, 4]`, `base64.RawStdEncoding` salt and key of 16–64 bytes), acquires a semaphore slot, recomputes `argon2.IDKey`, and returns `subtle.ConstantTimeCompare(derived, expected) == 1`.
  - `VerifyDummy(ctx context.Context, password string) error` runs `Verify` against `dummyHash` when a login email does not exist (R6).
- `validate.go`:
  - `NormalizeAndValidateEmail(raw string) (string, error)` — trims ASCII whitespace only via `strings.Trim(raw, " \t\r\n")` (not `strings.TrimSpace`, which strips Unicode whitespace like `U+00A0`), lowercases with `strings.ToLower`, enforces byte length 5–254, printable ASCII without whitespace/controls, one `@`, local 1–64 bytes, domain with `.` and non-empty labels, and `mail.ParseAddress` exact match (`addr.Address == normalized`).
  - `ValidateSignupPassword(raw string) error` — valid UTF-8, no `\x00`, non-empty, `utf8.RuneCountInString >= 12`, `len <= 128`.
  - `ValidateLoginPassword(raw string) error` — valid UTF-8, no `\x00`, non-empty, `len <= 128`.
- `token.go`:
  - `NewToken() (raw string, hash []byte, err error)` — reads 32 bytes from `crypto/rand`, encodes `base64.RawURLEncoding.EncodeToString(b)` (43 chars), computes `sha256.Sum256([]byte(raw))` (32 bytes).
  - `HashToken(raw string) ([]byte, bool)` — checks `len(raw) == 43` and every byte is in `[A-Za-z0-9_-]`, then returns `sha256.Sum256([]byte(raw))` and `true`; returns `nil, false` otherwise (fast-rejects garbage cookies without touching Postgres).
- `repository.go`: `Repository` backed by `*pgxpool.Pool`, implementing the `Service` / `Store` interface expected by `httpapi`. Every query scanning `users.created_at` converts `createdAt = createdAt.UTC()` before returning `User` (since `pgx` scans `TIMESTAMPTZ` into `time.Local`, which would otherwise emit a non-UTC offset on non-UTC hosts):
  - `CreateUserWithSession(ctx, email, passwordHash, tokenHash, oldTokenHash []byte, now, expiresAt) (User, error)` — single `pgx.BeginFunc` transaction: optionally `DELETE FROM sessions WHERE token_hash = $1`, `INSERT INTO users (email, password_hash, role) VALUES ($1, $2, 'guest') RETURNING id, email, role, created_at`, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`. Maps Postgres SQLSTATE `23505` (`pgconn.PgError`) to `ErrEmailTaken`.
  - `UserByEmail(ctx, email) (UserWithPassword, error)` — `SELECT id, email, password_hash, role, created_at FROM users WHERE email = $1`; maps `pgx.ErrNoRows` to `ErrNotFound`.
  - `ReplaceSession(ctx, userID, newTokenHash, oldTokenHash []byte, now, expiresAt) error` — single transaction: optionally deletes `oldTokenHash`, inserts `newTokenHash`.
  - `SessionUser(ctx, tokenHash []byte, now time.Time) (User, error)` —
    ```sql
    SELECT u.id, u.email, u.role, u.created_at
    FROM sessions s
    JOIN users u ON u.id = s.user_id
    WHERE s.token_hash = $1 AND s.expires_at > $2
    ```
    Maps `pgx.ErrNoRows` to `ErrUnauthorized`.
  - `DeleteSession(ctx, tokenHash []byte) error` — `DELETE FROM sessions WHERE token_hash = $1` (succeeds even if 0 rows affected).
  - `DeleteExpiredSessions(ctx, now time.Time) (int64, error)` — `DELETE FROM sessions WHERE expires_at <= $1`.
  - `AdminSummary(ctx, now time.Time) (AdminSummary, error)` —
    ```sql
    SELECT
        (SELECT count(*) FROM users) AS users,
        (SELECT count(*) FROM users WHERE role = 'admin') AS admins,
        (SELECT count(*) FROM sessions WHERE expires_at > $1) AS active_sessions
    ```
  - `SetUserRole(ctx, email, role string) error` — `UPDATE users SET role = $1 WHERE email = $2`; returns `ErrNotFound` when `RowsAffected() == 0`.

### 6.4 HTTP layer, middleware, and config (`api/internal/httpapi`, `api/internal/config`)

- **`config.Config`** gains `CookieSecure bool` parsed from `COOKIE_SECURE`: unset or `""` -> `true`; `"true"` -> `true`; `"false"` -> `false`; anything else -> startup error.
- **`httpapi/errors.go`** replaces `*hotel.ValidationError` in `errorBody` with a package-local `*FieldError` (`Field`, `Message`) so both `hotel` and `auth` handlers share the exact same `{"error": ..., "details": {"field": ..., "message": ...}}` envelope without coupling `internal/auth` to `internal/hotel`.
- **Strict JSON helper (`decodeJSONObject`)**:
  1. Checks `len(r.Header.Values("Content-Type")) == 1` and `mime.ParseMediaType(r.Header.Get("Content-Type")) == "application/json"` (rejecting missing, repeated, or non-JSON `Content-Type` with `400`, `field: "body"`).
  2. Wraps `r.Body` with `http.MaxBytesReader(w, r.Body, 4096)` and reads `bodyBytes`.
  3. Checks `utf8.Valid(bodyBytes)` BEFORE calling `encoding/json` (because Go's `encoding/json` silently coerces raw invalid UTF-8 bytes in JSON strings to `U+FFFD` instead of returning an error).
  4. Trims leading JSON whitespace (` `, `\t`, `\r`, `\n`) and verifies the first byte is `'{'` (rejecting `null`, `[]`, strings, numbers, and empty bodies before `json.Decoder` runs).
  5. Decodes with `dec.DisallowUnknownFields()` into the target struct (`Email string`, `Password string`), which rejects unknown fields (`role`) and wrong JSON types (`{"email": 123}`) at step (2) with `field: "body"`, while missing fields or JSON `null` decode as `""` and fail steps (3) or (4) on their respective field. Finally checks `dec.Decode(&struct{}{}) == io.EOF` to reject trailing tokens.
- **Cookie helpers (`extractSessionCookie`, `setSessionCookie`, `clearSessionCookie`)**:
  - `extractSessionCookie` iterates `r.Cookies()` counting entries with `Name == "roomlock_session"`. Returns `("", cookieAbsent)` when count is 0, `("", cookieInvalid)` when count > 1 or value fails `auth.HashToken`, or `(token, cookieValid)` when count == 1 and valid.
  - `setSessionCookie` sets `http.Cookie{Name: "roomlock_session", Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: cookieSecure, MaxAge: 604800}`.
  - `clearSessionCookie` sets `http.Cookie{Name: "roomlock_session", Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: cookieSecure, MaxAge: -1}` — using `MaxAge: -1` because Go's `net/http` omits `Max-Age` when `MaxAge == 0` and emits `Max-Age=0` when `MaxAge < 0`.
- **Middleware**:
  - `noStore`: applied to the `/auth` and `/admin` route groups so `w.Header().Set("Cache-Control", "no-store")` is set on public auth endpoints (`signup`, `login`, `logout`) as well as authenticated ones.
  - `RequireAuth(store, now)`: sets `w.Header().Set("Cache-Control", "no-store")` on entry (so authenticated routes mounted outside `/auth` or `/admin` in specs 009, 010, and 016, plus standalone middleware tests, also get `no-store`); calls `extractSessionCookie`; on missing/invalid returns `401 {"error":"unauthorized"}` without hitting DB; looks up `SessionUser(ctx, hash, now())`; on `ErrUnauthorized` returns `401`, on unexpected DB error logs `err` (never cookie/token) and returns `500 {"error":"internal_error"}`; stores `auth.Principal` on `r.Context()`.
  - `RequireRole(role)`: sets `w.Header().Set("Cache-Control", "no-store")` on entry; reads `PrincipalFromContext(r.Context())`; if absent returns `401 {"error":"unauthorized"}`; if `p.Role != role` returns `403 {"error":"forbidden"}`; otherwise calls `next`.
- **Routes in `NewRouter(d Deps)`** (`Deps` gains `Auth AuthService` and `CookieSecure bool`):
  - Public (unchanged): `GET /healthz`, `GET /readyz`, `GET /hotels`, `GET /hotels/{id}`.
  - `/auth` group (with `noStore`): `POST /auth/signup`, `POST /auth/login`, `POST /auth/logout`; plus `GET /auth/me` behind `RequireAuth`.
  - `/admin` group (with `noStore`, `RequireAuth`, `RequireRole("admin")`): `GET /admin/summary`.
- **Background session cleanup (`api/cmd/api/main.go`)**: derives a child context `cleanupCtx, cancelCleanup := context.WithCancel(ctx)` and registers defers in LIFO order (`defer pool.Close()`, `defer wg.Wait()`, `defer cancelCleanup()`) so the 1-hour cleanup goroutine is always cancelled and joined before closing `pool`—even if `server.Serve` returns an early error before any OS signal arrives.

### 6.5 Operator CLI (`api/cmd/promote`)

Small standalone binary built by `api/Dockerfile` (`COPY --from=build /out/promote /promote`, same `nonroot` distroless image). On staging (`docs/runbooks/staging.md`), run inside the already-configured API pod so `DATABASE_URL` comes from the `postgres` Secret under `PodSecurity: restricted` without passing credentials on the command line:

```
sudo k3s kubectl -n roomlock-staging exec deploy/api -- /promote -email art@roomlock.dev -role admin
```

Validation runs in exact order: (1) reject extra positional args (`flag.NArg() > 0`), (2) require and validate `-email` via `auth.NormalizeAndValidateEmail` (default `""`), (3) require `-role` in `{"guest", "admin"}` (default `""`), (4) require non-empty `DATABASE_URL`, (5) connect and call `SetUserRole`. Logs only email and new role (no secrets) and exits `0` on success or non-zero on error.

### 6.6 Prototype against Postgres 17 (P1)

Run on 2026-12-11 against `postgres:17-alpine` after applying migrations `000001_init.up.sql`, `000002_photos_and_perks.up.sql`, and the `000003_auth_sessions.up.sql` statements above:

```sql
-- 1. Admin summary on empty tables (verifies non-null zeros for P3)
SELECT
    (SELECT count(*) FROM users) AS users,
    (SELECT count(*) FROM users WHERE role = 'admin') AS admins,
    (SELECT count(*) FROM sessions WHERE expires_at > now()) AS active_sessions;
```

```
 users | admins | active_sessions
-------+--------+-----------------
     0 |      0 |               0
(1 row)
```

```sql
-- 2. Active vs expired session lookup, and populated admin summary
-- (after inserting guest@example.com + admin@example.com, one active session, one expired session)
SELECT u.id, u.email, u.role, s.expires_at > now() AS active
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = decode(repeat('aa', 32), 'hex')
  AND s.expires_at > now();

SELECT u.id, u.email, u.role
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = decode(repeat('bb', 32), 'hex')
  AND s.expires_at > now();

SELECT
    (SELECT count(*) FROM users) AS users,
    (SELECT count(*) FROM users WHERE role = 'admin') AS admins,
    (SELECT count(*) FROM sessions WHERE expires_at > now()) AS active_sessions;
```

```
 id |       email       | role  | active
----+-------------------+-------+--------
  1 | guest@example.com | guest | t
(1 row)

 id | email | role
----+-------+------
(0 rows)

 users | admins | active_sessions
-------+--------+-----------------
     2 |      1 |               1
(1 row)
```

```sql
-- 3. Verify seed -reset (TRUNCATE hotels RESTART IDENTITY CASCADE) preserves users and sessions
INSERT INTO hotels (name, city, stars) VALUES ('Test Hotel', 'Bangkok', 4);
TRUNCATE hotels RESTART IDENTITY CASCADE;
SELECT (SELECT count(*) FROM hotels) AS hotels,
       (SELECT count(*) FROM users) AS users,
       (SELECT count(*) FROM sessions) AS sessions;
```

```
NOTICE:  truncate cascades to table "room_types"
NOTICE:  truncate cascades to table "inventory"
 hotels | users | sessions
--------+-------+----------
      0 |     2 |        2
(1 row)
```

The down migration (`DROP TABLE IF EXISTS sessions; ALTER TABLE users DROP CONSTRAINT IF EXISTS users_email_normalized;`) also executed cleanly with `ON_ERROR_STOP=1`.

### 6.7 API contract (`api/openapi.yaml` 0.6.0)

Additions to `api/openapi.yaml` (existing `/hotels` and `/hotels/{id}` paths remain unchanged and public via top-level `security: []`):

```yaml
info:
  version: 0.6.0
paths:
  /auth/signup:
    post:
      operationId: signUp
      summary: Create a guest account and start a session
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: "#/components/schemas/SignupRequest" }
      responses:
        "201":
          description: Account created; sets HttpOnly roomlock_session cookie
          content:
            application/json:
              schema: { $ref: "#/components/schemas/UserResponse" }
        "400": { $ref: "#/components/responses/InvalidRequest" }
        "409": { $ref: "#/components/responses/Conflict" }
        "500": { $ref: "#/components/responses/InternalError" }
  /auth/login:
    post:
      operationId: logIn
      summary: Authenticate with email and password and start a fresh session
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: "#/components/schemas/LoginRequest" }
      responses:
        "200":
          description: Authenticated; sets HttpOnly roomlock_session cookie
          content:
            application/json:
              schema: { $ref: "#/components/schemas/UserResponse" }
        "400": { $ref: "#/components/responses/InvalidRequest" }
        "401": { $ref: "#/components/responses/InvalidCredentials" }
        "500": { $ref: "#/components/responses/InternalError" }
  /auth/logout:
    post:
      operationId: logOut
      summary: Revoke the current session and clear the session cookie
      responses:
        "204":
          description: Session cleared
        "500": { $ref: "#/components/responses/InternalError" }
  /auth/me:
    get:
      operationId: getMe
      summary: Return the currently authenticated user
      security: [{ sessionCookie: [] }]
      responses:
        "200":
          description: Current authenticated user
          content:
            application/json:
              schema: { $ref: "#/components/schemas/UserResponse" }
        "401": { $ref: "#/components/responses/Unauthorized" }
        "500": { $ref: "#/components/responses/InternalError" }
  /admin/summary:
    get:
      operationId: getAdminSummary
      summary: Return account and active session counts (admin only)
      security: [{ sessionCookie: [] }]
      responses:
        "200":
          description: Current account and session totals
          content:
            application/json:
              schema:
                type: object
                required: [data]
                properties:
                  data: { $ref: "#/components/schemas/AdminSummary" }
        "401": { $ref: "#/components/responses/Unauthorized" }
        "403": { $ref: "#/components/responses/Forbidden" }
        "500": { $ref: "#/components/responses/InternalError" }
components:
  securitySchemes:
    sessionCookie:
      type: apiKey
      in: cookie
      name: roomlock_session
  schemas:
    SignupRequest:
      type: object
      required: [email, password]
      additionalProperties: false
      properties:
        email:    { type: string, minLength: 5, maxLength: 254, format: email }
        password: { type: string, minLength: 12, maxLength: 128, format: password, description: "At least 12 Unicode characters, at most 128 UTF-8 bytes" }
    LoginRequest:
      type: object
      required: [email, password]
      additionalProperties: false
      properties:
        email:    { type: string, minLength: 5, maxLength: 254, format: email }
        password: { type: string, minLength: 1, maxLength: 128, format: password, description: "At most 128 UTF-8 bytes" }
    User:
      type: object
      required: [id, email, role, createdAt]
      properties:
        id:        { type: integer, format: int64 }
        email:     { type: string, format: email }
        role:      { type: string, enum: [guest, admin] }
        createdAt: { type: string, format: date-time }
    UserResponse:
      type: object
      required: [data]
      properties:
        data: { $ref: "#/components/schemas/User" }
    AdminSummary:
      type: object
      required: [users, admins, activeSessions]
      properties:
        users:          { type: integer, minimum: 0 }
        admins:         { type: integer, minimum: 0 }
        activeSessions: { type: integer, minimum: 0 }
    Error:
      type: object
      required: [error]
      properties:
        error:
          type: string
          enum: [invalid_request, unauthorized, invalid_credentials, forbidden, not_found, conflict, internal_error]
        details:
          type: object
          properties:
            field:   { type: string }
            message: { type: string }
  responses:
    Unauthorized:
      description: Missing, invalid, or expired session
      content: { application/json: { schema: { $ref: "#/components/schemas/Error" } } }
    InvalidCredentials:
      description: Email or password did not match
      content: { application/json: { schema: { $ref: "#/components/schemas/Error" } } }
    Forbidden:
      description: Authenticated user lacks the required role
      content: { application/json: { schema: { $ref: "#/components/schemas/Error" } } }
    Conflict:
      description: Resource already exists
      content: { application/json: { schema: { $ref: "#/components/schemas/Error" } } }
```

Note on Redocly lint: `POST /auth/logout` intentionally defines no `4xx` response because logout is idempotent on missing, malformed, or expired cookies (R7). `@redocly/cli@2.77.0` passes with exit code 0 and emits one non-blocking `operation-4xx-response` warning on that path; we accept that single warning rather than disabling `operation-4xx-response` globally in `api/redocly.yaml`, so every other operation remains checked.

### 6.8 Rollout

- **PR 1** adds migration `000003`, `internal/auth`, `COOKIE_SECURE`, and `deploy/base/api.yaml`'s `256Mi` limit without changing `api/openapi.yaml` or HTTP routes. Staging stays green and deployable.
- **PR 2** updates `api/openapi.yaml` to `0.6.0` and regenerates `web/src/lib/api/schema.ts` in the same PR (lesson from spec 020: every merge to `main` runs the web job's schema freshness check), wires all auth/admin routes, and updates `contract_test.go` for multi-method and `204` checks.
- **PR 3** adds `api/cmd/promote`, copies `/promote` into `api/Dockerfile`, documents promotion in `docs/runbooks/staging.md`, and records R16 measurements.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [x] P1: the `000003` migration, active/expired session lookup, empty/populated `AdminSummary` query, and `TRUNCATE hotels CASCADE` preservation check were run against Postgres 17 and the queries and results are pasted in section 6.6.
- [x] Every column cast to text for output has a new name: no text casts added.
- [x] P3: the null-handling table in section 6.2 covers every column, optional `Error.details`, empty-table `COUNT(*)`, and `pgx.ErrNoRows` mapping.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| DB-backed opaque sessions (chosen) vs stateless JWTs (access + refresh) | Sessions: instant revocation on logout, live role enforcement on demotion, no signing-key rotation, ~1 ms PK lookup | One Postgres lookup per authenticated request (negligible at Roomlock's scale; Redis arrives in 013) | Opaque sessions in Postgres |
| `HttpOnly` cookie on the Go API (chosen) vs `Authorization: Bearer` token in JSON | Cookie: raw token never enters JSON bodies or JS memory; enforces `HttpOnly`, `SameSite=Lax`, `Secure` directly in 008; works with `curl -c/-b` | Next.js in 011 relays `Set-Cookie` via `response.headers.getSetCookie()` and forwards `Cookie`; needs `COOKIE_SECURE` env var behind Traefik | `HttpOnly` cookie (`roomlock_session`) |
| Argon2id `m=19456, t=2, p=1` with 4-slot semaphore (chosen) vs `m=65536` vs bcrypt | OWASP primary baseline; resists GPU cracking; 4 × 19 MiB fits safely inside a 256 MiB pod limit without OOMKill | Slightly more RAM than bcrypt; requires `golang.org/x/crypto/argon2` | Argon2id (`19 MiB, t=2, p=1`) + 4-slot semaphore |
| `cmd/promote` CLI (chosen) vs seeded admin password vs env-var bootstrap admin | Zero hardcoded passwords in git or pod secrets; operator signs up with their own password and promotes | Extra one-off command to create the first admin | `cmd/promote` |
| `409 Conflict` on duplicate signup (chosen) vs fake `200`/`201` anti-enumeration | Without email sending (spec 012), users need to know an email is already registered so they can log in | Reveals whether an email is registered on signup (mitigated by rate limiting / Turnstile in 017; login never reveals it) | `409 Conflict` on signup; identical `401` on login |
| Fixed 7-day absolute TTL (chosen) vs sliding TTL | Simple, predictable session lifetime; read-only `GET /auth/me` performs zero DB writes | Users re-authenticate after 7 days even if active | Fixed 7-day absolute TTL |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | CI step + integration | Migration `000003` up, down, up in CI; `TestMigration_R1_AuthSchemaConstraints` (rejects unnormalized/uppercase/padded email, wrong-length `token_hash`, `expires_at <= created_at`; `DELETE FROM users` cascades to `sessions`) |
| R2 | Unit | `TestPassword_R2_Argon2idHashAndVerify` (PHC format, unique salts, valid/invalid passwords, malformed PHC and out-of-bounds parameter rejection) |
| R3 | Integration (concurrency) | `TestLogin_R3_ConcurrentSemaphoreBounded` (20 concurrent `POST /auth/login` requests against real Postgres: all 20 return `200`/`401`, zero `500`s, peak active hashes <= 4 verified via unit test `TestHasher_R3_SemaphoreRespectsLimitAndContext`) |
| R4 | Unit | `TestAuthValidation_R4_CheckOrderAndBoundaries` (missing/repeated/wrong `Content-Type`, >4 KiB body, raw invalid UTF-8 bytes, `null`/array/wrong JSON types/unknown `role`/trailing token, missing/`null` fields, email edge cases including U+00A0 NBSP and 5-byte minimum, password <12 runes on signup vs allowed on login, >128 UTF-8 bytes, NUL byte, preserved spaces, check priority order) |
| R5 | Integration | `TestSignup_R5_CreatesGuestAndSession` (also checks RFC 3339 UTC `Z` `createdAt`), `TestSignup_R5_DuplicateEmailConflict`, `TestSignup_R5_ConcurrentDuplicateEmail` |
| R6 | Integration + unit | `TestLogin_R6_ValidCredentialsRotatesSession` (verifies old cookie revoked and new token issued), `TestLogin_R6_InvalidCredentialsNoEnumeration` (unknown email and wrong password both invoke Argon2id and return identical `401` body with no `Set-Cookie`) |
| R7 | Integration | `TestLogout_R7_RevokesSessionAndClearsCookie` (active session deleted, cookie cleared with `Max-Age=0`, subsequent `GET /auth/me` is `401`, idempotent `204` without cookie/body/`Content-Type` / malformed / repeated / already revoked, and `500` with no `Set-Cookie` on DB delete failure) |
| R8 | Integration | `TestSession_R8_HashedAtRestAndExpiryBoundary` (DB holds SHA-256 not raw token; `expires_at == now` rejected; live role demotion and user deletion take effect immediately) |
| R9 | Unit | `TestConfig_R9_CookieSecureParsing` (unset, empty, `true`, `false`, invalid values fail startup), `TestCookie_R9_Attributes` (`Path=/`, `HttpOnly`, `SameSite=Lax`, `Max-Age`, `Secure` on/off) |
| R10 | Unit + integration | `TestRequireAuth_R10_RejectsBadCookiesWithoutDB` (missing, empty, repeated, malformed skip DB; unexpected DB error returns `500` with `Cache-Control: no-store`), `TestAuthMe_R10_ReturnsCurrentUser` |
| R11 | Unit + integration | `TestRequireRole_R11_EnforcesRoleAndFailsClosed` (no principal -> `401`, guest -> `403`, admin -> `200`, `Cache-Control: no-store` on all responses), `TestAdminSummary_R11_AdminOnlyAndPublicRoutesUnchanged` |
| R12 | Integration | `TestPromote_R12_UpdatesRoleAndValidatesFlags` (promotes guest to admin, idempotent re-run, demotes back to guest, rejects extra positional args, missing `-email`/`-role`, invalid email/role, missing `DATABASE_URL`, and unknown email) |
| R13 | Integration | `TestSessionCleanup_R13_DeletesExpiredAndStopsOnCancel`, `TestSeed_R13_ResetPreservesUsersAndSessions` |
| R14 | Unit + integration | `TestAuthLogs_R14_NoSecretsLoggedOrReturned` (captures `slog` JSON output and response bodies across signup, login, me, logout, malformed-cookie, and DB-error cases; asserts plaintext password, `password_hash`, raw token, `Cookie`, `Set-Cookie`, and `roomlock_session` never appear in logs or JSON bodies) |
| R15 | CI step + unit | Redocly lint (`make lint-api`); web `schema.ts` freshness check in CI; `TestContract_ResponsesMatchOpenAPI` extended to all HTTP methods and `204` responses, plus `TestContract_R15_AuthAndAdminEndpoints` |
| R16 | Measured | Local API + Postgres 17 with 1,000 users and 1,000 active sessions: `GET /auth/me` (5 warm-up, 100 sequential, target p95 < 15 ms) and `POST /auth/login` (5 warm-up, 20 sequential, target p50 15–250 ms, p95 < 300 ms); recorded in PR 3 summary and section 11 at Done |

## 9. Tasks

- [x] PR 1 ([#73](https://github.com/artaro/roomlock/pull/73)): Migration `000003_auth_sessions` (up/down), `internal/auth` package (Argon2id + 4-slot semaphore, email/password validators, token generation/hashing, Postgres repository, expired-session cleanup), `COOKIE_SECURE` config, `deploy/base/api.yaml` (`256Mi` memory limit, `COOKIE_SECURE: "true"`), `docker-compose.yml` (`COOKIE_SECURE: "false"`), and `seed -reset` user-preservation test (R1, R2, R3 semaphore/manifest, R4 validators, R8, R9 config, R13).
- [x] PR 2 ([#74](https://github.com/artaro/roomlock/pull/74)): OpenAPI `0.6.0` first + regenerated `web/src/lib/api/schema.ts`, extended `contract_test.go` (all methods + `204`), HTTP handlers and middleware (`POST /auth/signup`, `POST /auth/login`, `POST /auth/logout`, `GET /auth/me`, `GET /admin/summary`, `RequireAuth`, `RequireRole`), router and `cmd/api` cleanup loop wiring, concurrency test, and no-secret-leak test (R3 concurrency, R4–R11, R14, R15).
- [x] PR 3 ([#75](https://github.com/artaro/roomlock/pull/75)): Operator CLI `api/cmd/promote`, `/promote` copied into `api/Dockerfile`, staging runbook update (`docs/runbooks/staging.md`), and R16 latency measurements recorded in the PR summary (R12, R16).

## 10. Risks and open questions

- **No rate limiting on `/auth/login` or `/auth/signup` until spec 017.** The 4-slot Argon2id semaphore protects the API pod from OOMKill under credential stuffing, and staging is a demo environment with no real customer data, but brute-force throttling and Cloudflare Turnstile on signup are deferred to spec 017 (`Production release`).
- **Duplicate signup returns `409 Conflict`.** Without outbound email (spec 012), returning `409` is required for usable UX; rate limiting in 017 limits automated enumeration.
- **Next.js cookie forwarding in spec 011.** Because the Go API is internal-only, spec 011 must relay `Set-Cookie` headers from the Go API back to the browser and forward `Cookie: roomlock_session=...` on server-side fetches, keeping `HttpOnly`, `SameSite=Lax`, and `Secure` intact.
- **Pod memory headroom.** Raising `api` from `128Mi` to `256Mi` moves summed staging limits from `1,024 MiB` to `1,152 MiB` (limit `1,536 MiB` in 007 R21). Future specs adding Redis or Redpanda must account for this budget.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

Shipped in three implementation PRs: [#73](https://github.com/artaro/roomlock/pull/73) (migration `000003_auth_sessions`, `internal/auth` Argon2id hasher with 4-slot concurrency semaphore, email/password validators, SHA-256 session token store, expired-session cleanup loop, `COOKIE_SECURE` config, `deploy/base/api.yaml` bumped to `256Mi`, and `seed -reset` user-preservation test), [#74](https://github.com/artaro/roomlock/pull/74) (OpenAPI `0.6.0` and regenerated `web/src/lib/api/schema.ts`, multi-method and `204` contract tests, `POST /auth/signup`, `POST /auth/login`, `POST /auth/logout`, `GET /auth/me`, `GET /admin/summary`, `RequireAuth` and `RequireRole` middleware, `cmd/api` cleanup loop wiring, concurrency test, and no-secret-leak test), and [#75](https://github.com/artaro/roomlock/pull/75) (`api/cmd/promote` operator CLI shipped as `/promote` in `api/Dockerfile`, staging admin-promotion runbook in `docs/runbooks/staging.md`, and R16 latency measurements). All 16 requirements (R1–R16) have passing named tests or recorded measurements, verified by `make check-specs` (0 errors, 0 warnings).

**Measurements:**

- **R16 (auth latency after PR 3):** Measured on 2026-12-11 against a local API built from PR #75 (`main` at `d68e821` plus PR 3), `COOKIE_SECURE=false`, Postgres 16 in the dev container (the spec names Postgres 17; 16 is what the dev container provides), 4 CPUs. Dataset: 1,000 `users` rows and 1,000 active `sessions` rows (`ANALYZE` run). Sequential `curl` requests timed with `%{time_total}`, linear-interpolated percentiles; each login sent the previous session cookie so it rotated and kept active sessions at 1,000. Two runs:

| Request | Warm-up | Counted | p50 | p95 | max | Target |
| --- | --- | --- | --- | --- | --- | --- |
| `GET /auth/me`, run 1 | 5 | 100 | 0.7 ms | 1.0 ms | 2.2 ms | p95 < 15 ms |
| `GET /auth/me`, run 2 | 5 | 100 | 0.6 ms | 1.1 ms | 7.0 ms | p95 < 15 ms |
| `POST /auth/login`, run 1 | 5 | 20 | 29.7 ms | 41.1 ms | 42.2 ms | p50 15–250 ms, p95 < 300 ms |
| `POST /auth/login`, run 2 | 5 | 20 | 26.1 ms | 31.1 ms | 31.3 ms | p50 15–250 ms, p95 < 300 ms |

  All requests returned `200` with zero API errors. Both targets met; keeping `POST /auth/login` above the 15 ms lower bound confirms Argon2id runs at its full cost rather than being bypassed or cheapened.
- **R3 (concurrency bound):** `TestHasher_R3_SemaphoreRespectsLimitAndContext` confirmed 20 concurrent hashes peak at exactly 4 in flight and cancelled waiters return immediately; `TestLogin_R3_ConcurrentSemaphoreBounded` ran 20 simultaneous `POST /auth/login` requests against Postgres with 10 × `200`, 10 × `401`, and zero `500` errors.

**What surprised us and lessons:**

- **Front-loaded spec review paid off on code PRs.** The full spec review on #68 caught 1 blocker and 5 should-fix issues before any code was written—including Go's `encoding/json` silently replacing raw invalid UTF-8 bytes with `U+FFFD`, a shutdown deadlock in the cleanup goroutine, and missing `.UTC()` normalization on `TIMESTAMPTZ` scans. As a result, PR 1 (#73) and PR 2 (#74) passed both light code review and security/concurrency review with zero findings.
- **Go toolchain coupling in `x/crypto`.** `golang.org/x/crypto` v0.56.0+ requires Go 1.26, which would have silently bumped `api/go.mod` and broken the `golang:1.25-alpine` Docker build; pinning to `v0.55.0` kept the toolchain intact.
- **Security review catches operational runbooks too.** On PR 3 (#75), `cmd/promote` and the Dockerfile had zero findings, while the light and security reviews caught two real issues in `docs/runbooks/staging.md`: passing the plaintext admin password in `curl -d` command-line arguments (visible in `ps`, fixed by piping from the `printf` builtin into `curl --data-binary @-`) and stopping a `sudo` port-forward with unprivileged `kill %1` (`EPERM`, fixed via `sudo -v`, `PF_PID=$!`, and `sudo kill "$PF_PID"`).
- **Startup cleanup run.** Running expired-session cleanup once at server start before the hourly ticker keeps frequent staging redeploys from indefinitely postponing cleanup.

## 12. Interview notes

"I chose database-backed opaque sessions over stateless JWTs because hotel bookings and admin roles need immediate logout and immediate role revocation—with a JWT you either accept stale permissions until expiry or build a revocation store that turns it back into a session table. Each session token is 32 bytes from `crypto/rand`, sent only in an `HttpOnly`, `SameSite=Lax`, `Secure` cookie, and stored in Postgres as a SHA-256 hash so a database leak can't hijack live sessions. Passwords use Argon2id at OWASP's 19 MiB baseline behind a 4-slot concurrency semaphore, and we bumped the API pod's memory limit to 256 MiB after realizing unbounded concurrent hashes would OOMKill a 128 MiB container. On login, unknown emails still run Argon2id against a dummy hash so attackers can't enumerate accounts by timing, and every login rotates the session to prevent session fixation."

## 13. Further reading

- [OWASP Password Storage Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html)
- [OWASP Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
- [OWASP Authentication Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)
- [NIST SP 800-63B: Memorized Secret Verifiers](https://pages.nist.gov/800-63-3/sp800-63b.html#sec5)
- [RFC 9110: HTTP Semantics — 401 and 403](https://httpwg.org/specs/rfc9110.html#status.401)
- [MDN: Using HTTP cookies](https://developer.mozilla.org/en-US/docs/Web/HTTP/Guides/Cookies)

## Changelog

- 2026-12-11: Draft created. Prototyped migration `000003`, session lookup, empty/populated admin summary, and `TRUNCATE hotels CASCADE` preservation against Postgres 17 before opening for review.
- 2026-12-11: Independent full review on PR #68 (1 blocker, 5 should-fix, 8 nits), all fixed. Added `utf8.Valid(bodyBytes)` before JSON decoding so Go's `encoding/json` cannot coerce raw invalid UTF-8 bytes to U+FFFD; qualified R7 and R10 for 500 DB errors; pinned down repeated `Content-Type`, missing/`null`/wrong-type JSON fields, and ASCII-only email trimming (`strings.Trim(raw, " \t\r\n")`); prevented background cleanup deadlock with a child `cleanupCtx` cancelled before `wg.Wait()` and `pool.Close()`; normalized `User.CreatedAt` with `.UTC()`; added shared `noStore` middleware, `base64.RawStdEncoding`, `http.Cookie{MaxAge: -1}`, 5-byte minimum email length, `cmd/promote` P2 validation order and `kubectl exec` command, Redocly logout warning note, updated `Depends on` (`001, 002, 006, 007`), and expanded R14 log assertions.
- 2026-12-11: Verification review on PR #68 (`835973f`): 0 blockers, 0 should-fix, 1 nit — fixed by having `RequireAuth` and `RequireRole` also set `Cache-Control: no-store` on entry alongside `noStore` on `/auth` and `/admin`.
- 2026-12-11: Approved: Art merged the spec PR (#68).
- 2026-12-11: Implementing: PR 1 (migration `000003`, `internal/auth`, `COOKIE_SECURE`, API memory limit) opened by Claude. `golang.org/x/crypto` is pinned to v0.55.0, the newest release that still builds with Go 1.25 (`api/go.mod`, `golang:1.25-alpine`); v0.56.0 and later require Go 1.26.
- 2026-12-11: PR 2 (HTTP endpoints, middleware, OpenAPI 0.6.0) opened by Claude. `cmd/api` runs the session cleanup at start and then hourly (R13 says hourly; the extra run at start keeps frequent redeploys from postponing cleanup). Validation unit tests for R4's email and password rules live in `internal/auth` as `TestValidate_R4_*`, next to the HTTP-level `TestAuthValidation_R4_CheckOrderAndBoundaries`.
- 2026-12-11: PR 3 (`cmd/promote`, runbook, R16 measurements) opened by Claude. R16 met: `GET /auth/me` p95 1.0 to 1.1 ms (target < 15 ms), `POST /auth/login` p50 26 to 30 ms and p95 31 to 41 ms (targets p50 15 to 250 ms, p95 < 300 ms), measured on Postgres 16 in the dev container rather than 17; numbers in the PR 3 summary. The runbook documents signing up through a port-forward until spec 011 adds a sign-up page.
- 2026-12-11: Done. Built in #73, #74 and #75. R16 latency measurements and lessons recorded in section 11.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
