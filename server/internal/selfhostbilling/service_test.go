package selfhostbilling

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestSetPlanValidation(t *testing.T) {
	ctx := context.Background()
	id := ws("44444444-4444-4444-4444-444444444444")

	t.Run("unknown plan", func(t *testing.T) {
		_, err := New(newFakeStore()).SetPlan(ctx, id, SetPlanParams{Plan: "enterprise", Seats: 1})
		if !errors.Is(err, ErrUnknownPlan) {
			t.Fatalf("err = %v, want ErrUnknownPlan", err)
		}
	})

	t.Run("paid plan requires seats", func(t *testing.T) {
		_, err := New(newFakeStore()).SetPlan(ctx, id, SetPlanParams{Plan: PlanPro, Seats: 0})
		if !errors.Is(err, ErrPaidPlanRequiresSeats) {
			t.Fatalf("err = %v, want ErrPaidPlanRequiresSeats", err)
		}
	})

	t.Run("negative seats", func(t *testing.T) {
		_, err := New(newFakeStore()).SetPlan(ctx, id, SetPlanParams{Plan: PlanPro, Seats: -1})
		if !errors.Is(err, ErrNegativeSeats) {
			t.Fatalf("err = %v, want ErrNegativeSeats", err)
		}
	})

	t.Run("trial ending in the past", func(t *testing.T) {
		past := time.Now().Add(-time.Hour)
		_, err := New(newFakeStore()).SetPlan(ctx, id, SetPlanParams{Plan: PlanPro, Seats: 1, TrialEndsAt: &past})
		if !errors.Is(err, ErrTrialEndsInPast) {
			t.Fatalf("err = %v, want ErrTrialEndsInPast", err)
		}
	})

	t.Run("free plan forces seats to zero", func(t *testing.T) {
		store := newFakeStore()
		sub, err := New(store).SetPlan(ctx, id, SetPlanParams{Plan: PlanFree, Seats: 9})
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if sub.PurchasedSeats != 0 {
			t.Fatalf("free seats = %d, want 0", sub.PurchasedSeats)
		}
	})

	t.Run("version bumps across writes", func(t *testing.T) {
		store := newFakeStore()
		s := New(store)
		first, err := s.SetPlan(ctx, id, SetPlanParams{Plan: PlanPro, Seats: 2})
		if err != nil {
			t.Fatal(err)
		}
		second, err := s.SetPlan(ctx, id, SetPlanParams{Plan: PlanPro, Seats: 5})
		if err != nil {
			t.Fatal(err)
		}
		if first.SubscriptionVersion != 1 || second.SubscriptionVersion != 2 {
			t.Fatalf("versions = %d then %d, want 1 then 2", first.SubscriptionVersion, second.SubscriptionVersion)
		}
	})
}

func TestSummary(t *testing.T) {
	ctx := context.Background()
	id := ws("44444444-4444-4444-4444-444444444444")

	t.Run("free plan with no row", func(t *testing.T) {
		store := newFakeStore()
		store.putSlots(uuidToPG(id), 2, 1, 0)
		got, err := New(store).Summary(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Entitlement.Plan != "free" || got.Entitlement.Status != "inactive" {
			t.Fatalf("entitlement = %+v, want free/inactive", got.Entitlement)
		}
		if got.HumanMembers != 2 {
			t.Fatalf("humanMembers = %d, want 2", got.HumanMembers)
		}
		if got.SeatCapacity != nil {
			t.Fatalf("free seat capacity = %+v, want nil", got.SeatCapacity)
		}
		if got.Entitlement.Limits.StorageBytes == nil || got.Entitlement.Limits.StorageBytes.Mode != "limited" {
			t.Fatalf("free storage limit = %+v, want limited", got.Entitlement.Limits.StorageBytes)
		}
	})

	t.Run("paid plan reports seat capacity", func(t *testing.T) {
		store := newFakeStore()
		store.put(uuidToPG(id), wsSub("pro", 3, 4))
		store.putSlots(uuidToPG(id), 2, 1, 0)
		got, err := New(store).Summary(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Entitlement.Plan != "pro" || got.Entitlement.Status != "active" {
			t.Fatalf("entitlement = %+v, want pro/active", got.Entitlement)
		}
		if got.SeatCapacity == nil {
			t.Fatal("paid plan must report seat capacity")
		}
		if got.SeatCapacity.Purchased != 3 || got.SeatCapacity.Used != 2 || got.SeatCapacity.Reserved != 1 || got.SeatCapacity.Available != 0 {
			t.Fatalf("seat capacity = %+v, want purchased=3 used=2 reserved=1 available=0", got.SeatCapacity)
		}
		if got.SeatCapacity.Overcommitted {
			t.Fatal("workspace at exact capacity must not be overcommitted")
		}
	})

	t.Run("cancel_at_period_end reports canceled", func(t *testing.T) {
		store := newFakeStore()
		sub := wsSub("business", 2, 1)
		sub.CancelAtPeriodEnd = true
		store.put(uuidToPG(id), sub)
		got, err := New(store).Summary(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Entitlement.Status != "canceled" || !got.CancelAtPeriodEnd {
			t.Fatalf("status/cancel = %s/%v, want canceled/true", got.Entitlement.Status, got.CancelAtPeriodEnd)
		}
	})

	t.Run("active trial is reported", func(t *testing.T) {
		store := newFakeStore()
		sub := wsSub("pro", 2, 1)
		now := time.Now()
		sub.TrialStartedAt = pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true}
		sub.TrialEndsAt = pgtype.Timestamptz{Time: now.Add(24 * time.Hour), Valid: true}
		store.put(uuidToPG(id), sub)
		got, err := New(store).Summary(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Trial == nil || got.Trial.State != "active" {
			t.Fatalf("trial = %+v, want active", got.Trial)
		}
	})
}
