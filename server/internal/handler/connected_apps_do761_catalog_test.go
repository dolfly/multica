package handler

// TO (DO-761 rd_test) supplementary unified-catalog cases: the merge of
// OpenConnector providers into GET /api/apps/catalog is the heart of the
// card's acceptance criteria (single directory, per-app dual-channel routing,
// master-switch degradation) and shipped without handler-level coverage.
// These run against the DB fixture via newAppsFixture, with a real
// openconnector.Service over a fake SDK.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	openconnector "github.com/multica-ai/multica/server/internal/integrations/openconnector"
	ocsdk "github.com/multica-ai/multica/server/pkg/openconnector"
)

func newDO761OCService(t *testing.T, f *do761OCFakeSDK) *openconnector.Service {
	t.Helper()
	svc, err := openconnector.NewService(f, openconnector.Config{
		StateSecret:     []byte("do761-catalog-secret"),
		CallbackBaseURL: "https://api.multica.test",
		FrontendBaseURL: "https://multica.test",
	})
	if err != nil {
		t.Fatalf("openconnector.NewService: %v", err)
	}
	return svc
}

func getAppCatalog(t *testing.T, h *Handler) []AppCatalogEntry {
	t.Helper()
	w := httptest.NewRecorder()
	h.ListAppCatalog(w, appsReqAs(t, testUserID, http.MethodGet, "/api/apps/catalog", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("catalog status = %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Apps []AppCatalogEntry `json:"apps"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	return body.Apps
}

func findCatalogEntry(apps []AppCatalogEntry, slug string) *AppCatalogEntry {
	for i := range apps {
		if apps[i].Slug == slug {
			return &apps[i]
		}
	}
	return nil
}

// TestListAppCatalogMergesOpenConnector pins acceptance criteria 1+2: one
// directory carries both channels — a gateway-only key provider shows up as a
// first-class entry marked openconnector/key, and a provider both sides offer
// stays a single card carrying both channels in preference order.
func TestListAppCatalogMergesOpenConnector(t *testing.T) {
	f := newAppsFixture(t)
	f.h.OpenConnector = newDO761OCService(t, &do761OCFakeSDK{providers: []ocsdk.Provider{
		{Service: "17track", DisplayName: "17TRACK", AuthTypes: []string{"api_key"},
			Categories: []ocsdk.ProviderCategory{{ID: "data", DisplayName: "Data"}}},
		{Service: "notion", DisplayName: "Notion (self-hosted)", AuthTypes: []string{"oauth2"},
			Categories: []ocsdk.ProviderCategory{{ID: "productivity", DisplayName: "Productivity"}}},
	}})

	apps := getAppCatalog(t, f.h)

	// Gateway-only key provider: first-class directory entry on the
	// openconnector channel, key method (drives the inline key form).
	track := findCatalogEntry(apps, "17track")
	if track == nil {
		t.Fatalf("17track missing from unified catalog: %+v", apps)
	}
	if track.Provider != "openconnector" || track.ConnectMethod != "key" {
		t.Fatalf("17track entry = %+v, want provider=openconnector connect_method=key", track)
	}
	if track.Name != "17TRACK" || track.Category != "Data" {
		t.Fatalf("17track display fields = %+v", track)
	}
	if len(track.Channels) != 1 || track.Channels[0].Channel != "openconnector" || track.Channels[0].ConnectMethod != "key" {
		t.Fatalf("17track channels = %+v, want the single openconnector/key channel", track.Channels)
	}

	// App both sides offer: one card, both channels, Composio first.
	var notionCount int
	var notion *AppCatalogEntry
	for i := range apps {
		if apps[i].Slug == "notion" {
			notionCount++
			notion = &apps[i]
		}
	}
	if notionCount != 1 {
		t.Fatalf("notion appears %d times, want 1 (slug dedup)", notionCount)
	}
	if len(notion.Channels) != 2 ||
		notion.Channels[0].Channel != "composio" ||
		notion.Channels[1].Channel != "openconnector" || notion.Channels[1].ConnectMethod != "oauth" {
		t.Fatalf("notion channels = %+v, want [composio, openconnector/oauth]", notion.Channels)
	}
}

// TestListAppCatalogOpenConnectorFailureDegrades pins the master-switch /
// failure rule: when the gateway catalog cannot be read, the directory must
// degrade to Composio-only (200, shared app keeps its Composio channel)
// instead of 502ing the whole page.
func TestListAppCatalogOpenConnectorFailureDegrades(t *testing.T) {
	f := newAppsFixture(t)
	f.h.OpenConnector = newDO761OCService(t, &do761OCFakeSDK{listProvidersErr: errors.New("gateway down")})

	apps := getAppCatalog(t, f.h)
	for _, app := range apps {
		if app.Provider == "openconnector" {
			t.Fatalf("degraded catalog still carries openconnector entry: %+v", app)
		}
	}
	notion := findCatalogEntry(apps, "notion")
	if notion == nil {
		t.Fatalf("notion missing from degraded catalog")
	}
	if len(notion.Channels) != 1 || notion.Channels[0].Channel != "composio" {
		t.Fatalf("notion channels in degraded catalog = %+v, want composio only", notion.Channels)
	}
}

// TestListAppCatalogWithoutOpenConnector pins the OPENCONNECTOR_*-off shape:
// the directory is exactly the pre-unification Composio catalog — no
// openconnector providers, no openconnector channels.
func TestListAppCatalogWithoutOpenConnector(t *testing.T) {
	f := newAppsFixture(t)

	apps := getAppCatalog(t, f.h)
	for _, app := range apps {
		if app.Provider == "openconnector" {
			t.Fatalf("composio-only catalog carries openconnector entry: %+v", app)
		}
		for _, ch := range app.Channels {
			if ch.Channel == "openconnector" {
				t.Fatalf("composio-only catalog carries openconnector channel: %+v", app)
			}
		}
	}
	notion := findCatalogEntry(apps, "notion")
	if notion == nil {
		t.Fatalf("notion missing from composio-only catalog")
	}
	if len(notion.Channels) != 1 || notion.Channels[0].Channel != "composio" {
		t.Fatalf("notion channels = %+v, want composio only", notion.Channels)
	}
}
