// Package selfhostbilling is the self-hosted workspace subscription backend
// (DO-755, plan B: admin-managed license, no Stripe).
//
// Multica Cloud keeps commercial inputs — plan names, subscription-state
// mapping, limit values, policy switches — in its own product database and
// serves them through the private entitlement-policy and seat-capacity
// endpoints. A self-hosted deployment has none of that, so this package is the
// local counterpart: an admin sets a workspace's plan and purchased seats, and
// the entitlement provider plus seat-capacity executor derive enforcement from
// those facts.
//
// The plan catalog below is fork-specific: it contains default limit values
// that dolfly's fork can tune without touching Cloud. It deliberately does not
// enforce autopilot_runs, app_tool_calls or api_requests gates — those are
// metered Cloud budgets with no self-hosted equivalent — and reports them off
// (unlimited), matching the pre-existing self-hosted behavior for those paths.
package selfhostbilling

import (
	"github.com/multica-ai/multica/server/internal/entitlement"
)

// PlanName is the self-hosted plan key. It reuses the Cloud plan vocabulary
// (free/pro/business/scale) so the frontend renders a known plan without a
// client release; an unknown value reads as unknown, never as Free.
type PlanName string

const (
	PlanFree     PlanName = "free"
	PlanPro      PlanName = "pro"
	PlanBusiness PlanName = "business"
	PlanScale    PlanName = "scale"
)

// Default limit values. These are fork-specific defaults, not Cloud's values:
// Cloud's per-plan numbers are commercial configuration that lives in Cloud.
const (
	// freeMemberLimit caps members on the free plan. Paid plans are governed
	// by purchased seats instead.
	freeMemberLimit = 3
	// freeGuestLimit forbids guests on the free plan (the guests feature is
	// locked there too).
	freeGuestLimit = 0

	// Storage allowances in bytes.
	freeStorageBytes     int64 = 1 << 30   // 1 GiB
	proStorageBytes      int64 = 50 << 30  // 50 GiB
	businessStorageBytes int64 = 500 << 30 // 500 GiB
	// PlanScale has no storage ceiling.

	// freeDashboardHistoryDays and paidDashboardHistoryDays bound the dashboard
	// history range. The paid value is the product maximum.
	freeDashboardHistoryDays = 30
	paidDashboardHistoryDays = entitlement.MaxDashboardHistoryDays
)

// Plan is the enforcement profile of one self-hosted plan.
type Plan struct {
	Name PlanName
	// MemberLimit caps members (and live pending invitations) on the plan. A
	// nil limit means members are governed by purchased seats instead
	// (SeatGoverned).
	MemberLimit *int
	// GuestLimit caps guests. Nil means guests are unlimited.
	GuestLimit *int
	// StorageBytes caps attachment storage in bytes. Nil means unlimited.
	StorageBytes *int64
	// DashboardHistoryDays caps the dashboard history range in days. Nil means
	// the request maximum applies.
	DashboardHistoryDays *int
	// LockedFeatures lists the paid features the plan does not include.
	LockedFeatures []entitlement.FeatureName
	// SeatGoverned reports whether the plan caps members by purchased seats.
	SeatGoverned bool
}

// allLockedFeatures is every paid feature the local backend understands. The
// free plan locks them all; every paid plan unlocks them all, so "付费 feature
// 锁定" is reproducible per feature.
func allLockedFeatures() []entitlement.FeatureName {
	return entitlement.Features()
}

func intPtr(v int) *int       { return &v }
func int64Ptr(v int64) *int64 { return &v }

// plan returns the enforcement profile for name, falling back to the free plan
// for an empty or unknown name.
func plan(name PlanName) Plan {
	switch name {
	case PlanPro:
		return Plan{
			Name: PlanPro, SeatGoverned: true,
			GuestLimit: nil, StorageBytes: int64Ptr(proStorageBytes),
			DashboardHistoryDays: intPtr(paidDashboardHistoryDays),
		}
	case PlanBusiness:
		return Plan{
			Name: PlanBusiness, SeatGoverned: true,
			GuestLimit: nil, StorageBytes: int64Ptr(businessStorageBytes),
			DashboardHistoryDays: intPtr(paidDashboardHistoryDays),
		}
	case PlanScale:
		return Plan{
			Name: PlanScale, SeatGoverned: true,
			GuestLimit: nil, StorageBytes: nil,
			DashboardHistoryDays: intPtr(paidDashboardHistoryDays),
		}
	default:
		return Plan{
			Name: PlanFree, SeatGoverned: false,
			MemberLimit:          intPtr(freeMemberLimit),
			GuestLimit:           intPtr(freeGuestLimit),
			StorageBytes:         int64Ptr(freeStorageBytes),
			DashboardHistoryDays: intPtr(freeDashboardHistoryDays),
			LockedFeatures:       allLockedFeatures(),
		}
	}
}

// Valid reports whether name is a plan the admin may set.
func (n PlanName) Valid() bool {
	switch n {
	case PlanFree, PlanPro, PlanBusiness, PlanScale:
		return true
	default:
		return false
	}
}

// paid reports whether the plan is seat-governed (its members are capped by
// purchased seats rather than a member limit).
func (p Plan) paid() bool { return p.SeatGoverned }
