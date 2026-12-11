-- Spec 008 R1: accounts and database-backed sessions.

-- Emails are stored trimmed and lowercased, so the UNIQUE index from 000001
-- is also case-insensitive.
ALTER TABLE users
    ADD CONSTRAINT users_email_normalized
    CHECK (email = lower(btrim(email)) AND octet_length(email) BETWEEN 5 AND 254);

-- Only SHA-256(token) is stored: a leaked row can't be used as a cookie.
CREATE TABLE sessions (
    token_hash BYTEA PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    CHECK (expires_at > created_at)
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);
