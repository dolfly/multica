package selfhostbilling

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Summary is the local counterpart of the Cloud workspace-subscription
// summary. Field names match the frontend wire contract
// WorkspaceSubscriptionSummarySchema (packages/core/api/schemas.ts), which
// uses snake_case on the wire (Cloud's on-the-wire shape) and only maps to the
// camelCase internal types in its transform step.
type Summary struct {
	StorageUpgrade    *StorageUpgrade  `json:"storage_upgrade,omitempty"`
	Entitlement       Entitlement      `json:"entitlement"`
	BillingInterval   *string          `json:"billing_interval"`
	HumanMembers      int64            `json:"human_members"`
	SeatCapacity      *SeatCapacity    `json:"seat_capacity"`
	CancelAtPeriodEnd bool             `json:"cancel_at_period_end"`
	GraceUntil        *string          `json:"grace_until"`
	HasStripeCustomer bool             `json:"has_stripe_customer"`
	AvailableActions  AvailableActions `json:"available_actions"`
	AutopilotAddon    any              `json:"autopilot_addon"`
	Trial             *Trial           `json:"trial"`
	PlanChange        any              `json:"plan_change"`
	ScheduledPlan     any              `json:"scheduled_plan_change"`
	// License carries the applied license's identity, expiry and note, so the
	// admin can see which license is active and when it expires. Omitted when
	// no license has been applied (legacy direct-plan rows, or never set).
	License *LicenseInfo `json:"license,omitempty"`
}

// LicenseInfo is the admin-facing view of an applied license.
type LicenseInfo struct {
	ID        string  `json:"id"`
	ExpiresAt *string `json:"expires_at,omitempty"`
	Note      string  `json:"note,omitempty"`
}

// StorageUpgrade is omitted for the self-hosted license model: there is no
// Stripe checkout to advertise a storage upgrade at. It stays a typed field so
// a future management UI could populate it.
type StorageUpgrade struct {
	Seats         int    `json:"seats"`
	ProBytes      int64  `json:"pro_bytes"`
	BusinessBytes int64  `json:"business_bytes"`
	ScaleBytes    *int64 `json:"scale_bytes,omitempty"`
	TrialBytes    *int64 `json:"trial_bytes"`
}

// Entitlement mirrors WorkspaceSubscriptionEntitlements on the wire.
type Entitlement struct {
	WorkspaceID       string              `json:"workspace_id"`
	Plan              string              `json:"plan"`
	Status            string              `json:"status"`
	Seats             int32               `json:"seats"`
	Limits            EntitlementLimitSet `json:"limits"`
	CurrentPeriodEnd  *string             `json:"current_period_end"`
	SnapshotExpiresAt *string             `json:"snapshot_expires_at"`
	Version           int32               `json:"version"`
}

// Limit mirrors WorkspaceEntitlementLimit ({mode, limit}). limit is omitted in
// the unlimited branch so the schema's discriminated union sees only mode.
type Limit struct {
	Mode  string `json:"mode"`
	Limit *int64 `json:"limit,omitempty"`
}

// EntitlementLimitSet mirrors the limits object of
// WorkspaceSubscriptionEntitlements on the wire.
type EntitlementLimitSet struct {
	AutopilotRuns        Limit  `json:"autopilot_runs"`
	StorageBytes         *Limit `json:"storage_bytes,omitempty"`
	DashboardHistoryDays *Limit `json:"dashboard_history_days,omitempty"`
	AppToolCalls         Limit  `json:"app_tool_calls"`
}

// SeatCapacity mirrors WorkspaceSeatCapacity on the wire. active_purchase is
// omitted (not null): the schema marks it optional rather than nullable.
type SeatCapacity struct {
	Purchased       int   `json:"purchased"`
	Used            int   `json:"used"`
	Reserved        int   `json:"reserved"`
	Available       int   `json:"available"`
	Overcommitted   bool  `json:"overcommitted"`
	Version         int64 `json:"version"`
	PendingQuantity *int  `json:"pending_quantity"`
	ActivePurchase  any   `json:"active_purchase,omitempty"`
}

// AvailableActions mirrors the summary's available_actions. Everything Stripe
// is false; the admin applies a license instead.
type AvailableActions struct {
	Checkout                  bool `json:"checkout"`
	Portal                    bool `json:"portal"`
	PurchaseSeats             bool `json:"purchase_seats"`
	ChangePlan                bool `json:"change_plan"`
	CheckPlanChange           bool `json:"check_plan_change"`
	CancelScheduledPlanChange bool `json:"cancel_scheduled_plan_change"`
	PurchaseAutopilotRuns     bool `json:"purchase_autopilot_runs"`
	StartTrial                bool `json:"start_trial"`
}

// Trial mirrors WorkspaceTrial on the wire.
type Trial struct {
	Plan      string `json:"plan"`
	State     string `json:"state"`
	StartedAt string `json:"started_at"`
	EndsAt    string `json:"ends_at"`
}

func unlimited() Limit { return Limit{Mode: "unlimited"} }
func limited(v int64) Limit {
	return Limit{Mode: "limited", Limit: &v}
}

// storageLimit resolves the effective storage allowance for a plan and its
// purchased seats (per-seat for Pro/Business).
func storageLimit(p Plan, seats int32) *Limit {
	if p.StorageBytes == nil {
		return &Limit{Mode: "unlimited"}
	}
	v := *p.StorageBytes
	if p.PerSeatStorage {
		v = int64(seats) * v
	}
	return &Limit{Mode: "limited", Limit: &v}
}

// meteredLimit resolves the effective monthly metered budget (app tool calls,
// autopilot runs) for a plan and its purchased seats. Nil per-seat budget (Free
// locks the feature, Scale has no local quota) reads as unlimited.
func meteredLimit(perSeat *int, seats int32) Limit {
	if perSeat == nil {
		return unlimited()
	}
	return limited(int64(seats) * int64(*perSeat))
}

// Summary builds the local subscription summary for one workspace. It is
// member-readable, like the Cloud endpoint it replaces.
func (s *Service) Summary(ctx context.Context, workspaceID uuid.UUID) (Summary, error) {
	e, err := s.effectiveSubscription(ctx, workspaceID)
	if err != nil {
		return Summary{}, err
	}
	sub, ok, err := s.subscription(ctx, workspaceID)
	if err != nil {
		return Summary{}, err
	}
	slots, err := s.queries.CountWorkspaceMemberSlots(ctx, uuidToPG(workspaceID))
	if err != nil {
		return Summary{}, err
	}

	p := e.plan
	seats := e.seats
	version := e.version

	// trialActive reports the legacy informational trial window; the license
	// path clears it, but rows written before license mode may still carry one.
	trialActive := ok && sub.TrialEndsAt.Valid && sub.TrialEndsAt.Time.After(s.now())
	status := "inactive"
	switch {
	case trialActive:
		status = "trialing"
	case e.expired:
		status = "expired"
	case p.paid():
		status = "active"
	}
	if sub.CancelAtPeriodEnd {
		status = "canceled"
	}

	summary := Summary{
		Entitlement: Entitlement{
			WorkspaceID: workspaceID.String(),
			Plan:        string(p.Name),
			Status:      status,
			Seats:       seats,
			Limits: EntitlementLimitSet{
				AutopilotRuns: meteredLimit(p.AutopilotRunsPerSeat, seats),
				AppToolCalls:  meteredLimit(p.AppToolCallsPerSeat, seats),
			},
			Version: version,
		},
		HumanMembers:      slots.Members,
		CancelAtPeriodEnd: sub.CancelAtPeriodEnd,
		AvailableActions:  AvailableActions{},
	}

	summary.Entitlement.Limits.StorageBytes = storageLimit(p, seats)
	if p.DashboardHistoryDays != nil {
		v := int64(*p.DashboardHistoryDays)
		summary.Entitlement.Limits.DashboardHistoryDays = &Limit{Mode: "limited", Limit: &v}
	} else {
		summary.Entitlement.Limits.DashboardHistoryDays = &Limit{Mode: "unlimited"}
	}

	if p.SeatGoverned && ok {
		used := int(slots.Members)
		reserved := int(slots.PendingInvitations)
		purchased := int(seats)
		available := purchased - used - reserved
		if available < 0 {
			available = 0
		}
		summary.SeatCapacity = &SeatCapacity{
			Purchased:     purchased,
			Used:          used,
			Reserved:      reserved,
			Available:     available,
			Overcommitted: used+reserved > purchased,
			Version:       int64(version),
		}
	}

	if ok && sub.LicenseID.Valid {
		info := &LicenseInfo{ID: sub.LicenseID.String}
		if sub.LicenseExpiresAt.Valid {
			v := sub.LicenseExpiresAt.Time.UTC().Format(time.RFC3339)
			info.ExpiresAt = &v
		}
		if sub.LicenseNote.Valid {
			info.Note = sub.LicenseNote.String
		}
		summary.License = info
	}

	if ok && sub.TrialEndsAt.Valid {
		trial := &Trial{
			Plan:   string(sub.Plan),
			State:  "expired",
			EndsAt: sub.TrialEndsAt.Time.UTC().Format(time.RFC3339),
		}
		if sub.TrialStartedAt.Valid {
			trial.StartedAt = sub.TrialStartedAt.Time.UTC().Format(time.RFC3339)
		}
		if trialActive {
			trial.State = "active"
		}
		summary.Trial = trial
	}

	return summary, nil
}
