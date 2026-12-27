package selfhostbilling

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/entitlement"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func ws(id string) uuid.UUID {
	u, err := uuid.Parse(id)
	if err != nil {
		panic(err)
	}
	return u
}

func wsSub(plan string, seats int32, version int32) db.WorkspaceSubscription {
	return db.WorkspaceSubscription{
		WorkspaceID:         uuidToPG(ws("11111111-1111-1111-1111-111111111111")),
		Plan:                plan,
		PurchasedSeats:      seats,
		SubscriptionVersion: version,
	}
}

func TestServiceGate(t *testing.T) {
	ctx := context.Background()
	id := ws("11111111-1111-1111-1111-111111111111")

	t.Run("no subscription row reads as free plan", func(t *testing.T) {
		s := New(newFakeStore())
		got := s.Gate(ctx, id, entitlement.GateMembers)
		if got.Gate.Action != entitlement.ActionEnforce || got.Gate.Limit == nil || *got.Gate.Limit != freeMemberLimit {
			t.Fatalf("members gate = %+v, want enforce(%d)", got.Gate, freeMemberLimit)
		}
		if got.Reason != entitlement.ReasonLocal {
			t.Fatalf("reason = %s, want %s", got.Reason, entitlement.ReasonLocal)
		}
	})

	t.Run("paid plan turns the members gate off", func(t *testing.T) {
		store := newFakeStore()
		store.put(uuidToPG(id), wsSub("pro", 5, 2))
		s := New(store)
		got := s.Gate(ctx, id, entitlement.GateMembers)
		if got.Gate.Action != entitlement.ActionOff {
			t.Fatalf("members gate = %+v, want off", got.Gate)
		}
		if got.SubscriptionVersion != 2 {
			t.Fatalf("subscription version = %d, want 2", got.SubscriptionVersion)
		}
	})

	t.Run("storage read failure fails open", func(t *testing.T) {
		store := newFakeStore()
		store.getErr = errors.New("db down")
		s := New(store)
		got := s.Gate(ctx, id, entitlement.GateMembers)
		if got.Gate.Action != entitlement.ActionOff || got.Reason != entitlement.ReasonUnavailable {
			t.Fatalf("gate on error = %+v, want off/unavailable", got)
		}
	})

	t.Run("refresh reads the same as gate", func(t *testing.T) {
		store := newFakeStore()
		store.put(uuidToPG(id), wsSub("business", 3, 7))
		s := New(store)
		for _, gate := range []entitlement.GateName{
			entitlement.GateMembers, entitlement.GateStorageBytes, entitlement.GateGuestCount, entitlement.GateDashboardHistoryDays,
		} {
			assertSameGateDecision(t, s.Gate(ctx, id, gate), s.RefreshGate(ctx, id, gate))
			assertSameGateDecision(t, s.Gate(ctx, id, gate), s.RefreshGateNow(ctx, id, gate))
		}
	})
}

func assertSameGateDecision(t *testing.T, a, b entitlement.Decision) {
	t.Helper()
	if a.Gate.Action != b.Gate.Action || a.Reason != b.Reason || a.SubscriptionVersion != b.SubscriptionVersion {
		t.Fatalf("decisions diverged: %+v vs %+v", a, b)
	}
	if (a.Gate.Limit == nil) != (b.Gate.Limit == nil) {
		t.Fatalf("limit presence diverged: %+v vs %+v", a, b)
	}
	if a.Gate.Limit != nil && *a.Gate.Limit != *b.Gate.Limit {
		t.Fatalf("limit diverged: %d vs %d", *a.Gate.Limit, *b.Gate.Limit)
	}
}

func TestServiceFeature(t *testing.T) {
	ctx := context.Background()
	id := ws("11111111-1111-1111-1111-111111111111")

	t.Run("free locks private projects", func(t *testing.T) {
		s := New(newFakeStore())
		got := s.Feature(ctx, id, entitlement.FeaturePrivateProjects)
		if got.Action != entitlement.ActionEnforce {
			t.Fatalf("private_projects = %+v, want enforce", got)
		}
	})

	t.Run("pro locks business features but keeps member-sharing and skill access", func(t *testing.T) {
		store := newFakeStore()
		store.put(uuidToPG(id), wsSub("pro", 4, 1))
		s := New(store)
		for _, f := range businessLockedFeatures() {
			if got := s.Feature(ctx, id, f); got.Action != entitlement.ActionEnforce {
				t.Errorf("pro %s = %s, want enforce", f, got.Action)
			}
		}
		for _, f := range []entitlement.FeatureName{
			entitlement.FeatureRuntimeMemberSharing,
			entitlement.FeatureSkillAccessMembers,
		} {
			if got := s.Feature(ctx, id, f); got.Action != entitlement.ActionOff {
				t.Errorf("pro %s = %s, want off", f, got.Action)
			}
		}
	})

	t.Run("business and scale unlock every feature", func(t *testing.T) {
		for _, planName := range []string{"business", "scale"} {
			store := newFakeStore()
			store.put(uuidToPG(id), wsSub(planName, 4, 1))
			s := New(store)
			for _, f := range entitlement.Features() {
				if got := s.Feature(ctx, id, f); got.Action != entitlement.ActionOff {
					t.Errorf("%s %s = %s, want off", planName, f, got.Action)
				}
			}
		}
	})

	t.Run("expired license downgrades features to free", func(t *testing.T) {
		store := newFakeStore()
		sub := wsSub("pro", 4, 1)
		sub.LicenseExpiresAt = pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}
		store.put(uuidToPG(id), sub)
		s := New(store)
		if got := s.Feature(ctx, id, entitlement.FeaturePrivateProjects); got.Action != entitlement.ActionEnforce {
			t.Fatalf("expired private_projects = %+v, want enforce (free)", got)
		}
		if got := s.Gate(ctx, id, entitlement.GateMembers); got.Gate.Action != entitlement.ActionEnforce || got.Gate.Limit == nil || *got.Gate.Limit != freeMemberLimit {
			t.Fatalf("expired members gate = %+v, want enforce(%d)", got.Gate, freeMemberLimit)
		}
	})

	t.Run("storage read failure fails open", func(t *testing.T) {
		store := newFakeStore()
		store.getErr = errors.New("db down")
		s := New(store)
		if got := s.Feature(ctx, id, entitlement.FeatureGuests); got.Action != entitlement.ActionOff || got.Reason != entitlement.ReasonUnavailable {
			t.Fatalf("feature on error = %+v, want off/unavailable", got)
		}
	})
}

func TestRefreshPolicyIsNoop(t *testing.T) {
	// RefreshPolicy must not panic or require state: the local backend keeps no
	// cache, so it is a documented no-op.
	s := New(newFakeStore())
	s.RefreshPolicy(context.Background(), ws("11111111-1111-1111-1111-111111111111"))
}
