package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/internal/selfhostbilling"
)

// Self-hosted workspace subscriptions (DO-755 → DO-757 license mode). When no
// MULTICA_CLOUD_URL is configured and billing_workspace_subscriptions is on,
// the summary and the admin license application are served from the local
// license store; Stripe checkout/prices/portal stay unavailable.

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

// selfHostedSubscriptionUpdateRequest carries the admin-applied license string.
// The direct plan/seats input was replaced by license mode (DO-757): the server
// decrypts the license with MULTICA_LICENSE_TOKEN and records its facts.
type selfHostedSubscriptionUpdateRequest struct {
	License string `json:"license"`
}

// SetSelfHostedWorkspaceSubscription decrypts and records the admin-applied
// license and answers with the refreshed summary. Owner/admin only.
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
	if in.License == "" {
		writeError(w, http.StatusBadRequest, "license is required")
		return
	}
	if _, err := h.SelfHostedSubscriptions.ApplyLicense(r.Context(), wsUUID, in.License); err != nil {
		var msg string
		switch {
		case errors.Is(err, selfhostbilling.ErrLicenseNotConfigured):
			writeErrorCode(w, http.StatusBadRequest, "license_mode_not_configured",
				"license mode is not configured")
			return
		case errors.Is(err, selfhostbilling.ErrInvalidLicense):
			msg = "invalid license"
		case errors.Is(err, selfhostbilling.ErrLicenseExpired):
			msg = "license expired"
		case errors.Is(err, selfhostbilling.ErrLicenseWrongWorkspace):
			msg = "license is bound to another workspace"
		case errors.Is(err, selfhostbilling.ErrUnknownPlan):
			msg = "plan must be free, pro, business, or scale"
		case errors.Is(err, selfhostbilling.ErrPaidPlanRequiresSeats):
			msg = "a paid plan requires at least one purchased seat"
		case errors.Is(err, selfhostbilling.ErrNegativeSeats):
			msg = "purchased seats cannot be negative"
		default:
			writeError(w, http.StatusInternalServerError, "failed to apply license")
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
		"Stripe billing is not available in the self-hosted license model; use the admin license API")
}
