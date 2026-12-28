-- Spec 014 R8: drop the event's trace context.
ALTER TABLE outbox_events DROP COLUMN traceparent;
