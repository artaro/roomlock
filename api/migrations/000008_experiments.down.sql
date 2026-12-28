-- Spec 015 R1: drop the experiment tables and the visitor on bookings. The
-- experiments consumer's rows go first: the old check refuses them.
DELETE FROM processed_events WHERE consumer = 'experiments';
ALTER TABLE processed_events DROP CONSTRAINT processed_events_consumer_check;
ALTER TABLE processed_events ADD CONSTRAINT processed_events_consumer_check
    CHECK (consumer IN ('email', 'analytics'));
ALTER TABLE bookings DROP COLUMN visitor_id;
DROP TABLE visitor_bookings;
DROP TABLE experiment_exposures;
DROP TABLE experiments;
