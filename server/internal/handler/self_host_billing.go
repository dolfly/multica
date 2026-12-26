package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/internal/selfhostbilling"
)

// Self-hosted workspace subscriptions (DO-755). When no MULTICA_CLOUD_URL is
// configured and billing_workspace_subscriptions is on, the summary and the
// admin plan/seat management are served from the local license store; Stripe
// checkout/prices/portal stay unavailable.

// selfHostedSubscriptionsActive reports whether the local license backend is
// the one answering subscription requests: the service is wired only when
// Cloud is absent, and every route here is additionally gated on the flag by
// requireCloudSubscriptionWorkspace.
func (h *Handler) selfHostedSubscriptionsActive() bool {
	return h != nil && h.SelfHostedSubscriptions != nil && (h.CloudClient == nil || !h.CloudClient.Enabled())
}

// GetSelfHostedWorkspaceSubscriptionSummary serves the local summary. It
// replaces the Cloud proxy for the same route and keeps the member-readable
// contract.
func (h *Handler) GetSelfHostedWorkspaceSubscriptionSummary(w http.ResponseWriter, r *http.Request) {
	workspaceID, _, ok := h.requireCloudSubscriptionWorkspace(w, r)
	if !ok {
		return
	}
	if !h.selfHostedSubscriptionsActive() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	wsUUID, err := uuid.Parse(workspaceID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "workspace_id is required")
		return
	}
	summary, err := h.SelfHostedSubscriptions.Summary(r.Context(), wsUUID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load subscription")
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

// selfHostedSubscriptionUpdateRequest is the admin-managed plan/seat change.
// Only plan and seats are enforced; trial_ends_at and cancel_at_period_end are
// informational and reported back by the summary.
type selfHostedSubscriptionUpdateRequest struct {
	Plan              string     `json:"plan"`
	Seats             int32      `json:"seats"`
	TrialEndsAt       *time.Time `json:"trial_ends_at,omitempty"`
	CancelAtPeriodEnd bool       `json:"cancel_at_period_end,omitempty"`
}

// SetSelfHostedWorkspaceSubscription records the admin-managed plan and seats
// for a workspace and answers with the refreshed summary. Owner/admin only.
func (h *Handler) SetSelfHostedWorkspaceSubscription(w http.ResponseWriter, r *http.Request) {
	workspaceID, _, ok := h.requireCloudSubscriptionWorkspace(w, r, "owner", "admin")
	if !ok {
		return
	}
	if !h.selfHostedSubscriptionsActive() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	wsUUID, err := uuid.Parse(workspaceID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "workspace_id is required")
		return
	}
	body, ok := readCloudJSONBody(w, r)
	if !ok {
		return
	}
	var in selfHostedSubscriptionUpdateRequest
	if err := json.Unmarshal(body, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if in.Seats < 0 {
		writeError(w, http.StatusBadRequest, "seats cannot be negative")
		return
	}
	_, err = h.SelfHostedSubscriptions.SetPlan(r.Context(), wsUUID, selfhostbilling.SetPlanParams{
		Plan:              selfhostbilling.PlanName(in.Plan),
		Seats:             in.Seats,
		TrialEndsAt:       in.TrialEndsAt,
		CancelAtPeriodEnd: in.CancelAtPeriodEnd,
	})
	if err != nil {
		var msg string
		switch {
		case errors.Is(err, selfhostbilling.ErrUnknownPlan):
			msg = "plan must be free, pro, business, or scale"
		case errors.Is(err, selfhostbilling.ErrPaidPlanRequiresSeats):
			msg = "a paid plan requires at least one purchased seat"
		default:
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	summary, err := h.SelfHostedSubscriptions.Summary(r.Context(), wsUUID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load subscription")
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

// writeSelfHostedNotApplicable reports a Stripe-scoped subscription endpoint as
// unavailable under the self-hosted license model. It replaces the generic
// "cloud runtime not configured" answer so an operator enabling the flag sees
// an accurate reason instead of a misconfiguration hint.
func writeSelfHostedNotApplicable(w http.ResponseWriter) {
	writeErrorCode(w, http.StatusForbidden, "self_hosted_no_stripe",
		"Stripe billing is not available in the self-hosted license model; use the admin plan/seat management API")
}
