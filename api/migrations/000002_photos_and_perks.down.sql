ALTER TABLE room_types
    DROP COLUMN IF EXISTS breakfast_included,
    DROP COLUMN IF EXISTS free_cancellation,
    DROP COLUMN IF EXISTS photo_key;

ALTER TABLE hotels
    DROP COLUMN IF EXISTS photo_key;
