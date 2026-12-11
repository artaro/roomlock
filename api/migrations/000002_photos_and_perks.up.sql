ALTER TABLE hotels
    ADD COLUMN photo_key TEXT CHECK (photo_key ~ '^[a-z0-9-]{1,40}$');

ALTER TABLE room_types
    ADD COLUMN photo_key          TEXT CHECK (photo_key ~ '^[a-z0-9-]{1,40}$'),
    ADD COLUMN free_cancellation  BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN breakfast_included BOOLEAN NOT NULL DEFAULT false;
