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
		if got := len(p.LockedFeatures); got != len(entitlement.Features()) {
			t.Fatalf("free locks %d features, want all %d", got, len(entitlement.Features()))
		}
	})

	t.Run("paid plans govern members by seats and lock nothing", func(t *testing.T) {
		for _, name := range []PlanName{PlanPro, PlanBusiness, PlanScale} {
			p := plan(name)
			if !p.SeatGoverned {
				t.Errorf("%s must be seat-governed", name)
			}
			if p.MemberLimit != nil {
				t.Errorf("%s member limit = %v, want nil", name, p.MemberLimit)
			}
			if len(p.LockedFeatures) != 0 {
				t.Errorf("%s locks %v, want none", name, p.LockedFeatures)
			}
		}
	})

	t.Run("scale has unlimited storage", func(t *testing.T) {
		if plan(PlanScale).StorageBytes != nil {
			t.Fatal("scale storage must be unlimited")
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
		gate   entitlement.GateName
		action entitlement.Action
		limit  *int
	}{
		{"free members enforced", plan(PlanFree), entitlement.GateMembers, entitlement.ActionEnforce, intPtr(freeMemberLimit)},
		{"paid members off", plan(PlanPro), entitlement.GateMembers, entitlement.ActionOff, nil},
		{"free storage enforced", plan(PlanFree), entitlement.GateStorageBytes, entitlement.ActionEnforce, intPtr(int(freeStorageBytes))},
		{"scale storage off", plan(PlanScale), entitlement.GateStorageBytes, entitlement.ActionOff, nil},
		{"free guests enforced at zero", plan(PlanFree), entitlement.GateGuestCount, entitlement.ActionEnforce, intPtr(freeGuestLimit)},
		{"paid guests off", plan(PlanBusiness), entitlement.GateGuestCount, entitlement.ActionOff, nil},
		{"free dashboard limited", plan(PlanFree), entitlement.GateDashboardHistoryDays, entitlement.ActionEnforce, intPtr(freeDashboardHistoryDays)},
		{"paid dashboard limited to max", plan(PlanPro), entitlement.GateDashboardHistoryDays, entitlement.ActionEnforce, intPtr(paidDashboardHistoryDays)},
		{"autopilot runs never enforced", plan(PlanFree), entitlement.GateAutopilotRuns, entitlement.ActionOff, nil},
		{"autopilot runs never enforced on paid", plan(PlanScale), entitlement.GateAutopilotRuns, entitlement.ActionOff, nil},
		{"api requests never enforced", plan(PlanFree), entitlement.GateAPIRequests, entitlement.ActionOff, nil},
		{"app tool calls never enforced", plan(PlanPro), entitlement.GateAppToolCalls, entitlement.ActionOff, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := gateDecision(tc.p, tc.gate)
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
