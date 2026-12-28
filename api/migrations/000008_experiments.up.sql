-- Spec 015 R1: experiments, who saw them, and which visitors booked.

-- A running experiment never changes; only stopped_at is ever updated (R7).
CREATE TABLE experiments (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    key                TEXT NOT NULL UNIQUE CHECK (key ~ '^[a-z][a-z0-9-]{2,49}$'),
    description        TEXT NOT NULL CHECK (char_length(description) BETWEEN 1 AND 200),
    treatment_percent  SMALLINT NOT NULL CHECK (treatment_percent BETWEEN 10 AND 90),
    -- Rates are in basis points: 250 is 2.5%.
    baseline_bps       SMALLINT NOT NULL CHECK (baseline_bps BETWEEN 10 AND 9000),
    minimum_effect_bps SMALLINT NOT NULL CHECK (minimum_effect_bps BETWEEN 10 AND 5000),
    -- The sample size per variant, fixed at creation (R8).
    planned_control    INTEGER NOT NULL CHECK (planned_control > 0),
    planned_treatment  INTEGER NOT NULL CHECK (planned_treatment > 0),
    started_at         TIMESTAMPTZ NOT NULL,
    stopped_at         TIMESTAMPTZ CHECK (stopped_at >= started_at), -- NULL while running
    CHECK (baseline_bps + minimum_effect_bps <= 9900)
);

CREATE TABLE experiment_exposures (
    experiment_id BIGINT NOT NULL REFERENCES experiments (id) ON DELETE CASCADE,
    visitor_id    UUID NOT NULL,
    variant       TEXT NOT NULL CHECK (variant IN ('control', 'treatment')),
    exposed_at    TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, visitor_id) -- the first exposure counts (R4)
);
-- Each variant's first planned visitors, in order (R12).
CREATE INDEX experiment_exposures_sample_idx
    ON experiment_exposures (experiment_id, variant, exposed_at, visitor_id);

-- Written by the worker's experiments consumer (R6). No foreign key to
-- bookings: seed -reset deletes those every night on staging (R1).
CREATE TABLE visitor_bookings (
    event_id    UUID PRIMARY KEY,
    visitor_id  UUID NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX visitor_bookings_visitor_idx ON visitor_bookings (visitor_id, occurred_at);

ALTER TABLE processed_events DROP CONSTRAINT processed_events_consumer_check;
ALTER TABLE processed_events ADD CONSTRAINT processed_events_consumer_check
    CHECK (consumer IN ('email', 'analytics', 'experiments'));

-- Last, because it locks bookings: the running worker locks processed_events
-- first and then bookings, so the other order can deadlock with it.
ALTER TABLE bookings ADD COLUMN visitor_id UUID; -- NULL without a valid header (R5)
