package selfhostbilling

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Summary is the local counterpart of the Cloud workspace-subscription
// summary. Field names match the frontend WorkspaceSubscriptionSummary shape
// (packages/core/types/billing.ts) so the billing page renders self-hosted
// subscription state without a client release.
type Summary struct {
	StorageUpgrade    *StorageUpgrade  `json:"storageUpgrade,omitempty"`
	Entitlement       Entitlement      `json:"entitlement"`
	BillingInterval   *string          `json:"billingInterval"`
	HumanMembers      int64            `json:"humanMembers"`
	SeatCapacity      *SeatCapacity    `json:"seatCapacity"`
	CancelAtPeriodEnd bool             `json:"cancelAtPeriodEnd"`
	GraceUntil        *string          `json:"graceUntil"`
	HasStripeCustomer bool             `json:"hasStripeCustomer"`
	AvailableActions  AvailableActions `json:"availableActions"`
	AutopilotAddon    any              `json:"autopilotAddon"`
	Trial             *Trial           `json:"trial"`
	PlanChange        any              `json:"planChange"`
	ScheduledPlan     any              `json:"scheduledPlanChange"`
}

// StorageUpgrade is omitted for the self-hosted license model: there is no
// Stripe checkout to advertise a storage upgrade at. It stays a typed field so
// a future management UI could populate it.
type StorageUpgrade struct {
	Seats         int    `json:"seats"`
	ProBytes      int64  `json:"proBytes"`
	BusinessBytes int64  `json:"businessBytes"`
	ScaleBytes    *int64 `json:"scaleBytes,omitempty"`
	TrialBytes    *int64 `json:"trialBytes"`
}

// Entitlement mirrors WorkspaceSubscriptionEntitlements.
type Entitlement struct {
	WorkspaceID       string              `json:"workspaceId"`
	Plan              string              `json:"plan"`
	Status            string              `json:"status"`
	Seats             int32               `json:"seats"`
	Limits            EntitlementLimitSet `json:"limits"`
	CurrentPeriodEnd  *string             `json:"currentPeriodEnd"`
	SnapshotExpiresAt *string             `json:"snapshotExpiresAt"`
	Version           int32               `json:"version"`
}

// Limit mirrors WorkspaceEntitlementLimit ({mode, limit}).
type Limit struct {
	Mode  string `json:"mode"`
	Limit *int64 `json:"limit"`
}

// EntitlementLimitSet mirrors the limits object of
// WorkspaceSubscriptionEntitlements.
type EntitlementLimitSet struct {
	AutopilotRuns        Limit  `json:"autopilotRuns"`
	StorageBytes         *Limit `json:"storageBytes,omitempty"`
	DashboardHistoryDays *Limit `json:"dashboardHistoryDays,omitempty"`
	AppToolCalls         Limit  `json:"appToolCalls"`
}

// SeatCapacity mirrors WorkspaceSeatCapacity.
type SeatCapacity struct {
	Purchased       int   `json:"purchased"`
	Used            int   `json:"used"`
	Reserved        int   `json:"reserved"`
	Available       int   `json:"available"`
	Overcommitted   bool  `json:"overcommitted"`
	Version         int64 `json:"version"`
	PendingQuantity *int  `json:"pendingQuantity"`
	ActivePurchase  any   `json:"activePurchase"`
}

// AvailableActions mirrors the summary's availableActions. Everything Stripe
// is false; the admin changes the plan through the management API instead.
type AvailableActions struct {
	Checkout                  bool `json:"checkout"`
	Portal                    bool `json:"portal"`
	PurchaseSeats             bool `json:"purchaseSeats"`
	ChangePlan                bool `json:"changePlan"`
	CheckPlanChange           bool `json:"checkPlanChange"`
	CancelScheduledPlanChange bool `json:"cancelScheduledPlanChange"`
	PurchaseAutopilotRuns     bool `json:"purchaseAutopilotRuns"`
	StartTrial                bool `json:"startTrial"`
}

// Trial mirrors WorkspaceTrial.
type Trial struct {
	Plan      string `json:"plan"`
	State     string `json:"state"`
	StartedAt string `json:"startedAt"`
	EndsAt    string `json:"endsAt"`
}

func unlimited() Limit { return Limit{Mode: "unlimited"} }
func limited(v int64) Limit {
	return Limit{Mode: "limited", Limit: &v}
}

// Summary builds the local subscription summary for one workspace. It is
// member-readable, like the Cloud endpoint it replaces.
func (s *Service) Summary(ctx context.Context, workspaceID uuid.UUID) (Summary, error) {
	sub, ok, err := s.subscription(ctx, workspaceID)
	if err != nil {
		return Summary{}, err
	}
	slots, err := s.queries.CountWorkspaceMemberSlots(ctx, uuidToPG(workspaceID))
	if err != nil {
		return Summary{}, err
	}

	p := plan(PlanName(sub.Plan))
	seats := int32(0)
	version := int32(0)
	if ok {
		seats = sub.PurchasedSeats
		version = sub.SubscriptionVersion
	}

	// trialActive reports the informational trial window; enforcement follows
	// Plan, but the summary reports the trial state the frontend renders.
	trialActive := ok && sub.TrialEndsAt.Valid && sub.TrialEndsAt.Time.After(s.now())
	status := "inactive"
	if trialActive {
		status = "trialing"
	} else if p.paid() {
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
				AutopilotRuns: unlimited(),
				AppToolCalls:  unlimited(),
			},
			Version: version,
		},
		HumanMembers:      slots.Members,
		CancelAtPeriodEnd: sub.CancelAtPeriodEnd,
		AvailableActions:  AvailableActions{},
	}

	if p.StorageBytes != nil {
		v := *p.StorageBytes
		summary.Entitlement.Limits.StorageBytes = &Limit{Mode: "limited", Limit: &v}
	} else {
		summary.Entitlement.Limits.StorageBytes = &Limit{Mode: "unlimited"}
	}
	if p.DashboardHistoryDays != nil {
		v := int64(*p.DashboardHistoryDays)
		summary.Entitlement.Limits.DashboardHistoryDays = &Limit{Mode: "limited", Limit: &v}
	} else {
		summary.Entitlement.Limits.DashboardHistoryDays = &Limit{Mode: "unlimited"}
	}

	if p.paid() && ok {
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
