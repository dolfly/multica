package connectedapps

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	openconnector "github.com/multica-ai/multica/server/internal/integrations/openconnector"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	ocsdk "github.com/multica-ai/multica/server/pkg/openconnector"
)

// ocMirrorDB stubs the openconnector_connection queries the gateway runs. It
// implements db.DBTX so db.New(ocMirrorDB) builds a Queries against it.
type ocMirrorDB struct {
	team     []db.OpenconnectorConnection
	personal []db.OpenconnectorConnection
	// getRow is what GetOpenConnectorConnection returns; nil → ErrNoRows.
	getRow *db.OpenconnectorConnection

	querySQL    []string
	queryRowSQL []string
}

func (s *ocMirrorDB) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (s *ocMirrorDB) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	s.querySQL = append(s.querySQL, sql)
	switch {
	case strings.Contains(sql, "owner_user_id IS NULL"):
		return ocRows(s.team), nil
	case strings.Contains(sql, "owner_user_id = $2"):
		return ocRows(s.personal), nil
	default:
		return ocRows(nil), nil
	}
}

func (s *ocMirrorDB) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	s.queryRowSQL = append(s.queryRowSQL, sql)
	if strings.Contains(sql, "INSERT INTO openconnector_connection") {
		return stubOverlayRow{row: ocRowValues(db.OpenconnectorConnection{ID: uuidN(0xff), Service: "github", Status: "active"})}
	}
	if s.getRow != nil {
		return stubOverlayRow{row: ocRowValues(*s.getRow)}
	}
	return stubOverlayRow{err: pgx.ErrNoRows}
}

func ocRows(rows []db.OpenconnectorConnection) *stubOverlayRows {
	out := make([][]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, ocRowValues(r))
	}
	return &stubOverlayRows{rows: out}
}

func ocRowValues(row db.OpenconnectorConnection) []any {
	return []any{
		row.ID, row.WorkspaceID, row.OwnerUserID, row.Service, row.ConnectionID,
		row.DisplayName, row.Status, row.ConnectedBy, row.ConnectedAt, row.LastUsedAt,
		row.CreatedAt, row.UpdatedAt,
	}
}

func uuidN(n byte) pgtype.UUID { return pgtype.UUID{Bytes: [16]byte{n}, Valid: true} }

// newOCScopeService builds a Service whose OpenConnector channel resolves
// "github" from a stub provider catalog, backed by the mirror stub.
func newOCScopeService(t *testing.T, stub db.DBTX) *Service {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/providers":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true, "message": "OK",
				"data": []map[string]any{{"service": "github", "displayName": "GitHub", "authTypes": []string{"oauth2"}}},
				"meta": map[string]any{},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client, err := ocsdk.NewClient(ocsdk.Options{BaseURL: srv.URL, RuntimeToken: "oct_runtime", AdminToken: "admin"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	oc, err := openconnector.NewService(client, openconnector.Config{
		StateSecret: []byte("secret"), CallbackBaseURL: "https://api.example.com",
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return &Service{q: db.New(stub), openconnector: oc}
}

func TestResolveOpenConnectorTeamScope(t *testing.T) {
	ws := uuidN(1)
	stub := &ocMirrorDB{team: []db.OpenconnectorConnection{
		{ID: uuidN(2), WorkspaceID: ws, Service: "github", ConnectionID: "oc-conn-team", Status: "active"},
	}}
	svc := newOCScopeService(t, stub)

	acct, err := svc.resolveAccount(context.Background(), ws, pgtype.UUID{}, "github", ScopeTeam)
	if err != nil {
		t.Fatalf("resolveAccount team: %v", err)
	}
	if !acct.openconnector || acct.scope != ScopeTeam || acct.connectedAccountID != "oc-conn-team" || acct.owner.Valid {
		t.Fatalf("team account = %+v", acct)
	}
}

func TestResolveOpenConnectorPersonalScope(t *testing.T) {
	ws := uuidN(1)
	owner := uuidN(3)
	stub := &ocMirrorDB{personal: []db.OpenconnectorConnection{
		{ID: uuidN(4), WorkspaceID: ws, OwnerUserID: owner, Service: "github", ConnectionID: "oc-conn-personal", Status: "active"},
	}}
	svc := newOCScopeService(t, stub)

	acct, err := svc.resolveAccount(context.Background(), ws, owner, "github", ScopePersonal)
	if err != nil {
		t.Fatalf("resolveAccount personal: %v", err)
	}
	if !acct.openconnector || acct.scope != ScopePersonal || acct.connectedAccountID != "oc-conn-personal" || acct.owner != owner {
		t.Fatalf("personal account = %+v", acct)
	}
}

func TestResolveOpenConnectorPersonalDeniedWithoutTrigger(t *testing.T) {
	ws := uuidN(1)
	stub := &ocMirrorDB{personal: []db.OpenconnectorConnection{
		{ID: uuidN(4), WorkspaceID: ws, OwnerUserID: uuidN(3), Service: "github", ConnectionID: "oc-conn-personal", Status: "active"},
	}}
	svc := newOCScopeService(t, stub)

	// A personal app with no triggering member (e.g. an autopilot acting as a
	// system principal) must be denied rather than fall through to another owner.
	if _, err := svc.resolveAccount(context.Background(), ws, pgtype.UUID{}, "github", ScopePersonal); err != ErrAccountMissing {
		t.Fatalf("expected ErrAccountMissing, got %v", err)
	}
}

func TestResolveOpenConnectorTeamMissing(t *testing.T) {
	ws := uuidN(1)
	svc := newOCScopeService(t, &ocMirrorDB{})

	if _, err := svc.resolveAccount(context.Background(), ws, pgtype.UUID{}, "github", ScopeTeam); err != ErrAccountMissing {
		t.Fatalf("expected ErrAccountMissing, got %v", err)
	}
}

func TestRecordOpenConnectorConnectionScope(t *testing.T) {
	ws := uuidN(1)
	owner := uuidN(3)
	actor := uuidN(3)

	t.Run("team", func(t *testing.T) {
		stub := &ocMirrorDB{}
		svc := newOCScopeService(t, stub)
		if err := svc.RecordOpenConnectorConnection(context.Background(), ws, pgtype.UUID{}, actor, "github", "conn-1", ""); err != nil {
			t.Fatalf("record team: %v", err)
		}
		if len(stub.queryRowSQL) != 1 || !strings.Contains(stub.queryRowSQL[0], "UpsertOpenConnectorTeamConnection") {
			t.Fatalf("expected team upsert, got %v", stub.queryRowSQL)
		}
	})

	t.Run("personal", func(t *testing.T) {
		stub := &ocMirrorDB{}
		svc := newOCScopeService(t, stub)
		if err := svc.RecordOpenConnectorConnection(context.Background(), ws, owner, actor, "github", "conn-2", ""); err != nil {
			t.Fatalf("record personal: %v", err)
		}
		if len(stub.queryRowSQL) != 1 || !strings.Contains(stub.queryRowSQL[0], "UpsertOpenConnectorPersonalConnection") {
			t.Fatalf("expected personal upsert, got %v", stub.queryRowSQL)
		}
	})
}

func TestBuildTaskOverlayOpenConnectorScope(t *testing.T) {
	// A github@team agent_app with a team mirror row must resolve as a connected
	// team account; a notion@team agent_app with no mirror row must be missing.
	ws := uuidN(1)
	agentID := uuidN(2)
	stub := &stubOverlayDB{
		agentApps: []db.AgentApp{
			{ID: uuidN(10), WorkspaceID: ws, AgentID: agentID, ToolkitSlug: "github", AccountScope: ScopeTeam},
			{ID: uuidN(11), WorkspaceID: ws, AgentID: agentID, ToolkitSlug: "notion", AccountScope: ScopeTeam},
		},
		ocTeam: []db.OpenconnectorConnection{
			{ID: uuidN(12), WorkspaceID: ws, Service: "github", ConnectionID: "oc-team", Status: "active", UpdatedAt: pgtype.Timestamptz{Time: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), Valid: true}},
		},
	}
	svc := newOCScopeService(t, stub)

	overlay, err := svc.BuildTaskOverlay(context.Background(), ws, db.Agent{ID: agentID, WorkspaceID: ws})
	if err != nil {
		t.Fatalf("BuildTaskOverlay: %v", err)
	}
	connected := map[string]bool{}
	for _, row := range overlay.ConnectedApps {
		if row.AccountStatus == "connected" {
			connected[row.ToolkitSlug] = true
		}
	}
	if !connected["github"] {
		t.Fatalf("github (OC team) should be connected, got %v", connected)
	}
	if connected["notion"] {
		t.Fatalf("notion (no OC mirror) should be missing, got %v", connected)
	}
}
