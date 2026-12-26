-- name: GetWorkspaceSubscription :one
SELECT * FROM workspace_subscription WHERE workspace_id = $1;

-- name: SetWorkspaceSubscription :one
-- Admin-managed plan + seats for the self-hosted license backend. The upsert
-- bumps subscription_version so entitlement consumers can observe that the
-- effective policy changed. trial and cancel_at_period_end are informational:
-- enforcement always derives from plan + purchased_seats.
INSERT INTO workspace_subscription (
    workspace_id, plan, purchased_seats, subscription_version,
    trial_started_at, trial_ends_at, cancel_at_period_end
) VALUES (
    $1, $2, $3, 1, $4, $5, $6
)
ON CONFLICT (workspace_id) DO UPDATE SET
    plan = EXCLUDED.plan,
    purchased_seats = EXCLUDED.purchased_seats,
    subscription_version = workspace_subscription.subscription_version + 1,
    trial_started_at = EXCLUDED.trial_started_at,
    trial_ends_at = EXCLUDED.trial_ends_at,
    cancel_at_period_end = EXCLUDED.cancel_at_period_end,
    updated_at = now()
RETURNING *;

-- name: DeleteWorkspaceSubscription :exec
DELETE FROM workspace_subscription WHERE workspace_id = $1;
