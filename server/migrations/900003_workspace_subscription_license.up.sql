-- Self-hosted license metadata (DO-757 license mode).
--
-- The license replaces the direct plan/seats admin input. The decrypted
-- license's identity, expiry and note are recorded alongside the enforced
-- plan/seats so the entitlement layer can downgrade an expired license to Free
-- at read time and the Billing summary can surface which license is applied
-- and when it expires.
--
-- Migration numbering: fork-owned migrations live in the reserved 900000+
-- range (AGENTS.md, DO-499); this is 900003.

ALTER TABLE workspace_subscription
    ADD COLUMN license_id TEXT,
    ADD COLUMN license_expires_at TIMESTAMPTZ,
    ADD COLUMN license_note TEXT;
