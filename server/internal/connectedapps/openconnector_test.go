package connectedapps

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func TestOpenconnectorClass(t *testing.T) {
	cases := map[string]string{
		"read":      ClassRead,
		"READ":      ClassRead,
		"write":     ClassWrite,
		"delete":    ClassWrite,
		"":          ClassWrite,
		"subscribe": ClassWrite,
	}
	for op, want := range cases {
		if got := openconnectorClass(op); got != want {
			t.Errorf("openconnectorClass(%q) = %q, want %q", op, got, want)
		}
	}
}

func TestAppForToolOpenconnector(t *testing.T) {
	rn := &run{apps: map[string]db.AgentApp{
		"github":     {ToolkitSlug: "github"},
		"github_mcp": {ToolkitSlug: "github_mcp"},
	}}
	// OpenConnector action id: dot separator.
	if app, ok := rn.appForTool("github.get_current_user"); !ok || app.ToolkitSlug != "github" {
		t.Fatalf("appForTool(github.get_current_user) = %+v ok=%v", app, ok)
	}
	// Composio tool slug: uppercase underscore.
	if app, ok := rn.appForTool("GITHUB_SEND_EMAIL"); !ok || app.ToolkitSlug != "github" {
		t.Fatalf("appForTool(GITHUB_SEND_EMAIL) = %+v ok=%v", app, ok)
	}
	if _, ok := rn.appForTool("unknown_tool"); ok {
		t.Fatal("expected no app for unknown tool")
	}
}

func TestIsOpenConnectorAppDisabledWhenNil(t *testing.T) {
	svc := &Service{}
	if svc.isOpenConnectorApp(context.Background(), "github") {
		t.Fatal("expected false when openconnector is nil")
	}
}

// TestResolveAccountOpenconnector verifies the gateway resolves an
// OpenConnector provider slug to its local mirror row with scope-aware
// ownership (DO-762): a team account resolves under ScopeTeam, and a personal
// account under ScopePersonal, without reading the upstream live connection.
func TestResolveAccountOpenconnector(t *testing.T) {
	ws := uuidN(1)
	owner := uuidN(3)
	stub := &ocMirrorDB{
		team: []db.OpenconnectorConnection{
			{ID: uuidN(2), WorkspaceID: ws, Service: "github", ConnectionID: "conn-team", Status: "active"},
		},
		personal: []db.OpenconnectorConnection{
			{ID: uuidN(4), WorkspaceID: ws, OwnerUserID: owner, Service: "github", ConnectionID: "conn-personal", Status: "active"},
		},
	}
	svc := newOCScopeService(t, stub)

	team, err := svc.resolveAccount(context.Background(), ws, pgtype.UUID{}, "github", ScopeTeam)
	if err != nil {
		t.Fatalf("resolveAccount team: %v", err)
	}
	if !team.openconnector || team.connectedAccountID != "conn-team" || team.scope != ScopeTeam {
		t.Fatalf("team account = %+v", team)
	}

	personal, err := svc.resolveAccount(context.Background(), ws, owner, "github", ScopePersonal)
	if err != nil {
		t.Fatalf("resolveAccount personal: %v", err)
	}
	if !personal.openconnector || personal.connectedAccountID != "conn-personal" || personal.scope != ScopePersonal {
		t.Fatalf("personal account = %+v", personal)
	}
}
