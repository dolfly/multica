-- Upsert key for a team connection: one team account per app per workspace.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS openconnector_connection_team_unique
    ON openconnector_connection (workspace_id, service)
    WHERE owner_user_id IS NULL;
