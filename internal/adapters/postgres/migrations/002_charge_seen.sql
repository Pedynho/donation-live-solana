-- First confirmed (not yet finalized) transaction that cited the charge's reference. Only feeds the
-- "confirming" status of GET /api/charges/{id}; the donation still waits for finality.
ALTER TABLE charges ADD COLUMN seen_at TIMESTAMPTZ;
ALTER TABLE charges ADD COLUMN seen_signature TEXT;
