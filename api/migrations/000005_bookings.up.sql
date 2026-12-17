-- Spec 010 R1: bookings, the hold states they need, and the fake provider's ledger.

-- A hold is 'booked' once a booking takes it, 'released' when its owner lets it go.
ALTER TABLE holds DROP CONSTRAINT holds_status_check;
ALTER TABLE holds ADD CONSTRAINT holds_status_check
    CHECK (status IN ('active', 'expired', 'booked', 'released'));

CREATE TABLE bookings (
    id                     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id                BIGINT NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    hold_id                BIGINT NOT NULL REFERENCES holds (id) ON DELETE CASCADE,
    status                 TEXT NOT NULL CHECK (status IN ('pending', 'confirmed', 'failed', 'cancelled')),
    payment_method         TEXT NOT NULL CHECK (payment_method ~ '^pm_[a-z0-9_]{1,64}$'),
    total_price            NUMERIC(12, 2) NOT NULL CHECK (total_price >= 0),
    free_cancellation      BOOLEAN NOT NULL,
    idempotency_key        TEXT NOT NULL CHECK (octet_length(idempotency_key) BETWEEN 1 AND 128),
    -- Provider idempotency keys are built from this, never from id: seed -reset restarts id.
    payment_key            UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    payment_attempts       INTEGER  NOT NULL DEFAULT 1 CHECK (payment_attempts >= 1),
    next_attempt_at        TIMESTAMPTZ,
    charge_ref             TEXT,
    failure_reason         TEXT CHECK (failure_reason IN ('card_declined', 'insufficient_funds', 'invalid_payment_method', 'provider_unavailable')),
    refund_amount          NUMERIC(12, 2) CHECK (refund_amount > 0),
    refund_status          TEXT CHECK (refund_status IN ('pending', 'succeeded')),
    refund_attempts        INTEGER  NOT NULL DEFAULT 0 CHECK (refund_attempts >= 0),
    refund_next_attempt_at TIMESTAMPTZ,
    refund_ref             TEXT,
    created_at             TIMESTAMPTZ NOT NULL,
    confirmed_at           TIMESTAMPTZ,
    cancelled_at           TIMESTAMPTZ,
    CONSTRAINT bookings_user_idempotency_key_uniq UNIQUE (user_id, idempotency_key),
    -- Each column is set in exactly the states that own it (section 6.2).
    CONSTRAINT bookings_pending_fields   CHECK ((status = 'pending') = (next_attempt_at IS NOT NULL)),
    CONSTRAINT bookings_charged_fields   CHECK ((status IN ('confirmed', 'cancelled')) = (charge_ref IS NOT NULL)
                                             AND (status IN ('confirmed', 'cancelled')) = (confirmed_at IS NOT NULL)),
    CONSTRAINT bookings_failed_fields    CHECK ((status = 'failed') = (failure_reason IS NOT NULL)),
    CONSTRAINT bookings_cancelled_fields CHECK ((status = 'cancelled') = (cancelled_at IS NOT NULL)),
    CONSTRAINT bookings_refund_fields    CHECK (
        (refund_amount IS NULL) = (refund_status IS NULL)
        AND (refund_amount IS NULL OR (status = 'cancelled' AND refund_amount <= total_price))
        AND (refund_status IS NOT DISTINCT FROM 'pending') = (refund_next_attempt_at IS NOT NULL)
        AND (refund_status IS NOT DISTINCT FROM 'succeeded') = (refund_ref IS NOT NULL))
);

-- At most one booking that is not 'failed' per hold: a declined card frees the hold for another try.
CREATE UNIQUE INDEX bookings_one_live_per_hold ON bookings (hold_id) WHERE status <> 'failed';
-- My trips: newest first, per user.
CREATE INDEX bookings_user_created_idx ON bookings (user_id, created_at DESC, id DESC);
-- The reconciler's two work queues stay tiny: rows leave them when resolved.
CREATE INDEX bookings_payment_due_idx ON bookings (next_attempt_at, id) WHERE status = 'pending';
CREATE INDEX bookings_refund_due_idx  ON bookings (refund_next_attempt_at, id) WHERE refund_status = 'pending';

-- The fake payment provider's own ledger. With a real provider this data lives at the
-- provider; only internal/payment's Fake reads or writes these tables.
CREATE TABLE fake_provider_charges (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    idempotency_key TEXT NOT NULL UNIQUE,
    payment_method  TEXT NOT NULL,
    amount          NUMERIC(12, 2) NOT NULL CHECK (amount >= 0),
    currency        TEXT NOT NULL CHECK (currency = 'THB'),
    status          TEXT NOT NULL CHECK (status IN ('succeeded', 'declined')),
    decline_code    TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((status = 'declined') = (decline_code IS NOT NULL))
);

CREATE TABLE fake_provider_refunds (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    charge_id       BIGINT NOT NULL REFERENCES fake_provider_charges (id),
    idempotency_key TEXT NOT NULL UNIQUE,
    amount          NUMERIC(12, 2) NOT NULL CHECK (amount > 0),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
