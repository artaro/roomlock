DROP TABLE IF EXISTS sessions;

ALTER TABLE users
    DROP CONSTRAINT IF EXISTS users_email_normalized;
