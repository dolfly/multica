package selfhostbilling

import (
	"context"

	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/internal/entitlement"
)

// The local backend satisfies every entitlement interface the Cloud client
// does. Gate/Feature read the workspace's subscription row on every call, so
// the policy is always fresh: RefreshGate, RefreshGateNow and RefreshPolicy
// therefore have nothing to invalidate and collapse to the ordinary reads.

var (
	_ entitlement.Provider        = (*Service)(nil)
	_ entitlement.FeatureProvider = (*Service)(nil)
	_ entitlement.Refresher       = (*Service)(nil)
	_ entitlement.FreshRefresher  = (*Service)(nil)
	_ entitlement.PolicyRefresher = (*Service)(nil)
)

func offDecision(reason entitlement.Reason) entitlement.Decision {
	return entitlement.Decision{Gate: entitlement.Gate{Action: entitlement.ActionOff}, Reason: reason}
}

func enforceDecision(limit int) entitlement.Decision {
	return entitlement.Decision{
		Gate:   entitlement.Gate{Action: entitlement.ActionEnforce, Limit: &limit},
		Reason: entitlement.ReasonLocal,
	}
}

// gateDecision derives one gate's effective instruction from a plan. Gates the
// local backend does not enforce (autopilot_runs, app_tool_calls, api_requests)
// are off, which is the historical self-hosted "unlimited" behavior.
func gateDecision(p Plan, name entitlement.GateName) entitlement.Decision {
	switch name {
	case entitlement.GateMembers:
		if p.paid() {
			return offDecision(entitlement.ReasonLocal)
		}
		return enforceDecision(*p.MemberLimit)
	case entitlement.GateGuestCount:
		if p.GuestLimit == nil {
			return offDecision(entitlement.ReasonLocal)
		}
		return enforceDecision(*p.GuestLimit)
	case entitlement.GateStorageBytes:
		if p.StorageBytes == nil {
			return offDecision(entitlement.ReasonLocal)
		}
		return enforceDecision(int(*p.StorageBytes))
	case entitlement.GateDashboardHistoryDays:
		if p.DashboardHistoryDays == nil {
			return offDecision(entitlement.ReasonLocal)
		}
		return enforceDecision(*p.DashboardHistoryDays)
	default:
		return offDecision(entitlement.ReasonLocal)
	}
}

// Gate implements entitlement.Provider. A database read failure fails open
// (ActionOff), matching the Cloud client's outage behavior: enforcement must
// never block a self-hosted workspace on a storage error.
func (s *Service) Gate(ctx context.Context, workspaceID uuid.UUID, name entitlement.GateName) entitlement.Decision {
	sub, ok, err := s.subscription(ctx, workspaceID)
	if err != nil {
		return offDecision(entitlement.ReasonUnavailable)
	}
	d := gateDecision(plan(PlanName(sub.Plan)), name)
	if ok {
		d.SubscriptionVersion = int64(sub.SubscriptionVersion)
	}
	return d
}

// Feature implements entitlement.FeatureProvider. A feature is enforced
// (restricted) exactly when the plan does not include it.
func (s *Service) Feature(ctx context.Context, workspaceID uuid.UUID, name entitlement.FeatureName) entitlement.FeatureDecision {
	sub, ok, err := s.subscription(ctx, workspaceID)
	if err != nil {
		return entitlement.FeatureDecision{Action: entitlement.ActionOff, Reason: entitlement.ReasonUnavailable}
	}
	p := plan(PlanName(sub.Plan))
	decision := entitlement.FeatureDecision{Action: entitlement.ActionOff, Reason: entitlement.ReasonLocal}
	if ok {
		decision.SubscriptionVersion = int64(sub.SubscriptionVersion)
	}
	for _, locked := range p.LockedFeatures {
		if locked == name {
			decision.Action = entitlement.ActionEnforce
			return decision
		}
	}
	return decision
}

// RefreshGate re-reads one gate. Local facts are read fresh on every Gate, so
// it answers exactly like Gate.
func (s *Service) RefreshGate(ctx context.Context, workspaceID uuid.UUID, name entitlement.GateName) entitlement.Decision {
	return s.Gate(ctx, workspaceID, name)
}

// RefreshGateNow behaves like RefreshGate: there is no cache to bypass.
func (s *Service) RefreshGateNow(ctx context.Context, workspaceID uuid.UUID, name entitlement.GateName) entitlement.Decision {
	return s.Gate(ctx, workspaceID, name)
}

// RefreshPolicy is a no-op: the local backend keeps no per-workspace policy
// cache, so a plan change is visible to the next Gate/Feature read.
func (s *Service) RefreshPolicy(context.Context, uuid.UUID) {}
