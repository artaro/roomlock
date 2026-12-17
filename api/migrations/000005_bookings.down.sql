DROP TABLE IF EXISTS fake_provider_refunds;
DROP TABLE IF EXISTS fake_provider_charges;
DROP TABLE IF EXISTS bookings;
-- Fails, and so stops the down migration, while any hold is 'booked' or 'released':
-- rewriting them would make inventory.held and inventory.booked lie.
ALTER TABLE holds DROP CONSTRAINT holds_status_check;
ALTER TABLE holds ADD CONSTRAINT holds_status_check CHECK (status IN ('active', 'expired'));
