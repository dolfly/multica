package selfhostbilling

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// store is the database surface the self-hosted backend reads and writes. It
// is satisfied by *db.Queries and by focused test doubles.
type store interface {
	GetWorkspaceSubscription(context.Context, pgtype.UUID) (db.WorkspaceSubscription, error)
	SetWorkspaceSubscription(context.Context, db.SetWorkspaceSubscriptionParams) (db.WorkspaceSubscription, error)
	CountWorkspaceMemberSlots(context.Context, pgtype.UUID) (db.CountWorkspaceMemberSlotsRow, error)
}

// Service is the self-hosted license backend: the local entitlement provider,
// the local seat-capacity executor, and the subscription-store admin surface.
// It is wired only when no MULTICA_CLOUD_URL is configured and the
// billing_workspace_subscriptions flag is enabled, so a nil Service keeps the
// historical self-hosted behavior (unlimited) exactly.
type Service struct {
	queries store
	now     func() time.Time
}

// New builds a Service over the workspace-subscription store.
func New(queries store) *Service {
	return &Service{queries: queries, now: time.Now}
}

// subscription returns the workspace's subscription facts, or the zero free
// plan when none have been set. It is the single read path for both the
// entitlement provider and the seat-capacity executor.
func (s *Service) subscription(ctx context.Context, workspaceID uuid.UUID) (db.WorkspaceSubscription, bool, error) {
	sub, err := s.queries.GetWorkspaceSubscription(ctx, uuidToPG(workspaceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return db.WorkspaceSubscription{Plan: string(PlanFree)}, false, nil
	}
	if err != nil {
		return db.WorkspaceSubscription{}, false, err
	}
	return sub, true, nil
}

// effectivePlan resolves the enforcement profile of a workspace from its
// stored subscription row.
func (s *Service) effectivePlan(ctx context.Context, workspaceID uuid.UUID) (Plan, error) {
	sub, _, err := s.subscription(ctx, workspaceID)
	if err != nil {
		return Plan{}, err
	}
	return plan(PlanName(sub.Plan)), nil
}

// SetPlanParams is the admin-managed subscription change.
type SetPlanParams struct {
	Plan PlanName
	// Seats is the purchased seat count. A paid plan requires at least one;
	// the free plan always records zero.
	Seats int32
	// TrialEndsAt sets or clears the informational trial window. Setting it
	// also records TrialStartedAt as now; enforcement still follows Plan.
	TrialEndsAt *time.Time
	// CancelAtPeriodEnd marks the subscription for cancellation.
	CancelAtPeriodEnd bool
}

// Sentinel errors the handler maps to user-facing messages.
var (
	ErrUnknownPlan           = errors.New("unknown plan")
	ErrPaidPlanRequiresSeats = errors.New("a paid plan requires at least one purchased seat")
	ErrNegativeSeats         = errors.New("purchased seats cannot be negative")
	ErrTrialEndsInPast       = errors.New("trial_ends_at must be in the future")
)

// SetPlan records the admin-managed plan and purchased seats for a workspace.
// It validates the inputs and returns the stored row with its bumped
// subscription_version.
func (s *Service) SetPlan(ctx context.Context, workspaceID uuid.UUID, params SetPlanParams) (db.WorkspaceSubscription, error) {
	if !params.Plan.Valid() {
		return db.WorkspaceSubscription{}, ErrUnknownPlan
	}
	p := plan(params.Plan)
	if params.Seats < 0 {
		return db.WorkspaceSubscription{}, ErrNegativeSeats
	}
	if p.paid() && params.Seats < 1 {
		return db.WorkspaceSubscription{}, ErrPaidPlanRequiresSeats
	}
	if !p.paid() {
		params.Seats = 0
	}
	args := db.SetWorkspaceSubscriptionParams{
		WorkspaceID:       uuidToPG(workspaceID),
		Plan:              string(params.Plan),
		PurchasedSeats:    params.Seats,
		CancelAtPeriodEnd: params.CancelAtPeriodEnd,
	}
	if params.TrialEndsAt != nil {
		now := s.now()
		if !params.TrialEndsAt.After(now) {
			return db.WorkspaceSubscription{}, ErrTrialEndsInPast
		}
		args.TrialStartedAt = pgtype.Timestamptz{Time: now, Valid: true}
		args.TrialEndsAt = pgtype.Timestamptz{Time: *params.TrialEndsAt, Valid: true}
	}
	return s.queries.SetWorkspaceSubscription(ctx, args)
}

func uuidToPG(value uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: value, Valid: value != uuid.Nil}
}
