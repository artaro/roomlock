-- Spec 017 section 6.1: when each scheduled job last worked. Both rows start at the
-- time of the migration, so a job that never runs goes stale too.
CREATE TABLE job_runs (
    job             TEXT PRIMARY KEY,
    last_success_at TIMESTAMPTZ NOT NULL
);
INSERT INTO job_runs (job, last_success_at) VALUES ('backup', now()), ('daily', now());
