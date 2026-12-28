-- =====================
-- OpenConnector connections (DO-762)
-- =====================

-- name: UpsertOpenConnectorTeamConnection :one
-- A workspace holds one team account per OpenConnector app. A repeated connect
-- reactivates the row instead of inserting another.
INSERT INTO openconnector_connection (
    workspace_id, owner_user_id, service, connection_id, display_name, connected_by
) VALUES (
    $1, NULL, $2, $3, $4, $5
)
ON CONFLICT (workspace_id, service) WHERE owner_user_id IS NULL DO UPDATE SET
    connection_id = EXCLUDED.connection_id,
    display_name  = EXCLUDED.display_name,
    connected_by  = EXCLUDED.connected_by,
    status        = 'active',
    updated_at    = now()
RETURNING *;

-- name: UpsertOpenConnectorPersonalConnection :one
-- One personal account per member per app per workspace.
INSERT INTO openconnector_connection (
    workspace_id, owner_user_id, service, connection_id, display_name, connected_by
) VALUES (
    $1, $2, $3, $4, $5, $6
)
ON CONFLICT (workspace_id, owner_user_id, service) WHERE owner_user_id IS NOT NULL DO UPDATE SET
    connection_id = EXCLUDED.connection_id,
    display_name  = EXCLUDED.display_name,
    connected_by  = EXCLUDED.connected_by,
    status        = 'active',
    updated_at    = now()
RETURNING *;

-- name: ListOpenConnectorTeamConnections :many
-- Active and expired team accounts, newest first. Revoked rows are history.
SELECT * FROM openconnector_connection
WHERE workspace_id = $1 AND owner_user_id IS NULL AND status <> 'revoked'
ORDER BY connected_at DESC;

-- name: ListOpenConnectorPersonalConnections :many
-- A member's personal accounts in one workspace, active and expired.
SELECT * FROM openconnector_connection
WHERE workspace_id = $1 AND owner_user_id = $2 AND status <> 'revoked'
ORDER BY connected_at DESC;

-- name: GetOpenConnectorConnection :one
SELECT * FROM openconnector_connection
WHERE id = $1 AND workspace_id = $2;

-- name: GetOpenConnectorConnectionForOwner :one
-- A member's personal account, found by mirror id; the owner check keeps one
-- member from revoking another's account.
SELECT * FROM openconnector_connection
WHERE id = $1 AND owner_user_id = $2;

-- name: SetOpenConnectorConnectionStatus :exec
UPDATE openconnector_connection
SET status = $3, updated_at = now()
WHERE id = $1 AND workspace_id = $2;

-- name: RevokeOpenConnectorConnectionsForServiceAll :exec
-- The OpenConnector panel removes the credential for the whole single-tenant
-- service, so every mirror row across every workspace goes away with it.
UPDATE openconnector_connection
SET status = 'revoked', updated_at = now()
WHERE service = $1 AND status <> 'revoked';

-- name: TouchOpenConnectorConnection :exec
UPDATE openconnector_connection SET last_used_at = now()
WHERE id = $1 AND workspace_id = $2;
