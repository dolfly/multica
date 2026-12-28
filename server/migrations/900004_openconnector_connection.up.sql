-- DO-762: OpenConnector connection mirror. OpenConnector (DO-753) is the
-- self-hosted connector channel; its connections were read live from the
-- connector with no local mirror and no scope, so the Connected Apps gateway
-- could not authorize them like Composio's. This table mirrors them with the
-- same team / personal scope + agent_app assignment model Composio uses, so
-- one channel resolves, authorizes and reports "who is using" a connection
-- the same way the other does.
--
--   owner_user_id NULL  = the workspace's team account for the app
--   owner_user_id set   = that member's personal account in the workspace
--
-- Because OpenConnector is single-tenant, several scope rows for one app can
-- point at the same upstream connection_id; the scope/owner attribution is
-- what the gateway authorizes against. The upstream credential itself stays
-- a shared single-tenant resource managed through the OpenConnector panel.
--
-- No foreign keys (repo rule): workspace, member and agent teardown delete
-- these rows explicitly.
CREATE TABLE IF NOT EXISTS openconnector_connection (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id  UUID NOT NULL,
    owner_user_id UUID,
    service       TEXT NOT NULL,
    connection_id TEXT NOT NULL,
    display_name  TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'expired', 'revoked')),
    connected_by  UUID NOT NULL,
    connected_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at  TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
