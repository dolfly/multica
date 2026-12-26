-- Self-hosted workspace subscription (local license backend, DO-755).
--
-- Migration numbering: fork-owned migrations live in the reserved 900000+
-- range (AGENTS.md, DO-499) so they cannot collide with the shared upstream
-- integer sequence; this is 900002.
--
-- Multica Cloud stores subscription facts in its product database and serves
-- them through the private policy / capacity endpoints. A self-hosted
-- deployment has no Cloud, so the admin-managed plan + purchased seats for a
-- workspace live here. This table contains no Stripe state: payment is
-- offline / a license file, and Stripe-scoped endpoints stay unavailable.
--
-- No foreign keys (repo rule, MUL-11569): workspace deletion removes these
-- rows explicitly in the application-owned teardown plan.
CREATE TABLE workspace_subscription (
    workspace_id UUID PRIMARY KEY,
    plan TEXT NOT NULL DEFAULT 'free' CHECK (plan IN ('free', 'pro', 'business', 'scale')),
    purchased_seats INTEGER NOT NULL DEFAULT 0 CHECK (purchased_seats >= 0),
    subscription_version INTEGER NOT NULL DEFAULT 1 CHECK (subscription_version >= 1),
    trial_started_at TIMESTAMPTZ,
    trial_ends_at TIMESTAMPTZ,
    cancel_at_period_end BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((trial_started_at IS NULL) = (trial_ends_at IS NULL))
);
