package selfhostbilling

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// fakeStore is an in-memory store double for the Service.
type fakeStore struct {
	subs  map[string]db.WorkspaceSubscription
	slots map[string]db.CountWorkspaceMemberSlotsRow
	// getErr forces GetWorkspaceSubscription to fail.
	getErr error
	// countErr forces CountWorkspaceMemberSlots to fail.
	countErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		subs:  map[string]db.WorkspaceSubscription{},
		slots: map[string]db.CountWorkspaceMemberSlotsRow{},
	}
}

func key(id pgtype.UUID) string { return string(id.Bytes[:]) }

func (f *fakeStore) GetWorkspaceSubscription(_ context.Context, id pgtype.UUID) (db.WorkspaceSubscription, error) {
	if f.getErr != nil {
		return db.WorkspaceSubscription{}, f.getErr
	}
	sub, ok := f.subs[key(id)]
	if !ok {
		return db.WorkspaceSubscription{}, pgx.ErrNoRows
	}
	return sub, nil
}

func (f *fakeStore) SetWorkspaceSubscription(_ context.Context, p db.SetWorkspaceSubscriptionParams) (db.WorkspaceSubscription, error) {
	k := key(p.WorkspaceID)
	existing, ok := f.subs[k]
	version := int32(1)
	if ok {
		version = existing.SubscriptionVersion + 1
	}
	sub := db.WorkspaceSubscription{
		WorkspaceID:         p.WorkspaceID,
		Plan:                p.Plan,
		PurchasedSeats:      p.PurchasedSeats,
		SubscriptionVersion: version,
		TrialStartedAt:      p.TrialStartedAt,
		TrialEndsAt:         p.TrialEndsAt,
		CancelAtPeriodEnd:   p.CancelAtPeriodEnd,
		LicenseID:           p.LicenseID,
		LicenseExpiresAt:    p.LicenseExpiresAt,
		LicenseNote:         p.LicenseNote,
	}
	f.subs[k] = sub
	return sub, nil
}

func (f *fakeStore) CountWorkspaceMemberSlots(_ context.Context, id pgtype.UUID) (db.CountWorkspaceMemberSlotsRow, error) {
	if f.countErr != nil {
		return db.CountWorkspaceMemberSlotsRow{}, f.countErr
	}
	return f.slots[key(id)], nil
}

func (f *fakeStore) put(id pgtype.UUID, sub db.WorkspaceSubscription) {
	f.subs[key(id)] = sub
}

func (f *fakeStore) putSlots(id pgtype.UUID, members, pending, guests int64) {
	f.slots[key(id)] = db.CountWorkspaceMemberSlotsRow{
		Members:            members,
		PendingInvitations: pending,
		Guests:             guests,
	}
}
