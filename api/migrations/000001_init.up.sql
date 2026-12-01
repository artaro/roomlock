-- Core catalog and inventory tables. Bookings, payments, outbox and
-- experiments arrive in later migrations as those features are built.

CREATE TABLE users (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'guest' CHECK (role IN ('guest', 'admin')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE hotels (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        TEXT NOT NULL,
    city        TEXT NOT NULL,
    stars       SMALLINT NOT NULL CHECK (stars BETWEEN 1 AND 5),
    rating      NUMERIC(3, 1) CHECK (rating BETWEEN 0 AND 10),
    lat         DOUBLE PRECISION,
    lng         DOUBLE PRECISION,
    description TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX hotels_city_idx ON hotels (lower(city));

CREATE TABLE room_types (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    hotel_id   BIGINT NOT NULL REFERENCES hotels (id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    capacity   SMALLINT NOT NULL CHECK (capacity > 0),
    base_price NUMERIC(12, 2) NOT NULL CHECK (base_price >= 0)
);

CREATE INDEX room_types_hotel_idx ON room_types (hotel_id);

-- One row per room type per night. The CHECK is the last line of defence
-- against overselling, even if application code has a bug.
CREATE TABLE inventory (
    room_type_id BIGINT NOT NULL REFERENCES room_types (id) ON DELETE CASCADE,
    night        DATE NOT NULL,
    total        INT NOT NULL CHECK (total >= 0),
    held         INT NOT NULL DEFAULT 0 CHECK (held >= 0),
    booked       INT NOT NULL DEFAULT 0 CHECK (booked >= 0),
    price        NUMERIC(12, 2) NOT NULL CHECK (price >= 0),
    PRIMARY KEY (room_type_id, night),
    CONSTRAINT inventory_no_oversell CHECK (held + booked <= total)
);
