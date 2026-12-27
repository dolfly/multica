package selfhostbilling

import (
	"testing"

	"github.com/multica-ai/multica/server/internal/entitlement"
)

func TestPlanCatalog(t *testing.T) {
	t.Run("free plan governs members by limit and locks every feature", func(t *testing.T) {
		p := plan(PlanFree)
		if p.SeatGoverned {
			t.Fatal("free plan must not be seat-governed")
		}
		if p.MemberLimit == nil || *p.MemberLimit != freeMemberLimit {
			t.Fatalf("free member limit = %v, want %d", p.MemberLimit, freeMemberLimit)
		}
		if p.GuestLimit == nil || *p.GuestLimit != freeGuestLimit {
			t.Fatalf("free guest limit = %v, want %d", p.GuestLimit, freeGuestLimit)
		}
		if p.StorageBytes == nil || *p.StorageBytes != freeStorageBytes {
			t.Fatalf("free storage = %v, want %d", p.StorageBytes, freeStorageBytes)
		}
		if p.PerSeatStorage {
			t.Fatal("free storage must be a flat allowance, not per-seat")
		}
		if got := len(p.LockedFeatures); got != len(entitlement.Features()) {
			t.Fatalf("free locks %d features, want all %d", got, len(entitlement.Features()))
		}
	})

	t.Run("pro governs members by seats, per-seat storage, and locks business features", func(t *testing.T) {
		p := plan(PlanPro)
		if !p.SeatGoverned {
			t.Fatal("pro must be seat-governed")
		}
		if p.MemberLimit != nil {
			t.Fatalf("pro member limit = %v, want nil", p.MemberLimit)
		}
		if !p.PerSeatStorage || p.StorageBytes == nil || *p.StorageBytes != proStorageBytesPerSeat {
			t.Fatalf("pro storage = %v (per-seat=%v), want %d per seat", p.StorageBytes, p.PerSeatStorage, proStorageBytesPerSeat)
		}
		if p.DashboardHistoryDays == nil || *p.DashboardHistoryDays != proDashboardHistoryDays {
			t.Fatalf("pro dashboard days = %v, want %d", p.DashboardHistoryDays, proDashboardHistoryDays)
		}
		if got := len(p.LockedFeatures); got != len(businessLockedFeatures()) {
			t.Fatalf("pro locks %d features, want %d", got, len(businessLockedFeatures()))
		}
		for _, locked := range businessLockedFeatures() {
			if !containsFeature(p.LockedFeatures, locked) {
				t.Errorf("pro must lock %s", locked)
			}
		}
	})

	t.Run("business governs members by seats, caps guests, and locks nothing", func(t *testing.T) {
		p := plan(PlanBusiness)
		if !p.SeatGoverned {
			t.Fatal("business must be seat-governed")
		}
		if p.MemberLimit != nil {
			t.Fatalf("business member limit = %v, want nil", p.MemberLimit)
		}
		if p.GuestLimit == nil || *p.GuestLimit != businessGuestLimit {
			t.Fatalf("business guest limit = %v, want %d", p.GuestLimit, businessGuestLimit)
		}
		if !p.PerSeatStorage || p.StorageBytes == nil || *p.StorageBytes != businessStorageBytesPerSeat {
			t.Fatalf("business storage = %v (per-seat=%v), want %d per seat", p.StorageBytes, p.PerSeatStorage, businessStorageBytesPerSeat)
		}
		if p.DashboardHistoryDays == nil || *p.DashboardHistoryDays != paidDashboardHistoryDays {
			t.Fatalf("business dashboard days = %v, want %d", p.DashboardHistoryDays, paidDashboardHistoryDays)
		}
		if len(p.LockedFeatures) != 0 {
			t.Fatalf("business locks %v, want none", p.LockedFeatures)
		}
	})

	t.Run("scale is flat-rate with unlimited members and storage", func(t *testing.T) {
		p := plan(PlanScale)
		if p.SeatGoverned {
			t.Fatal("scale must not be seat-governed")
		}
		if p.MemberLimit != nil {
			t.Fatalf("scale member limit = %v, want nil", p.MemberLimit)
		}
		if p.GuestLimit != nil {
			t.Fatalf("scale guest limit = %v, want nil", p.GuestLimit)
		}
		if p.StorageBytes != nil {
			t.Fatal("scale storage must be unlimited")
		}
		if p.DashboardHistoryDays == nil || *p.DashboardHistoryDays != paidDashboardHistoryDays {
			t.Fatalf("scale dashboard days = %v, want %d", p.DashboardHistoryDays, paidDashboardHistoryDays)
		}
		if len(p.LockedFeatures) != 0 {
			t.Fatalf("scale locks %v, want none", p.LockedFeatures)
		}
	})

	t.Run("unknown plan falls back to free", func(t *testing.T) {
		if p := plan("enterprise"); p.Name != PlanFree {
			t.Fatalf("unknown plan resolved to %s, want free", p.Name)
		}
	})
}

func TestPlanNameValid(t *testing.T) {
	for _, name := range []PlanName{PlanFree, PlanPro, PlanBusiness, PlanScale} {
		if !name.Valid() {
			t.Errorf("%s must be valid", name)
		}
	}
	if PlanName("enterprise").Valid() {
		t.Fatal("unknown plan must be invalid")
	}
}

func TestGateDecision(t *testing.T) {
	tests := []struct {
		name   string
		p      Plan
		seats  int32
		gate   entitlement.GateName
		action entitlement.Action
		limit  *int
	}{
		{"free members enforced", plan(PlanFree), 0, entitlement.GateMembers, entitlement.ActionEnforce, intPtr(freeMemberLimit)},
		{"pro members off", plan(PlanPro), 5, entitlement.GateMembers, entitlement.ActionOff, nil},
		{"scale members off", plan(PlanScale), 0, entitlement.GateMembers, entitlement.ActionOff, nil},
		{"free storage enforced flat", plan(PlanFree), 0, entitlement.GateStorageBytes, entitlement.ActionEnforce, intPtr(int(freeStorageBytes))},
		{"pro storage per seat", plan(PlanPro), 5, entitlement.GateStorageBytes, entitlement.ActionEnforce, intPtr(int(5 * proStorageBytesPerSeat))},
		{"business storage per seat", plan(PlanBusiness), 2, entitlement.GateStorageBytes, entitlement.ActionEnforce, intPtr(int(2 * businessStorageBytesPerSeat))},
		{"scale storage off", plan(PlanScale), 0, entitlement.GateStorageBytes, entitlement.ActionOff, nil},
		{"free guests enforced at zero", plan(PlanFree), 0, entitlement.GateGuestCount, entitlement.ActionEnforce, intPtr(freeGuestLimit)},
		{"pro guests off", plan(PlanPro), 1, entitlement.GateGuestCount, entitlement.ActionOff, nil},
		{"business guests capped", plan(PlanBusiness), 1, entitlement.GateGuestCount, entitlement.ActionEnforce, intPtr(businessGuestLimit)},
		{"free dashboard limited", plan(PlanFree), 0, entitlement.GateDashboardHistoryDays, entitlement.ActionEnforce, intPtr(freeDashboardHistoryDays)},
		{"pro dashboard limited to 90", plan(PlanPro), 1, entitlement.GateDashboardHistoryDays, entitlement.ActionEnforce, intPtr(proDashboardHistoryDays)},
		{"business dashboard limited to max", plan(PlanBusiness), 1, entitlement.GateDashboardHistoryDays, entitlement.ActionEnforce, intPtr(paidDashboardHistoryDays)},
		{"autopilot runs never enforced", plan(PlanFree), 0, entitlement.GateAutopilotRuns, entitlement.ActionOff, nil},
		{"autopilot runs never enforced on paid", plan(PlanScale), 0, entitlement.GateAutopilotRuns, entitlement.ActionOff, nil},
		{"api requests never enforced", plan(PlanFree), 0, entitlement.GateAPIRequests, entitlement.ActionOff, nil},
		{"app tool calls never enforced", plan(PlanPro), 1, entitlement.GateAppToolCalls, entitlement.ActionOff, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := gateDecision(tc.p, tc.seats, tc.gate)
			if got.Gate.Action != tc.action {
				t.Fatalf("action = %s, want %s", got.Gate.Action, tc.action)
			}
			if tc.limit == nil {
				if got.Gate.Limit != nil {
					t.Fatalf("limit = %v, want nil", got.Gate.Limit)
				}
				return
			}
			if got.Gate.Limit == nil || *got.Gate.Limit != *tc.limit {
				t.Fatalf("limit = %v, want %d", got.Gate.Limit, *tc.limit)
			}
		})
	}
}

func containsFeature(list []entitlement.FeatureName, name entitlement.FeatureName) bool {
	for _, f := range list {
		if f == name {
			return true
		}
	}
	return false
}
