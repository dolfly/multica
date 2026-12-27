-- name: GetWorkspaceSubscription :one
SELECT * FROM workspace_subscription WHERE workspace_id = $1;

-- name: SetWorkspaceSubscription :one
-- Admin-managed license application for the self-hosted license backend
-- (DO-757). The upsert bumps subscription_version so entitlement consumers can
-- observe that the effective policy changed. license_id/expires_at/note carry
-- the decrypted license's identity and expiry; trial and cancel_at_period_end
-- are cleared by the license path (the license is the source of truth).
INSERT INTO workspace_subscription (
    workspace_id, plan, purchased_seats, subscription_version,
    trial_started_at, trial_ends_at, cancel_at_period_end,
    license_id, license_expires_at, license_note
) VALUES (
    $1, $2, $3, 1, $4, $5, $6, $7, $8, $9
)
ON CONFLICT (workspace_id) DO UPDATE SET
    plan = EXCLUDED.plan,
    purchased_seats = EXCLUDED.purchased_seats,
    subscription_version = workspace_subscription.subscription_version + 1,
    trial_started_at = EXCLUDED.trial_started_at,
    trial_ends_at = EXCLUDED.trial_ends_at,
    cancel_at_period_end = EXCLUDED.cancel_at_period_end,
    license_id = EXCLUDED.license_id,
    license_expires_at = EXCLUDED.license_expires_at,
    license_note = EXCLUDED.license_note,
    updated_at = now()
RETURNING *;

-- name: DeleteWorkspaceSubscription :exec
DELETE FROM workspace_subscription WHERE workspace_id = $1;
