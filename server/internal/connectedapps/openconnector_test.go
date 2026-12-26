package connectedapps

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	openconnector "github.com/multica-ai/multica/server/internal/integrations/openconnector"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	ocsdk "github.com/multica-ai/multica/server/pkg/openconnector"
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
// OpenConnector provider slug to its live connection through the channel.
func TestResolveAccountOpenconnector(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/providers":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true, "message": "OK",
				"data": []map[string]any{{"service": "github", "displayName": "GitHub", "authTypes": []string{"oauth2"}}},
				"meta": map[string]any{},
			})
		case "/v1/connections":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true, "message": "OK",
				"data": []map[string]any{{"id": "conn-1", "service": "github", "status": "active"}},
				"meta": map[string]any{},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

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
	svc := &Service{openconnector: oc}

	acct, err := svc.resolveAccount(context.Background(), pgtype.UUID{}, pgtype.UUID{}, "github", ScopePersonal)
	if err != nil {
		t.Fatalf("resolveAccount: %v", err)
	}
	if !acct.openconnector || acct.connectedAccountID != "conn-1" || acct.scope != ScopeTeam {
		t.Fatalf("account = %+v", acct)
	}
}
