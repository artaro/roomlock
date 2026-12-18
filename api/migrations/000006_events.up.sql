-- Spec 012 R1: the transactional outbox and the two consumers' tables.

-- Written in the same transaction as the booking change it describes (R2).
CREATE TABLE outbox_events (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id         UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    event_type       TEXT NOT NULL CHECK (event_type IN ('booking.confirmed', 'booking.cancelled')),
    -- The Kafka message key. CASCADE: seed -reset clears events with their bookings.
    booking_id       BIGINT NOT NULL REFERENCES bookings (id) ON DELETE CASCADE,
    payload          JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    published_at     TIMESTAMPTZ,
    publish_attempts INTEGER NOT NULL DEFAULT 0 CHECK (publish_attempts >= 0),
    -- A booking is confirmed once and cancelled once, so each transition has one event.
    CONSTRAINT outbox_events_one_per_transition UNIQUE (booking_id, event_type)
);
-- The relay's queue: only unpublished rows, in id order.
CREATE INDEX outbox_events_unpublished_idx ON outbox_events (id) WHERE published_at IS NULL;
-- The cleanup's queue: published rows by age.
CREATE INDEX outbox_events_published_at_idx ON outbox_events (published_at) WHERE published_at IS NOT NULL;

-- One row per event a consumer has applied, written in the same transaction as its effect (R10).
CREATE TABLE processed_events (
    consumer     TEXT NOT NULL CHECK (consumer IN ('email', 'analytics')),
    event_id     UUID NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (consumer, event_id)
);
CREATE INDEX processed_events_processed_at_idx ON processed_events (processed_at);

-- The fake mailbox (R11): what a real email provider would have been asked to send.
CREATE TABLE sent_emails (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id   UUID NOT NULL UNIQUE,
    booking_id BIGINT NOT NULL REFERENCES bookings (id) ON DELETE CASCADE,
    user_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    to_address TEXT NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('booking_confirmed', 'booking_cancelled')),
    subject    TEXT NOT NULL,
    body       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX sent_emails_user_created_idx ON sent_emails (user_id, created_at DESC, id DESC);

-- The analytics consumer's read model (R12). CASCADE: seed -reset clears it with the hotels.
CREATE TABLE booking_daily_stats (
    day               DATE NOT NULL,
    hotel_id          BIGINT NOT NULL REFERENCES hotels (id) ON DELETE CASCADE,
    confirmed         INTEGER NOT NULL DEFAULT 0 CHECK (confirmed >= 0),
    confirmed_revenue NUMERIC(14, 2) NOT NULL DEFAULT 0 CHECK (confirmed_revenue >= 0),
    cancelled         INTEGER NOT NULL DEFAULT 0 CHECK (cancelled >= 0),
    refunds_owed      NUMERIC(14, 2) NOT NULL DEFAULT 0 CHECK (refunds_owed >= 0),
    PRIMARY KEY (day, hotel_id)
);
