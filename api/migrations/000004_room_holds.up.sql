-- Spec 009 R1: room holds with per-user idempotency and active-hold expiry index.

CREATE TABLE holds (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- RESTRICT: deleting a user with holds would leak inventory.held forever.
    user_id         BIGINT NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    -- CASCADE: seed -reset (TRUNCATE hotels ... CASCADE) clears holds too.
    room_type_id    BIGINT NOT NULL REFERENCES room_types (id) ON DELETE CASCADE,
    check_in        DATE NOT NULL,
    check_out       DATE NOT NULL,
    guests          SMALLINT NOT NULL CHECK (guests BETWEEN 1 AND 10),
    total_price     NUMERIC(12, 2) NOT NULL CHECK (total_price >= 0),
    status          TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'expired')),
    idempotency_key TEXT NOT NULL CHECK (octet_length(idempotency_key) BETWEEN 1 AND 128),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL,
    CHECK (check_out > check_in),
    CHECK (check_out - check_in <= 30),
    CHECK (expires_at > created_at),
    CONSTRAINT holds_user_idempotency_key_uniq UNIQUE (user_id, idempotency_key)
);

-- Keeps the 15-second expiry sweeper on a tiny index of active holds only.
CREATE INDEX holds_active_expires_at_idx
    ON holds (expires_at, id)
    WHERE status = 'active';
