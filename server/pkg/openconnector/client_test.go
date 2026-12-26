package openconnector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testRuntimeToken = "oct_test-runtime"
const testAdminToken = "admin-secret"

// fakeServer is a minimal OpenConnector fake driven by a handler.
func fakeServer(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := NewClient(Options{
		BaseURL:      srv.URL,
		RuntimeToken: testRuntimeToken,
		AdminToken:   testAdminToken,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c, srv
}

func writeEnvelope(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true, "message": "OK", "data": data, "meta": map[string]any{},
	})
}

func writeFailure(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false, "message": msg, "data": nil, "errorCode": code, "meta": map[string]any{},
	})
}

// requireAuth asserts the request carried the expected bearer token.
func requireAuth(t *testing.T, r *http.Request, token string) {
	t.Helper()
	if got := r.Header.Get("Authorization"); got != "Bearer "+token {
		t.Fatalf("Authorization = %q, want %q", got, "Bearer "+token)
	}
}

func TestNewClientValidation(t *testing.T) {
	if _, err := NewClient(Options{}); err == nil {
		t.Fatal("expected error for missing runtime token")
	}
	if _, err := NewClient(Options{RuntimeToken: "x"}); err == nil {
		t.Fatal("expected error for missing base url")
	}
	if _, err := NewClient(Options{RuntimeToken: "x", BaseURL: "://bad"}); err == nil {
		t.Fatal("expected error for malformed base url")
	}
	c, err := NewClient(Options{RuntimeToken: " x ", BaseURL: "http://oc.local/"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.BaseURL() != "http://oc.local" {
		t.Fatalf("base url = %q, want trailing slash trimmed", c.BaseURL())
	}
}

func TestListProviders(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testRuntimeToken)
		if r.URL.Path != "/v1/providers" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		writeEnvelope(w, []map[string]any{{
			"service": "github", "displayName": "GitHub", "iconUrl": nil,
			"homepageUrl": "https://github.com", "categories": []map[string]any{{"id": "Dev", "displayName": "Dev"}},
			"scenario": "dev", "authTypes": []string{"oauth2", "api_key"},
		}})
	})
	providers, err := c.ListProviders(context.Background())
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(providers) != 1 || providers[0].Service != "github" {
		t.Fatalf("unexpected providers: %+v", providers)
	}
	if providers[0].PrimaryCategory().ID != "Dev" {
		t.Fatalf("PrimaryCategory = %+v", providers[0].PrimaryCategory())
	}
}

func TestListActionsByService(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testRuntimeToken)
		if r.URL.Path != "/v1/actions" || r.URL.Query().Get("service") != "github" {
			t.Fatalf("path = %q query = %q", r.URL.Path, r.URL.RawQuery)
		}
		writeEnvelope(w, []map[string]any{{
			"id": "github.get_current_user", "service": "github", "name": "get_current_user",
			"description": "Get user", "operationType": "read",
			"inputSchema": map[string]any{"type": "object"}, "outputSchema": map[string]any{"type": "object"},
			"followUpActions": []any{}, "asyncLifecycle": nil,
			"execution": map[string]any{"locallyExecutable": true, "needsCredential": true},
		}})
	})
	actions, err := c.ListActions(context.Background(), "github")
	if err != nil {
		t.Fatalf("ListActions: %v", err)
	}
	if len(actions) != 1 || actions[0].ID != "github.get_current_user" || actions[0].OperationType != "read" {
		t.Fatalf("unexpected actions: %+v", actions)
	}
}

func TestExecuteAction(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testRuntimeToken)
		if r.URL.Path != "/v1/actions/github.get_current_user" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("x-oo-connector-app-id"); got != "conn-1" {
			t.Fatalf("app id header = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"input"`) {
			t.Fatalf("body = %s", body)
		}
		writeEnvelope(w, map[string]any{"login": "octocat"})
	})
	res, err := c.ExecuteAction(context.Background(), "github.get_current_user", "conn-1", map[string]any{})
	if err != nil {
		t.Fatalf("ExecuteAction: %v", err)
	}
	if res.Data["login"] != "octocat" {
		t.Fatalf("data = %+v", res.Data)
	}
}

func TestExecuteActionFailureEnvelope(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeFailure(w, http.StatusNotFound, "unknown_action", "Unknown action: x")
	})
	_, err := c.ExecuteAction(context.Background(), "x.y", "", nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected APIError, got %v", err)
	}
	if !apiErr.IsNotFound() || apiErr.ErrorCode != "unknown_action" {
		t.Fatalf("unexpected error: %+v", apiErr)
	}
}

func TestListConnectionsRequiresAdminToken(t *testing.T) {
	// A client without an admin token must fail loudly, not 401 upstream.
	c, err := NewClient(Options{BaseURL: "http://example.invalid", RuntimeToken: testRuntimeToken})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := c.ListConnections(context.Background()); err == nil || !strings.Contains(err.Error(), "AdminToken") {
		t.Fatalf("expected AdminToken error, got %v", err)
	}
}

func TestListConnections(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testAdminToken)
		if r.URL.Path != "/v1/connections" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		writeEnvelope(w, []map[string]any{{
			"id": "conn-1", "providerAccountId": "acct-1", "service": "github",
			"status": "active", "alias": "default", "authType": "oauth2",
			"displayName": "GitHub", "accountLabel": "octocat", "isDefault": true, "scopes": []string{},
		}})
	})
	conns, err := c.ListConnections(context.Background())
	if err != nil {
		t.Fatalf("ListConnections: %v", err)
	}
	if len(conns) != 1 || conns[0].ID != "conn-1" || !conns[0].IsActive() {
		t.Fatalf("unexpected connections: %+v", conns)
	}
}

func TestStartConnectionRequest(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testAdminToken)
		if r.URL.Path != "/v1/connections/github/connect" || r.Method != http.MethodPost {
			t.Fatalf("path = %q method = %q", r.URL.Path, r.Method)
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "returnUri") {
			t.Fatalf("body = %s", body)
		}
		writeEnvelope(w, map[string]any{
			"authorizationUrl": "https://github.com/login/oauth/authorize",
			"stateHandle":      "st-1", "connectionRequestId": "cr-1", "status": "initiated", "expiresAt": "2026-01-01T00:00:00Z",
		})
	})
	start, err := c.StartConnectionRequest(context.Background(), StartConnectionRequestInput{
		Service: "github", ReturnURI: "https://multica.local/cb",
	})
	if err != nil {
		t.Fatalf("StartConnectionRequest: %v", err)
	}
	if start.ConnectionRequestID != "cr-1" || start.AuthorizationURL == "" {
		t.Fatalf("unexpected start: %+v", start)
	}
}

func TestGetConnectionRequestConnected(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testAdminToken)
		if r.URL.Path != "/v1/connection-requests/cr-1" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		appID := "conn-9"
		writeEnvelope(w, map[string]any{
			"connectionRequestId": "cr-1", "service": "github", "status": "connected",
			"appId": appID, "errorCode": nil, "errorMessage": nil,
			"expiresAt": "2026-01-01T00:00:00Z", "createdAt": 1, "updatedAt": 2,
		})
	})
	req, err := c.GetConnectionRequest(context.Background(), "cr-1")
	if err != nil {
		t.Fatalf("GetConnectionRequest: %v", err)
	}
	if req.Status != ConnectionRequestConnected || req.AppID == nil || *req.AppID != "conn-9" {
		t.Fatalf("unexpected request: %+v", req)
	}
}

func TestConnectWithAPIKey(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testAdminToken)
		if r.URL.Path != "/v1/connections/github/connect/api-key" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		writeEnvelope(w, map[string]any{
			"id": "conn-2", "service": "github", "status": "active", "authType": "api_key",
		})
	})
	conn, err := c.ConnectWithAPIKey(context.Background(), ConnectWithAPIKeyInput{Service: "github", APIKey: "ghp_xxx"})
	if err != nil {
		t.Fatalf("ConnectWithAPIKey: %v", err)
	}
	if conn.ID != "conn-2" {
		t.Fatalf("unexpected connection: %+v", conn)
	}
}

func TestDisconnectIdempotentOnNotFound(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testAdminToken)
		if r.URL.Path != "/api/connections/github" || r.Method != http.MethodDelete {
			t.Fatalf("path = %q method = %q", r.URL.Path, r.Method)
		}
		writeFailure(w, http.StatusNotFound, "app_not_found", "Connection not found.")
	})
	if err := c.Disconnect(context.Background(), "github", true); err != nil {
		t.Fatalf("Disconnect should be idempotent on 404, got %v", err)
	}
}

func TestDisconnectAdminErrorShapeAndRawSuccess(t *testing.T) {
	// The admin /api/connections endpoints answer errors as {"error":{...}}
	// and success as the raw result (not the runtime envelope).
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testAdminToken)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"unknown_service","message":"Unknown service."}}`))
	})
	err := c.Disconnect(context.Background(), "nope", true)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.ErrorCode != "unknown_service" {
		t.Fatalf("expected admin error with code, got %v", err)
	}

	// Success returns the raw result; the body must be ignored.
	ok, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		requireAuth(t, r, testAdminToken)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"conn-1","service":"github","status":"disconnected"}`))
	})
	if err := ok.Disconnect(context.Background(), "github", true); err != nil {
		t.Fatalf("Disconnect on raw success should be nil, got %v", err)
	}
}

func TestDisconnectMissingService(t *testing.T) {
	c, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler should not be reached")
	})
	if err := c.Disconnect(context.Background(), "  ", false); err == nil {
		t.Fatal("expected error for missing service")
	}
}
