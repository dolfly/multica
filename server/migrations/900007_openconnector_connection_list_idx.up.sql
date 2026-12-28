-- Hot read path: the gateway lists one owner's active accounts and the app
-- overview lists the workspace's team accounts.
CREATE INDEX CONCURRENTLY IF NOT EXISTS openconnector_connection_list_idx
    ON openconnector_connection (workspace_id, status, service);
