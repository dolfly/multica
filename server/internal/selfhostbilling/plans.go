// Package selfhostbilling is the self-hosted workspace subscription backend
// (DO-755 plan B → DO-757 license mode).
//
// Multica Cloud keeps commercial inputs — plan names, subscription-state
// mapping, limit values, policy switches — in its own product database and
// serves them through the private entitlement-policy and seat-capacity
// endpoints. A self-hosted deployment has none of that, so this package is the
// local counterpart: an admin applies a signed license (decrypted by the
// handler) that sets a workspace's plan and purchased seats, and the
// entitlement provider plus seat-capacity executor derive enforcement from
// those facts.
//
// The plan catalog below is fork-specific and aligned to the official plan
// copy (DO-757). It deliberately does not enforce autopilot_runs,
// app_tool_calls or api_requests gates — those are metered Cloud budgets with
// no self-hosted equivalent — and reports them off (unlimited), matching the
// pre-existing self-hosted behavior for those paths.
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

// Default limit values, aligned to the official plan copy (DO-757). They are
// fork-specific defaults, not Cloud's values: Cloud's per-plan numbers are
// commercial configuration that lives in Cloud.
const (
	// freeMemberLimit caps members on the free plan. Pro and Business are
	// governed by purchased seats; Scale is flat-rate with unlimited members.
	freeMemberLimit = 3
	// freeGuestLimit forbids guests on the free plan (the guests feature is
	// locked there too). Business allows up to businessGuestLimit free guests.
	freeGuestLimit     = 0
	businessGuestLimit = 50

	// Storage allowances in bytes. Pro and Business are per purchased seat;
	// Free is a flat workspace allowance; Scale has no storage ceiling.
	freeStorageBytes            int64 = 1 << 30   // 1 GiB
	proStorageBytesPerSeat      int64 = 10 << 30  // 10 GiB per seat
	businessStorageBytesPerSeat int64 = 100 << 30 // 100 GiB per seat

	// Dashboard history range in days.
	freeDashboardHistoryDays = 30
	proDashboardHistoryDays  = 90
	paidDashboardHistoryDays = entitlement.MaxDashboardHistoryDays // 365

	// Monthly metered budgets per purchased seat (natural month, DO-757). Free
	// locks the features and Scale has no local quota source, so both are off.
	proAppToolCallsPerSeat       = 500
	businessAppToolCallsPerSeat  = 1500
	proAutopilotRunsPerSeat      = 1000
	businessAutopilotRunsPerSeat = 3000
)

// Plan is the enforcement profile of one self-hosted plan.
type Plan struct {
	Name PlanName
	// MemberLimit caps members (and live pending invitations) on the plan. A
	// nil limit means members are either governed by purchased seats
	// (SeatGoverned) or unlimited (Scale).
	MemberLimit *int
	// GuestLimit caps guests. Nil means guests are unlimited.
	GuestLimit *int
	// StorageBytes caps attachment storage in bytes. When PerSeatStorage is
	// true it is a per-seat allowance (effective limit = seats × StorageBytes);
	// otherwise it is a flat workspace allowance. Nil means unlimited.
	StorageBytes *int64
	// PerSeatStorage reports whether StorageBytes multiplies by purchased seats.
	PerSeatStorage bool
	// DashboardHistoryDays caps the dashboard history range in days. Nil means
	// the request maximum applies.
	DashboardHistoryDays *int
	// AppToolCallsPerSeat is the monthly app-tool-call budget per purchased
	// seat. Nil means the gate is off (Free locks the feature; Scale has no
	// local quota source).
	AppToolCallsPerSeat *int
	// AutopilotRunsPerSeat is the monthly autopilot-run budget per purchased
	// seat. Nil means the gate is off.
	AutopilotRunsPerSeat *int
	// LockedFeatures lists the paid features the plan does not include.
	LockedFeatures []entitlement.FeatureName
	// SeatGoverned reports whether the plan caps members by purchased seats.
	// Pro and Business are seat-governed; Scale is flat-rate (unlimited).
	SeatGoverned bool
}

// allLockedFeatures is every paid feature the local backend understands. The
// free plan locks them all.
func allLockedFeatures() []entitlement.FeatureName {
	return entitlement.Features()
}

// businessLockedFeatures are the Business-tier paid features that Pro locks.
// runtime_member_sharing and skill_access_members are left unlocked on Pro:
// their tier is not stated in the official copy, so the historical self-hosted
// behavior (unlocked on every paid plan) is preserved rather than rolling a
// paid feature back without evidence (DO-757).
func businessLockedFeatures() []entitlement.FeatureName {
	return []entitlement.FeatureName{
		entitlement.FeaturePrivateProjects,
		entitlement.FeatureGuests,
		entitlement.FeatureAgentInvocationMembers,
		entitlement.FeatureTeamAppAccounts,
		entitlement.FeatureSecretScanning,
	}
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
			GuestLimit: nil, StorageBytes: int64Ptr(proStorageBytesPerSeat), PerSeatStorage: true,
			DashboardHistoryDays: intPtr(proDashboardHistoryDays),
			AppToolCallsPerSeat:  intPtr(proAppToolCallsPerSeat),
			AutopilotRunsPerSeat: intPtr(proAutopilotRunsPerSeat),
			LockedFeatures:       businessLockedFeatures(),
		}
	case PlanBusiness:
		return Plan{
			Name: PlanBusiness, SeatGoverned: true,
			GuestLimit:   intPtr(businessGuestLimit),
			StorageBytes: int64Ptr(businessStorageBytesPerSeat), PerSeatStorage: true,
			DashboardHistoryDays: intPtr(paidDashboardHistoryDays),
			AppToolCallsPerSeat:  intPtr(businessAppToolCallsPerSeat),
			AutopilotRunsPerSeat: intPtr(businessAutopilotRunsPerSeat),
		}
	case PlanScale:
		return Plan{
			Name: PlanScale, SeatGoverned: false,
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

// Valid reports whether name is a plan a license may set.
func (n PlanName) Valid() bool {
	switch n {
	case PlanFree, PlanPro, PlanBusiness, PlanScale:
		return true
	default:
		return false
	}
}

// paid reports whether the plan is a paid plan (anything but Free). Scale is
// paid but not seat-governed.
func (p Plan) paid() bool { return p.Name != PlanFree }
