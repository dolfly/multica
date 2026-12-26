package selfhostbilling

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/internal/seatcapacity"
)

// The local backend implements seatcapacity.Executor by counting the
// workspace's human members and live pending invitations against its purchased
// seats. It has no durable outbox intents to settle, so RecoveryAvailable is
// false and the recovery worker never starts for it.

var _ seatcapacity.Executor = (*Service)(nil)

// RecoveryAvailable reports whether the executor settles durable intents. The
// local executor keeps no cross-service state: every decision is a fresh
// headcount, so there is nothing to recover.
func (*Service) RecoveryAvailable() bool { return false }

// capacity reads the workspace's seat facts. A paid plan is governed by
// purchased seats; anything else is unmanaged, so the members gate (free plan)
// or unlimited behavior applies.
func (s *Service) capacity(ctx context.Context, workspaceID uuid.UUID) (seatcapacity.Decision, error) {
	sub, _, err := s.subscription(ctx, workspaceID)
	if err != nil {
		return seatcapacity.Decision{}, err
	}
	p := plan(PlanName(sub.Plan))
	if !p.paid() {
		return seatcapacity.Decision{Managed: false, Allowed: true}, nil
	}
	slots, err := s.queries.CountWorkspaceMemberSlots(ctx, uuidToPG(workspaceID))
	if err != nil {
		return seatcapacity.Decision{}, err
	}
	seats := int(sub.PurchasedSeats)
	used := int(slots.Members + slots.PendingInvitations)
	capacity := &seatcapacity.Capacity{
		PurchasedSeats: seats,
		UsedSeats:      int(slots.Members),
		ReservedSeats:  int(slots.PendingInvitations),
		Version:        int64(sub.SubscriptionVersion),
	}
	if used+1 > seats {
		return seatcapacity.Decision{
			Managed: true, Allowed: false, Reason: "capacity_full", Capacity: capacity,
		}, nil
	}
	return seatcapacity.Decision{Managed: true, Allowed: true, Capacity: capacity}, nil
}

// ReserveInvitation checks the headcount a new invitation would reach against
// the purchased seats. A rejected reservation reports capacity_full so the
// handler answers 409 seat_capacity_full.
func (s *Service) ReserveInvitation(ctx context.Context, workspaceID, invitationID uuid.UUID, expiresAt time.Time) (seatcapacity.Decision, error) {
	return s.capacity(ctx, workspaceID)
}

// ClaimShareJoin checks the headcount a share-link joiner would reach, exactly
// like a reservation (the joiner is the one new slot).
func (s *Service) ClaimShareJoin(ctx context.Context, workspaceID, intentID uuid.UUID) (seatcapacity.Decision, error) {
	return s.capacity(ctx, workspaceID)
}

// Consume admits the acceptance of an invitation whose slot was already
// reserved: converting a pending invitation into a member does not change the
// headcount.
func (s *Service) Consume(ctx context.Context, workspaceID, token uuid.UUID) (seatcapacity.Decision, error) {
	sub, _, err := s.subscription(ctx, workspaceID)
	if err != nil {
		return seatcapacity.Decision{}, err
	}
	p := plan(PlanName(sub.Plan))
	if !p.paid() {
		return seatcapacity.Decision{Managed: false, Allowed: true}, nil
	}
	return seatcapacity.Decision{
		Managed: true, Allowed: true,
		Capacity: &seatcapacity.Capacity{
			PurchasedSeats: int(sub.PurchasedSeats),
			Version:        int64(sub.SubscriptionVersion),
		},
	}, nil
}

// Confirm settles a completed admission. Nothing to do locally.
func (s *Service) Confirm(ctx context.Context, workspaceID, token, memberID uuid.UUID) (seatcapacity.Decision, error) {
	return seatcapacity.Decision{Managed: true, Allowed: true}, nil
}

// Release frees a reserved slot. Local seats are a headcount ceiling, not a
// ledger, so there is nothing to release.
func (s *Service) Release(ctx context.Context, workspaceID, token uuid.UUID) (seatcapacity.Decision, error) {
	return seatcapacity.Decision{Managed: true, Allowed: true, Reason: "released"}, nil
}

// ReleaseMember frees a member's slot; like Release it is a no-op locally.
func (s *Service) ReleaseMember(ctx context.Context, workspaceID, memberID uuid.UUID) (seatcapacity.Decision, error) {
	return seatcapacity.Decision{Managed: true, Allowed: true, Reason: "released"}, nil
}

// GetOperation is never called for the local executor (RecoveryAvailable is
// false, so no recovery worker runs). It reports the operation unmanaged.
func (s *Service) GetOperation(context.Context, uuid.UUID, uuid.UUID) (seatcapacity.Decision, error) {
	return seatcapacity.Decision{Managed: false, Allowed: true}, nil
}
