package selfhostbilling

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/selfhostlicense"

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
	// licenseKey is SHA-256(MULTICA_LICENSE_TOKEN). Nil when the token is not
	// configured; license application then fails closed.
	licenseKey []byte
}

// New builds a Service over the workspace-subscription store. License
// decryption is off until WithLicenseToken configures the deployment token.
func New(queries store) *Service {
	return &Service{queries: queries, now: time.Now}
}

// WithLicenseToken configures license decryption with the deployment token
// (MULTICA_LICENSE_TOKEN). An empty token leaves license application disabled,
// so the handler reports the failure rather than accepting a zero key.
func (s *Service) WithLicenseToken(token string) *Service {
	if token != "" {
		s.licenseKey = selfhostlicense.Key(token)
	}
	return s
}

// subscription returns the workspace's subscription facts, or the zero free
// plan when none have been set. It is the single read path for the raw stored
// row.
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

// effectiveSubscription is the enforced view of a workspace's subscription: a
// stored paid license whose expires_at has passed downgrades to Free at read
// time, without mutating the row (the row stays for audit and renewal).
type effectiveSubscription struct {
	plan    Plan
	seats   int32
	version int32
	expired bool
	ok      bool
}

func (s *Service) effectiveSubscription(ctx context.Context, workspaceID uuid.UUID) (effectiveSubscription, error) {
	sub, ok, err := s.subscription(ctx, workspaceID)
	if err != nil {
		return effectiveSubscription{}, err
	}
	if !ok {
		return effectiveSubscription{plan: plan(PlanFree), ok: false}, nil
	}
	e := effectiveSubscription{
		plan:    plan(PlanName(sub.Plan)),
		seats:   sub.PurchasedSeats,
		version: sub.SubscriptionVersion,
		ok:      true,
	}
	if sub.LicenseExpiresAt.Valid && !sub.LicenseExpiresAt.Time.After(s.now()) {
		e.plan = plan(PlanFree)
		e.seats = 0
		e.expired = true
	}
	return e, nil
}

// SetPlanParams is the direct admin-managed subscription change. It is the
// low-level write path retained for tests and setup; the HTTP surface only
// accepts a signed license via ApplyLicense.
type SetPlanParams struct {
	Plan PlanName
	// Seats is the purchased seat count. Seat-governed plans (pro/business)
	// require at least one; free and scale always record zero.
	Seats int32
	// TrialEndsAt sets or clears the informational trial window. Setting it
	// also records TrialStartedAt as now; enforcement still follows Plan.
	TrialEndsAt *time.Time
	// CancelAtPeriodEnd marks the subscription for cancellation.
	CancelAtPeriodEnd bool
}

// Sentinel errors the handler maps to user-facing messages.
var (
	ErrLicenseNotConfigured  = errors.New("license token is not configured")
	ErrInvalidLicense        = errors.New("invalid license")
	ErrLicenseExpired        = errors.New("license expired")
	ErrLicenseWrongWorkspace = errors.New("license is bound to another workspace")
	ErrUnknownPlan           = errors.New("unknown plan")
	ErrPaidPlanRequiresSeats = errors.New("a paid plan requires at least one purchased seat")
	ErrNegativeSeats         = errors.New("purchased seats cannot be negative")
	ErrTrialEndsInPast       = errors.New("trial_ends_at must be in the future")
)

// validatePlanSeats checks a plan/seats pair and returns the seats to record
// (free and scale are forced to zero).
func validatePlanSeats(name PlanName, seats int32) (int32, error) {
	if !name.Valid() {
		return 0, ErrUnknownPlan
	}
	if seats < 0 {
		return 0, ErrNegativeSeats
	}
	p := plan(name)
	if p.SeatGoverned && seats < 1 {
		return 0, ErrPaidPlanRequiresSeats
	}
	if !p.SeatGoverned {
		seats = 0
	}
	return seats, nil
}

// SetPlan records the admin-managed plan and purchased seats for a workspace.
// It validates the inputs and returns the stored row with its bumped
// subscription_version.
func (s *Service) SetPlan(ctx context.Context, workspaceID uuid.UUID, params SetPlanParams) (db.WorkspaceSubscription, error) {
	seats, err := validatePlanSeats(params.Plan, params.Seats)
	if err != nil {
		return db.WorkspaceSubscription{}, err
	}
	args := db.SetWorkspaceSubscriptionParams{
		WorkspaceID:       uuidToPG(workspaceID),
		Plan:              string(params.Plan),
		PurchasedSeats:    seats,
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

// ApplyLicense decrypts and validates a signed license, then records its plan,
// seats, identity, expiry and note for the workspace. It answers with the
// stored row (bumped subscription_version).
func (s *Service) ApplyLicense(ctx context.Context, workspaceID uuid.UUID, encoded string) (db.WorkspaceSubscription, error) {
	if len(s.licenseKey) == 0 {
		return db.WorkspaceSubscription{}, ErrLicenseNotConfigured
	}
	lic, err := selfhostlicense.Parse(s.licenseKey, encoded)
	if err != nil {
		return db.WorkspaceSubscription{}, ErrInvalidLicense
	}
	if lic.Workspace != "" && lic.Workspace != workspaceID.String() {
		return db.WorkspaceSubscription{}, ErrLicenseWrongWorkspace
	}
	if lic.ExpiresAt != nil && !lic.ExpiresAt.After(s.now()) {
		return db.WorkspaceSubscription{}, ErrLicenseExpired
	}
	seats, err := validatePlanSeats(PlanName(lic.Plan), lic.Seats)
	if err != nil {
		return db.WorkspaceSubscription{}, err
	}
	args := db.SetWorkspaceSubscriptionParams{
		WorkspaceID:    uuidToPG(workspaceID),
		Plan:           lic.Plan,
		PurchasedSeats: seats,
		// The license is the source of truth: it clears the informational
		// trial/cancellation state set by the legacy direct path.
		LicenseID: pgtype.Text{String: lic.LicenseID, Valid: true},
		LicenseNote: pgtype.Text{
			String: lic.Note,
			Valid:  lic.Note != "",
		},
	}
	if lic.ExpiresAt != nil {
		args.LicenseExpiresAt = pgtype.Timestamptz{Time: *lic.ExpiresAt, Valid: true}
	}
	return s.queries.SetWorkspaceSubscription(ctx, args)
}

func uuidToPG(value uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: value, Valid: value != uuid.Nil}
}
