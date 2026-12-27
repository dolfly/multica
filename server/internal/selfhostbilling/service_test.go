package selfhostbilling

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/selfhostlicense"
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

	t.Run("scale plan forces seats to zero", func(t *testing.T) {
		store := newFakeStore()
		sub, err := New(store).SetPlan(ctx, id, SetPlanParams{Plan: PlanScale, Seats: 9})
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if sub.PurchasedSeats != 0 {
			t.Fatalf("scale seats = %d, want 0", sub.PurchasedSeats)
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

func TestApplyLicense(t *testing.T) {
	ctx := context.Background()
	id := ws("44444444-4444-4444-4444-444444444444")
	const token = "test-token"

	issue := func(lic selfhostlicense.License) string {
		t.Helper()
		enc, err := selfhostlicense.Issue(selfhostlicense.Key(token), lic)
		if err != nil {
			t.Fatalf("issue: %v", err)
		}
		return enc
	}

	t.Run("not configured fails closed", func(t *testing.T) {
		s := New(newFakeStore())
		_, err := s.ApplyLicense(ctx, id, "anything")
		if !errors.Is(err, ErrLicenseNotConfigured) {
			t.Fatalf("err = %v, want ErrLicenseNotConfigured", err)
		}
	})

	t.Run("applies a pro license and records metadata", func(t *testing.T) {
		store := newFakeStore()
		expires := time.Now().Add(24 * time.Hour).UTC()
		enc := issue(selfhostlicense.License{
			LicenseID: "lic-1", Plan: "pro", Seats: 5,
			IssuedAt: time.Now().UTC(), ExpiresAt: &expires, Note: "order-1",
		})
		sub, err := New(store).WithLicenseToken(token).ApplyLicense(ctx, id, enc)
		if err != nil {
			t.Fatalf("ApplyLicense: %v", err)
		}
		if sub.Plan != "pro" || sub.PurchasedSeats != 5 {
			t.Fatalf("sub = %+v, want pro/5", sub)
		}
		if sub.LicenseID.String != "lic-1" || sub.LicenseNote.String != "order-1" {
			t.Fatalf("license metadata = %q/%q, want lic-1/order-1", sub.LicenseID.String, sub.LicenseNote.String)
		}
		if !sub.LicenseExpiresAt.Valid || !sub.LicenseExpiresAt.Time.Equal(expires) {
			t.Fatalf("expires = %+v, want %v", sub.LicenseExpiresAt, expires)
		}
	})

	t.Run("rejects an invalid license", func(t *testing.T) {
		_, err := New(newFakeStore()).WithLicenseToken(token).ApplyLicense(ctx, id, "garbage")
		if !errors.Is(err, ErrInvalidLicense) {
			t.Fatalf("err = %v, want ErrInvalidLicense", err)
		}
	})

	t.Run("rejects a license bound to another workspace", func(t *testing.T) {
		enc := issue(selfhostlicense.License{
			LicenseID: "lic-1", Plan: "pro", Seats: 1,
			Workspace: "99999999-9999-9999-9999-999999999999",
			IssuedAt:  time.Now().UTC(),
		})
		_, err := New(newFakeStore()).WithLicenseToken(token).ApplyLicense(ctx, id, enc)
		if !errors.Is(err, ErrLicenseWrongWorkspace) {
			t.Fatalf("err = %v, want ErrLicenseWrongWorkspace", err)
		}
	})

	t.Run("rejects an already-expired license", func(t *testing.T) {
		expired := time.Now().Add(-time.Hour).UTC()
		enc := issue(selfhostlicense.License{
			LicenseID: "lic-1", Plan: "pro", Seats: 1,
			IssuedAt: time.Now().Add(-2 * time.Hour).UTC(), ExpiresAt: &expired,
		})
		_, err := New(newFakeStore()).WithLicenseToken(token).ApplyLicense(ctx, id, enc)
		if !errors.Is(err, ErrLicenseExpired) {
			t.Fatalf("err = %v, want ErrLicenseExpired", err)
		}
	})

	t.Run("rejects a paid license with zero seats", func(t *testing.T) {
		enc := issue(selfhostlicense.License{
			LicenseID: "lic-1", Plan: "pro", Seats: 0,
			IssuedAt: time.Now().UTC(),
		})
		_, err := New(newFakeStore()).WithLicenseToken(token).ApplyLicense(ctx, id, enc)
		if !errors.Is(err, ErrPaidPlanRequiresSeats) {
			t.Fatalf("err = %v, want ErrPaidPlanRequiresSeats", err)
		}
	})

	t.Run("forces scale seats to zero", func(t *testing.T) {
		enc := issue(selfhostlicense.License{
			LicenseID: "lic-1", Plan: "scale", Seats: 7,
			IssuedAt: time.Now().UTC(),
		})
		sub, err := New(newFakeStore()).WithLicenseToken(token).ApplyLicense(ctx, id, enc)
		if err != nil {
			t.Fatalf("ApplyLicense: %v", err)
		}
		if sub.PurchasedSeats != 0 {
			t.Fatalf("scale seats = %d, want 0", sub.PurchasedSeats)
		}
	})
}

func TestSummaryExpiry(t *testing.T) {
	ctx := context.Background()
	id := ws("44444444-4444-4444-4444-444444444444")

	t.Run("expired license reads as free with expired status", func(t *testing.T) {
		store := newFakeStore()
		sub := wsSub("pro", 5, 3)
		sub.LicenseID = pgtype.Text{String: "lic-1", Valid: true}
		sub.LicenseExpiresAt = pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}
		sub.LicenseNote = pgtype.Text{String: "order-1", Valid: true}
		store.put(uuidToPG(id), sub)
		store.putSlots(uuidToPG(id), 1, 0, 0)
		got, err := New(store).Summary(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Entitlement.Plan != "free" || got.Entitlement.Status != "expired" {
			t.Fatalf("entitlement = %+v, want free/expired", got.Entitlement)
		}
		if got.Entitlement.Seats != 0 {
			t.Fatalf("seats = %d, want 0", got.Entitlement.Seats)
		}
		if got.SeatCapacity != nil {
			t.Fatalf("expired seat capacity = %+v, want nil", got.SeatCapacity)
		}
		if got.License == nil || got.License.ID != "lic-1" || got.License.Note != "order-1" {
			t.Fatalf("license = %+v, want lic-1/order-1", got.License)
		}
		if got.License.ExpiresAt == nil {
			t.Fatal("license expiry must be reported")
		}
	})

	t.Run("unexpired license reports its id and expiry", func(t *testing.T) {
		store := newFakeStore()
		sub := wsSub("pro", 5, 3)
		sub.LicenseID = pgtype.Text{String: "lic-2", Valid: true}
		sub.LicenseExpiresAt = pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true}
		store.put(uuidToPG(id), sub)
		store.putSlots(uuidToPG(id), 1, 0, 0)
		got, err := New(store).Summary(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Entitlement.Status != "active" {
			t.Fatalf("status = %s, want active", got.Entitlement.Status)
		}
		if got.License == nil || got.License.ID != "lic-2" || got.License.ExpiresAt == nil {
			t.Fatalf("license = %+v, want lic-2 with expiry", got.License)
		}
	})
}

func TestSummaryMeteredLimits(t *testing.T) {
	ctx := context.Background()
	id := ws("44444444-4444-4444-4444-444444444444")

	t.Run("pro reports per-seat monthly metered limits", func(t *testing.T) {
		store := newFakeStore()
		store.put(uuidToPG(id), wsSub("pro", 5, 2))
		store.putSlots(uuidToPG(id), 1, 0, 0)
		got, err := New(store).Summary(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		assertLimit(t, got.Entitlement.Limits.AppToolCalls, 5*proAppToolCallsPerSeat)
		assertLimit(t, got.Entitlement.Limits.AutopilotRuns, 5*proAutopilotRunsPerSeat)
	})

	t.Run("scale metered limits stay unlimited", func(t *testing.T) {
		store := newFakeStore()
		store.put(uuidToPG(id), wsSub("scale", 0, 2))
		store.putSlots(uuidToPG(id), 1, 0, 0)
		got, err := New(store).Summary(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Entitlement.Limits.AppToolCalls.Mode != "unlimited" || got.Entitlement.Limits.AutopilotRuns.Mode != "unlimited" {
			t.Fatalf("scale metered limits = %+v / %+v, want unlimited", got.Entitlement.Limits.AppToolCalls, got.Entitlement.Limits.AutopilotRuns)
		}
	})
}

func assertLimit(t *testing.T, l Limit, want int64) {
	t.Helper()
	if l.Mode != "limited" || l.Limit == nil || *l.Limit != want {
		t.Fatalf("limit = %+v, want limited %d", l, want)
	}
}
