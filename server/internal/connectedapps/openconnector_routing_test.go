package connectedapps

import (
	"testing"

	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// TO (DO-753 rd_test) supplementary cases: pin the deterministic
// longest-prefix routing of OpenConnector action ids for the slug shapes the
// live instance actually serves (all-lowercase, dashes allowed, no dots in
// the service part — measured on the MYNAS:8330 catalog).

func TestAppForToolOpenconnectorSlugShapes(t *testing.T) {
	rn := &run{apps: map[string]db.AgentApp{
		"github":         {ToolkitSlug: "github"},
		"fusion-api":     {ToolkitSlug: "fusion-api"},
		"googlecalendar": {ToolkitSlug: "googlecalendar"},
	}}

	cases := []struct {
		tool string
		want string // "" means no app
	}{
		{"fusion-api.list_shipments", "fusion-api"}, // dash slug, dot separator
		{"github.get_current_user", "github"},
		{"googlecalendar.list_events", "googlecalendar"},
		{"github2.get_current_user", ""}, // prefix without dot boundary must not match
		{"unknown.get_current_user", ""}, // unknown provider
		{"GITHUB_RAW", "github"},         // underscore branch: Composio-style slug
	}
	for _, c := range cases {
		app, ok := rn.appForTool(c.tool)
		if c.want == "" {
			if ok {
				t.Errorf("appForTool(%q) = %v, want no match", c.tool, app.ToolkitSlug)
			}
			continue
		}
		if !ok || app.ToolkitSlug != c.want {
			t.Errorf("appForTool(%q) = %v ok=%v, want %v", c.tool, app.ToolkitSlug, ok, c.want)
		}
	}
}

// TestAppForToolOpenconnectorLongestPrefixWins pins that when two app slugs
// share a prefix, the dot branch picks the longest match, mirroring the
// underscore branch.
func TestAppForToolOpenconnectorLongestPrefixWins(t *testing.T) {
	rn := &run{apps: map[string]db.AgentApp{
		"github":    {ToolkitSlug: "github"},
		"githubmcp": {ToolkitSlug: "githubmcp"},
	}}
	if app, ok := rn.appForTool("githubmcp.list_tools"); !ok || app.ToolkitSlug != "githubmcp" {
		t.Fatalf("appForTool(githubmcp.list_tools) = %v ok=%v", app.ToolkitSlug, ok)
	}
	if app, ok := rn.appForTool("github.get_user"); !ok || app.ToolkitSlug != "github" {
		t.Fatalf("appForTool(github.get_user) = %v ok=%v", app.ToolkitSlug, ok)
	}
}
