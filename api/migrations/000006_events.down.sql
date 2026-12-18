-- Spec 012 R1: drop the outbox and the consumers' tables.
DROP TABLE booking_daily_stats;
DROP TABLE sent_emails;
DROP TABLE processed_events;
DROP TABLE outbox_events;
