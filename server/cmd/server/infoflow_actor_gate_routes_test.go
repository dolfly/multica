package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/multica-ai/multica/server/internal/analytics"
	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/realtime"
	dbfx "github.com/multica-ai/multica/server/internal/testutil"
)

// InfoFlow is a channel group like lark / slack / wecom / dingtalk / weixin /
// telegram: a human connects and revokes bots, an agent run never does. The
// group therefore has to carry handler.RequireHumanActor in addition to the
// workspace-member middleware, otherwise a task token can enumerate every
// installation in its workspace and revoke another agent's bot (revoke needs
// no credential at all).
//
// This walks the real router, so a route added to the group later is covered
// the moment it is registered.
func TestInfoFlowRoutesDenyMachineCredentials(t *testing.T) {
	db := dbfx.New(testPool, testWorkspaceID, testUserID)
	db.WorkspaceID = db.Workspace(t, "InfoFlow actor gate", "infoflow-actor-gate-"+uuid.NewString())
	db.Member(t, db.WorkspaceID, db.UserID, "owner")

	runtimeID := db.Runtime(t, "InfoFlow gate runtime")
	agentID := db.Agent(t, "InfoFlow gate agent", runtimeID)
	taskID := db.Task(t, agentID, dbfx.Cols{"runtime_id": runtimeID, "status": "running"})
	taskToken := mintInboxTaskToken(t, db, taskID, agentID)

	pat, err := auth.GeneratePATToken()
	if err != nil {
		t.Fatal(err)
	}
	db.Insert(t, "personal_access_token", dbfx.Cols{
		"user_id": db.UserID, "name": "infoflow actor gate", "token_hash": auth.HashToken(pat), "token_prefix": pat[:12],
	})

	router, _ := NewRouterWithOptions(testPool, realtime.NewHub(), events.New(), analytics.NoopClient{}, nil, RouterOptions{})

	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/workspaces/" + db.WorkspaceID + "/infoflow/installations"},
		{http.MethodPost, "/api/workspaces/" + db.WorkspaceID + "/infoflow/install/byo"},
		{http.MethodDelete, "/api/workspaces/" + db.WorkspaceID + "/infoflow/installations/" + uuid.NewString()},
	}

	call := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Workspace-ID", db.WorkspaceID)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			rec := call(route.method, route.path, taskToken)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("machine credential: status %d, want 403; does the group use handler.RequireHumanActor? body: %s", rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), "only a person signed in") {
				t.Fatalf("machine credential: 403 is not the human-actor gate: %s", rec.Body)
			}

			// Control: the same route with a human PAT must get past the gate,
			// so the 403 above is the gate answering and not a broken fixture.
			if rec := call(route.method, route.path, pat); strings.Contains(rec.Body.String(), "only a person signed in") {
				t.Fatalf("human PAT hit the human-actor gate: %s", rec.Body)
			}
		})
	}
}
