package connectedapps

// Independent TO coverage for DO-762 (scope/agent assignment unification).
// These tests probe the authorization edges the dev-side tests do not:
// non-active rows, cross-owner / cross-workspace / cross-scope isolation,
// disconnect idempotency, write-path normalization, service-wide revoke, and
// policy-digest drift on re-connect. They reuse the stubs from
// openconnector_scope_test.go and policy_test.go (same package).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// ocArgDB is an ocMirrorDB variant that honors the SQL arguments the way
// Postgres would: owner / workspace filters actually filter, and Exec calls
// are captured for assertion.
type ocArgDB struct {
	team     []db.OpenconnectorConnection
	personal []db.OpenconnectorConnection

	execSQL  []string
	execArgs [][]any

	queryRowSQL  []string
	queryRowArgs [][]any
}

func (s *ocArgDB) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	s.execSQL = append(s.execSQL, sql)
	s.execArgs = append(s.execArgs, args)
	return pgconn.CommandTag{}, nil
}

func (s *ocArgDB) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	switch {
	case strings.Contains(sql, "owner_user_id IS NULL"):
		return ocRows(s.team), nil
	case strings.Contains(sql, "owner_user_id = $2"):
		// Faithful to ListOpenConnectorPersonalConnections: only rows owned by
		// the requested member come back.
		owner, _ := args[1].(pgtype.UUID)
		var rows []db.OpenconnectorConnection
		for _, r := range s.personal {
			if r.OwnerUserID == owner {
				rows = append(rows, r)
			}
		}
		return ocRows(rows), nil
	default:
		return ocRows(nil), nil
	}
}

func (s *ocArgDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	if strings.Contains(sql, "INSERT INTO openconnector_connection") {
		s.queryRowSQL = append(s.queryRowSQL, sql)
		s.queryRowArgs = append(s.queryRowArgs, args)
		return stubOverlayRow{row: ocRowValues(db.OpenconnectorConnection{ID: uuidN(0xff), Status: "active"})}
	}
	// GetOpenConnectorConnection (id, workspace_id) and
	// GetOpenConnectorConnectionForOwner (id, owner_user_id): apply the WHERE
	// clause against the stub rows like Postgres would.
	id, _ := args[0].(pgtype.UUID)
	for _, r := range append(append([]db.OpenconnectorConnection{}, s.team...), s.personal...) {
		if r.ID != id {
			continue
		}
		switch {
		case strings.Contains(sql, "owner_user_id = $2"):
			owner, _ := args[1].(pgtype.UUID)
			if r.OwnerUserID == owner {
				return stubOverlayRow{row: ocRowValues(r)}
			}
		case strings.Contains(sql, "workspace_id = $2"):
			ws, _ := args[1].(pgtype.UUID)
			if r.WorkspaceID == ws {
				return stubOverlayRow{row: ocRowValues(r)}
			}
		}
	}
	return stubOverlayRow{err: pgx.ErrNoRows}
}

// --- 1. Authorization judgment: non-active rows must never resolve ----------

func TestResolveOpenConnectorExpiredNotResolvedTO(t *testing.T) {
	ws := uuidN(1)
	owner := uuidN(3)
	stub := &ocMirrorDB{
		team: []db.OpenconnectorConnection{
			{ID: uuidN(2), WorkspaceID: ws, Service: "github", ConnectionID: "oc-conn-team", Status: "expired"},
		},
		personal: []db.OpenconnectorConnection{
			{ID: uuidN(4), WorkspaceID: ws, OwnerUserID: owner, Service: "github", ConnectionID: "oc-conn-personal", Status: "expired"},
		},
	}
	svc := newOCScopeService(t, stub)

	if _, err := svc.resolveAccount(context.Background(), ws, pgtype.UUID{}, "github", ScopeTeam); err != ErrAccountMissing {
		t.Fatalf("expired team row must not resolve, got %v", err)
	}
	if _, err := svc.resolveAccount(context.Background(), ws, owner, "github", ScopePersonal); err != ErrAccountMissing {
		t.Fatalf("expired personal row must not resolve, got %v", err)
	}
}

func TestResolveOpenConnectorRevokedNotResolvedTO(t *testing.T) {
	ws := uuidN(1)
	stub := &ocMirrorDB{team: []db.OpenconnectorConnection{
		{ID: uuidN(2), WorkspaceID: ws, Service: "github", ConnectionID: "oc-conn-team", Status: "revoked"},
	}}
	svc := newOCScopeService(t, stub)
	if _, err := svc.resolveAccount(context.Background(), ws, pgtype.UUID{}, "github", ScopeTeam); err != ErrAccountMissing {
		t.Fatalf("revoked team row must not resolve, got %v", err)
	}
}

// --- 2. Cross-owner / cross-workspace / cross-scope isolation ----------------

func TestResolveOpenConnectorPersonalOtherOwnerNotServedTO(t *testing.T) {
	ws := uuidN(1)
	ownerA := uuidN(3)
	ownerB := uuidN(9)
	stub := &ocArgDB{personal: []db.OpenconnectorConnection{
		{ID: uuidN(4), WorkspaceID: ws, OwnerUserID: ownerA, Service: "github", ConnectionID: "oc-conn-a", Status: "active"},
	}}
	svc := newOCScopeService(t, stub)

	// A's personal account resolves for A…
	if _, err := svc.resolveAccount(context.Background(), ws, ownerA, "github", ScopePersonal); err != nil {
		t.Fatalf("owner A should resolve: %v", err)
	}
	// …but must never be served to member B.
	if _, err := svc.resolveAccount(context.Background(), ws, ownerB, "github", ScopePersonal); err != ErrAccountMissing {
		t.Fatalf("member B must not get A's personal account, got %v", err)
	}
}

func TestResolveOpenConnectorScopeIsolationTO(t *testing.T) {
	ws := uuidN(1)
	owner := uuidN(3)

	// Only a personal row exists: a team-scope lookup must not fall back to it.
	t.Run("personal row not visible to team scope", func(t *testing.T) {
		stub := &ocArgDB{personal: []db.OpenconnectorConnection{
			{ID: uuidN(4), WorkspaceID: ws, OwnerUserID: owner, Service: "github", ConnectionID: "oc-p", Status: "active"},
		}}
		svc := newOCScopeService(t, stub)
		if _, err := svc.resolveAccount(context.Background(), ws, owner, "github", ScopeTeam); err != ErrAccountMissing {
			t.Fatalf("team scope must not see personal row, got %v", err)
		}
	})

	// Only a team row exists: a personal-scope lookup must not fall back to it.
	t.Run("team row not visible to personal scope", func(t *testing.T) {
		stub := &ocArgDB{team: []db.OpenconnectorConnection{
			{ID: uuidN(2), WorkspaceID: ws, Service: "github", ConnectionID: "oc-t", Status: "active"},
		}}
		svc := newOCScopeService(t, stub)
		if _, err := svc.resolveAccount(context.Background(), ws, owner, "github", ScopePersonal); err != ErrAccountMissing {
			t.Fatalf("personal scope must not see team row, got %v", err)
		}
	})
}

// --- 3. Disconnect authorization ---------------------------------------------

func TestDisconnectOpenConnectorForUserWrongOwnerTO(t *testing.T) {
	ws := uuidN(1)
	ownerA := uuidN(3)
	ownerB := uuidN(9)
	stub := &ocArgDB{personal: []db.OpenconnectorConnection{
		{ID: uuidN(4), WorkspaceID: ws, OwnerUserID: ownerA, Service: "github", ConnectionID: "oc-conn-a", Status: "active"},
	}}
	svc := newOCScopeService(t, stub)

	// B tries to revoke A's personal mirror row: the owner-scoped lookup finds
	// nothing, so the outcome is the same not-found a missing row produces.
	if _, err := svc.DisconnectOpenConnectorForUser(context.Background(), ownerB, uuidN(4)); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("wrong-owner disconnect must be rejected as not found, got %v", err)
	}
	if len(stub.execSQL) != 0 {
		t.Fatalf("rejected disconnect must not issue UPDATE, got %v", stub.execSQL)
	}

	// A revokes their own row: exactly one UPDATE.
	if _, err := svc.DisconnectOpenConnectorForUser(context.Background(), ownerA, uuidN(4)); err != nil {
		t.Fatalf("owner disconnect should succeed: %v", err)
	}
	if len(stub.execSQL) != 1 || !strings.Contains(stub.execSQL[0], "UPDATE openconnector_connection") {
		t.Fatalf("expected one status UPDATE, got %v", stub.execSQL)
	}
}

func TestDisconnectOpenConnectorCrossWorkspaceTO(t *testing.T) {
	ws1 := uuidN(1)
	ws2 := uuidN(2)
	stub := &ocArgDB{team: []db.OpenconnectorConnection{
		{ID: uuidN(4), WorkspaceID: ws1, Service: "github", ConnectionID: "oc-conn", Status: "active"},
	}}
	svc := newOCScopeService(t, stub)

	if _, err := svc.DisconnectOpenConnector(context.Background(), ws2, uuidN(4)); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("cross-workspace disconnect must be rejected, got %v", err)
	}
	if len(stub.execSQL) != 0 {
		t.Fatalf("rejected disconnect must not issue UPDATE, got %v", stub.execSQL)
	}
}

func TestDisconnectOpenConnectorIdempotentOnRevokedTO(t *testing.T) {
	ws := uuidN(1)
	stub := &ocArgDB{team: []db.OpenconnectorConnection{
		{ID: uuidN(4), WorkspaceID: ws, Service: "github", ConnectionID: "oc-conn", Status: "revoked"},
	}}
	svc := newOCScopeService(t, stub)
	row, err := svc.DisconnectOpenConnector(context.Background(), ws, uuidN(4))
	if err != nil {
		t.Fatalf("disconnect of already-revoked row should be a no-op, got %v", err)
	}
	if row.Status != "revoked" {
		t.Fatalf("row status = %q", row.Status)
	}
	if len(stub.execSQL) != 0 {
		t.Fatalf("already-revoked row must not be updated again, got %v", stub.execSQL)
	}
}

// --- 4. Write path: normalization and service-wide revoke --------------------

func TestRecordOpenConnectorConnectionNormalizesServiceTO(t *testing.T) {
	ws := uuidN(1)
	actor := uuidN(3)
	stub := &ocArgDB{}
	svc := newOCScopeService(t, stub)

	// An un-normalized provider slug must be stored under its normalized form
	// so it matches the catalog keys the resolver uses.
	if err := svc.RecordOpenConnectorConnection(context.Background(), ws, pgtype.UUID{}, actor, "GitHub", "conn-1", ""); err != nil {
		t.Fatalf("record: %v", err)
	}
	if len(stub.queryRowArgs) != 1 {
		t.Fatalf("expected one upsert, got %v", stub.queryRowSQL)
	}
	// Team upsert params: ($1 workspace_id, $2 service, $3 connection_id, ...).
	if service, _ := stub.queryRowArgs[0][1].(string); service != "github" {
		t.Fatalf("stored service = %q, want normalized %q", service, "github")
	}
}

func TestRevokeOpenConnectorServiceRevokesAllTO(t *testing.T) {
	stub := &ocArgDB{}
	svc := newOCScopeService(t, stub)

	if err := svc.RevokeOpenConnectorService(context.Background(), "GitHub"); err != nil {
		t.Fatalf("revoke service: %v", err)
	}
	if len(stub.execSQL) != 1 {
		t.Fatalf("expected one Exec, got %v", stub.execSQL)
	}
	sql := stub.execSQL[0]
	if !strings.Contains(sql, "UPDATE openconnector_connection") || !strings.Contains(sql, "revoked") {
		t.Fatalf("unexpected revoke SQL: %s", sql)
	}
	// The service-wide panel removal revokes rows across every workspace, so
	// the only argument is the normalized service slug.
	if len(stub.execArgs[0]) != 1 || stub.execArgs[0][0] != "github" {
		t.Fatalf("revoke args = %v, want [github]", stub.execArgs[0])
	}
}

// --- 5. Policy digest drifts on re-connect ------------------------------------

func TestBuildTaskOverlayOpenConnectorDigestDriftTO(t *testing.T) {
	ws := uuidN(1)
	agentID := uuidN(2)
	t1 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)

	digestFor := func(updatedAt time.Time) string {
		stub := &stubOverlayDB{
			agentApps: []db.AgentApp{
				{ID: uuidN(10), WorkspaceID: ws, AgentID: agentID, ToolkitSlug: "github", AccountScope: ScopeTeam},
			},
			ocTeam: []db.OpenconnectorConnection{
				{ID: uuidN(12), WorkspaceID: ws, Service: "github", ConnectionID: "oc-team", Status: "active",
					UpdatedAt: pgtype.Timestamptz{Time: updatedAt, Valid: true}},
			},
		}
		svc := newOCScopeService(t, stub)
		overlay, err := svc.BuildTaskOverlay(context.Background(), pgtype.UUID{}, db.Agent{ID: agentID, WorkspaceID: ws})
		if err != nil {
			t.Fatalf("BuildTaskOverlay: %v", err)
		}
		for _, row := range overlay.ConnectedApps {
			if row.ToolkitSlug == "github" {
				if row.AccountStatus != "connected" {
					t.Fatalf("github should be connected, got %q", row.AccountStatus)
				}
				return row.PolicyDigest
			}
		}
		t.Fatal("github missing from overlay")
		return ""
	}

	d1 := digestFor(t1)
	d2 := digestFor(t2)
	if d1 == "" {
		t.Fatal("empty policy digest for connected OC team account")
	}
	if d1 != digestFor(t1) {
		t.Fatal("digest must be stable for an unchanged mirror row")
	}
	if d1 == d2 {
		t.Fatal("digest must change when the mirror row is re-connected (updated_at bump)")
	}
}
