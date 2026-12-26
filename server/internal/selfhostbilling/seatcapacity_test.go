package selfhostbilling

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSeatCapacity(t *testing.T) {
	ctx := context.Background()
	id := ws("22222222-2222-2222-2222-222222222222")
	token := ws("33333333-3333-3333-3333-333333333333")

	newService := func(plan string, seats int32, members, pending int64) *Service {
		store := newFakeStore()
		store.put(uuidToPG(id), wsSub(plan, seats, 1))
		store.putSlots(uuidToPG(id), members, pending, 0)
		return New(store)
	}

	t.Run("recovery is unavailable", func(t *testing.T) {
		if New(newFakeStore()).RecoveryAvailable() {
			t.Fatal("local executor must not report recovery available")
		}
	})

	t.Run("free plan is unmanaged", func(t *testing.T) {
		s := newService("free", 0, 3, 0)
		d, err := s.ReserveInvitation(ctx, id, token, time.Now().Add(time.Hour))
		if err != nil || d.Managed {
			t.Fatalf("free reserve = %+v, %v; want unmanaged", d, err)
		}
	})

	t.Run("paid plan admits a reservation within seats", func(t *testing.T) {
		s := newService("pro", 3, 1, 1) // one member + one pending, adding one more fits
		d, err := s.ReserveInvitation(ctx, id, token, time.Now().Add(time.Hour))
		if err != nil || !d.Managed || !d.Allowed {
			t.Fatalf("reserve = %+v, %v; want managed/allowed", d, err)
		}
	})

	t.Run("paid plan rejects a reservation past seats", func(t *testing.T) {
		s := newService("pro", 2, 1, 1) // member + pending already fill both seats
		d, err := s.ReserveInvitation(ctx, id, token, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatalf("reserve error = %v", err)
		}
		if !d.Managed || d.Allowed || d.Reason != "capacity_full" {
			t.Fatalf("reserve = %+v; want managed/denied/capacity_full", d)
		}
	})

	t.Run("paid plan rejects a share join at capacity", func(t *testing.T) {
		s := newService("business", 2, 2, 0)
		d, err := s.ClaimShareJoin(ctx, id, token)
		if err != nil || !d.Managed || d.Allowed {
			t.Fatalf("share join = %+v, %v; want managed/denied", d, err)
		}
	})

	t.Run("consume always admits a reserved slot", func(t *testing.T) {
		s := newService("pro", 1, 1, 0) // seats already full, but the slot was reserved
		d, err := s.Consume(ctx, id, token)
		if err != nil || !d.Managed || !d.Allowed {
			t.Fatalf("consume = %+v, %v; want managed/allowed", d, err)
		}
	})

	t.Run("count failure fails closed", func(t *testing.T) {
		store := newFakeStore()
		store.put(uuidToPG(id), wsSub("pro", 3, 1))
		store.countErr = errors.New("count down")
		_, err := New(store).ReserveInvitation(ctx, id, token, time.Now().Add(time.Hour))
		if err == nil {
			t.Fatal("expected count failure to surface as an error")
		}
	})
}
