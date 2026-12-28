-- Spec 014 R8: the W3C traceparent of the request that wrote the event, so the
-- worker's spans and log lines join it. NULL for a booking that the reconciler
-- settled (R9). No CHECK: a bad value must never roll back a booking.
ALTER TABLE outbox_events ADD COLUMN traceparent TEXT;
