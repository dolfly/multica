-- Upsert key for a personal connection: one personal account per member per
-- app per workspace.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS openconnector_connection_personal_unique
    ON openconnector_connection (workspace_id, owner_user_id, service)
    WHERE owner_user_id IS NOT NULL;
