package openconnector

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	sdk "github.com/multica-ai/multica/server/pkg/openconnector"
)

// fakeSDK is an in-memory SDK fake for service tests.
type fakeSDK struct {
	providers      []sdk.Provider
	actions        map[string][]sdk.Action
	connections    []sdk.Connection
	requests       map[string]sdk.ConnectionRequest
	startedRequest *sdk.ConnectionRequestStart
	startedInput   sdk.StartConnectionRequestInput
	startErr       error
	executed       []executeCall
	disconnected   []string
	keyInputs      []sdk.ConnectWithAPIKeyInput
	keyResult      *sdk.Connection
	keyErr         error
}

type executeCall struct {
	actionID     string
	connectionID string
	input        map[string]any
}

func (f *fakeSDK) ListProviders(ctx context.Context) ([]sdk.Provider, error) { return f.providers, nil }

func (f *fakeSDK) ListActions(ctx context.Context, service string) ([]sdk.Action, error) {
	return f.actions[service], nil
}

func (f *fakeSDK) GetAction(ctx context.Context, actionID string) (*sdk.Action, error) {
	for _, actions := range f.actions {
		for i := range actions {
			if actions[i].ID == actionID {
				a := actions[i]
				return &a, nil
			}
		}
	}
	return nil, &sdk.APIError{HTTPStatus: 404, ErrorCode: "unknown_action"}
}

func (f *fakeSDK) ExecuteAction(ctx context.Context, actionID, connectionID string, input map[string]any) (*sdk.ExecuteActionResult, error) {
	f.executed = append(f.executed, executeCall{actionID: actionID, connectionID: connectionID, input: input})
	return &sdk.ExecuteActionResult{Data: map[string]any{"login": "octocat"}, Meta: map[string]any{"executionId": "e1"}}, nil
}

func (f *fakeSDK) ListConnections(ctx context.Context) ([]sdk.Connection, error) {
	return f.connections, nil
}

func (f *fakeSDK) StartConnectionRequest(ctx context.Context, in sdk.StartConnectionRequestInput) (*sdk.ConnectionRequestStart, error) {
	f.startedInput = in
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.startedRequest = &sdk.ConnectionRequestStart{
		AuthorizationURL:    "https://github.com/login/oauth/authorize",
		StateHandle:         "st-1",
		ConnectionRequestID: "cr-1",
		Status:              "initiated",
		ExpiresAt:           time.Now().Add(time.Minute).Format(time.RFC3339),
	}
	return f.startedRequest, nil
}

func (f *fakeSDK) GetConnectionRequest(ctx context.Context, requestID string) (*sdk.ConnectionRequest, error) {
	r, ok := f.requests[requestID]
	if !ok {
		return nil, &sdk.APIError{HTTPStatus: 404, ErrorCode: "connection_request_not_found"}
	}
	return &r, nil
}

func (f *fakeSDK) Disconnect(ctx context.Context, service string, revoke bool) error {
	f.disconnected = append(f.disconnected, service)
	return nil
}

func (f *fakeSDK) ConnectWithAPIKey(ctx context.Context, in sdk.ConnectWithAPIKeyInput) (*sdk.Connection, error) {
	f.keyInputs = append(f.keyInputs, in)
	if f.keyErr != nil {
		return nil, f.keyErr
	}
	if f.keyResult != nil {
		return f.keyResult, nil
	}
	return &sdk.Connection{ID: "conn-key", Service: in.Service, Status: "active"}, nil
}

func testService(t *testing.T, f *fakeSDK) *Service {
	t.Helper()
	now := time.Now()
	svc, err := NewService(f, Config{
		StateSecret:     []byte("secret"),
		CallbackBaseURL: "https://api.multica.ai",
		FrontendBaseURL: "https://multica.ai",
		Now:             func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

func TestBeginCompleteCallback(t *testing.T) {
	f := &fakeSDK{
		providers: []sdk.Provider{{Service: "github", DisplayName: "GitHub"}},
		requests: map[string]sdk.ConnectionRequest{
			"cr-1": {ConnectionRequestID: "cr-1", Service: "github", Status: sdk.ConnectionRequestConnected, AppID: strptr("conn-1")},
		},
	}
	svc := testService(t, f)

	url, err := svc.BeginConnect(context.Background(), "GitHub", "/issue/1", false, Attribution{Scope: ScopeTeam, WorkspaceID: "ws-1", ActorID: "u-1"})
	if err != nil {
		t.Fatalf("BeginConnect: %v", err)
	}
	if url == "" || f.startedRequest == nil {
		t.Fatalf("expected an authorization url")
	}
	// The state token was sent in the returnUri.
	state := extractState(t, f.startedInput)
	if state == "" {
		t.Fatalf("returnUri should carry state")
	}

	result, err := svc.CompleteCallback(context.Background(), state, "success")
	if err != nil {
		t.Fatalf("CompleteCallback: %v", err)
	}
	if result.Service != "github" || result.ConnectionID != "conn-1" || result.ReturnTo != "/issue/1" {
		t.Fatalf("result = %+v", result)
	}
	if result.Attribution.Scope != ScopeTeam || result.Attribution.WorkspaceID != "ws-1" || result.Attribution.ActorID != "u-1" {
		t.Fatalf("attribution = %+v", result.Attribution)
	}
}

func TestCompleteCallbackNonSuccess(t *testing.T) {
	f := &fakeSDK{}
	svc := testService(t, f)
	_, err := svc.BeginConnect(context.Background(), "github", "", false, Attribution{})
	if err != nil {
		t.Fatalf("BeginConnect: %v", err)
	}
	state := extractState(t, f.startedInput)
	if _, err := svc.CompleteCallback(context.Background(), state, "error"); err != ErrConnectNotSuccessful {
		t.Fatalf("expected ErrConnectNotSuccessful, got %v", err)
	}
}

func TestCompleteCallbackUnknownState(t *testing.T) {
	svc := testService(t, &fakeSDK{})
	if _, err := svc.CompleteCallback(context.Background(), "bogus.state", "success"); err == nil {
		t.Fatal("expected error for unknown state")
	}
}

func TestBeginConnectUnknownProvider(t *testing.T) {
	svc := testService(t, &fakeSDK{})
	if _, err := svc.BeginConnect(context.Background(), "   ", "", false, Attribution{}); err != ErrProviderNotSupported {
		t.Fatalf("expected ErrProviderNotSupported, got %v", err)
	}
}

// TestBeginConnectPropagatesSDKError pins the contract the handler relies on:
// a client-side rejection from OpenConnector (e.g. api_key-only provider →
// `unsupported_auth_type`) must come back wrapped so errors.As finds the
// *sdk.APIError and the handler can surface a 400 instead of a 502.
func TestBeginConnectPropagatesSDKError(t *testing.T) {
	startErr := &sdk.APIError{HTTPStatus: 400, Message: "This provider does not support OAuth", ErrorCode: "unsupported_auth_type"}
	f := &fakeSDK{
		providers: []sdk.Provider{{Service: "17track", DisplayName: "17TRACK"}},
		startErr:  startErr,
	}
	svc := testService(t, f)

	_, err := svc.BeginConnect(context.Background(), "17track", "", false, Attribution{})
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *sdk.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected wrapped *sdk.APIError, got %v", err)
	}
	if apiErr.ErrorCode != "unsupported_auth_type" {
		t.Fatalf("error code = %q", apiErr.ErrorCode)
	}
}

func TestListAppsAndTools(t *testing.T) {
	f := &fakeSDK{
		providers: []sdk.Provider{
			{Service: "github", DisplayName: "GitHub", AuthTypes: []string{"oauth2", "api_key"}, Categories: []sdk.ProviderCategory{{ID: "dev", DisplayName: "Dev"}}},
			{Service: "openweather", DisplayName: "OpenWeather", AuthTypes: []string{"api_key"}},
		},
		actions: map[string][]sdk.Action{
			"github": {{ID: "github.get_current_user", Service: "github", Name: "get_current_user", Description: "Get user", InputSchema: map[string]any{"type": "object"}}},
		},
	}
	svc := testService(t, f)

	apps, err := svc.ListApps(context.Background())
	if err != nil {
		t.Fatalf("ListApps: %v", err)
	}
	if len(apps) != 2 {
		t.Fatalf("apps = %+v", apps)
	}
	if apps[0].ConnectMethod != ConnectOAuth || apps[1].ConnectMethod != ConnectKey {
		t.Fatalf("connect methods wrong: %+v", apps)
	}
	if !svc.IsProvider(context.Background(), "github") || svc.IsProvider(context.Background(), "nope") {
		t.Fatal("IsProvider mismatch")
	}

	tools, err := svc.ListTools(context.Background(), "github")
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Slug != "github.get_current_user" {
		t.Fatalf("tools = %+v", tools)
	}
}

func TestExecuteTool(t *testing.T) {
	f := &fakeSDK{
		actions: map[string][]sdk.Action{
			"github": {{ID: "github.get_current_user", Service: "github", Name: "get_current_user"}},
		},
	}
	svc := testService(t, f)
	data, err := svc.ExecuteTool(context.Background(), "github", "conn-1", "github.get_current_user", map[string]any{})
	if err != nil {
		t.Fatalf("ExecuteTool: %v", err)
	}
	if data["login"] != "octocat" {
		t.Fatalf("data = %+v", data)
	}
	if len(f.executed) != 1 || f.executed[0].connectionID != "conn-1" || f.executed[0].actionID != "github.get_current_user" {
		t.Fatalf("executed = %+v", f.executed)
	}
}

func TestConnectAPIKey(t *testing.T) {
	f := &fakeSDK{}
	svc := testService(t, f)

	view, err := svc.ConnectAPIKey(context.Background(), "openweather", "ow-key", map[string]string{"region": "eu"})
	if err != nil {
		t.Fatalf("ConnectAPIKey: %v", err)
	}
	if view.ID != "conn-key" || view.Service != "openweather" || view.Status != "active" {
		t.Fatalf("view = %+v", view)
	}
	if len(f.keyInputs) != 1 {
		t.Fatalf("keyInputs = %+v", f.keyInputs)
	}
	in := f.keyInputs[0]
	if in.Service != "openweather" || in.APIKey != "ow-key" || in.Extra["region"] != "eu" {
		t.Fatalf("key input = %+v", in)
	}
}

func TestConnectAPIKeyBlankService(t *testing.T) {
	svc := testService(t, &fakeSDK{})
	if _, err := svc.ConnectAPIKey(context.Background(), "  ", "k", nil); err != ErrProviderNotSupported {
		t.Fatalf("expected ErrProviderNotSupported, got %v", err)
	}
}

// TestConnectAPIKeyPropagatesSDKError pins the handler contract: a rejected
// key (e.g. an invalid API key → 400 from OpenConnector) must come back so
// errors.As finds the *sdk.APIError and the handler can surface the upstream
// message instead of a generic 502.
func TestConnectAPIKeyPropagatesSDKError(t *testing.T) {
	f := &fakeSDK{keyErr: &sdk.APIError{HTTPStatus: 400, Message: "invalid api key", ErrorCode: "credential_verification_failed"}}
	svc := testService(t, f)

	_, err := svc.ConnectAPIKey(context.Background(), "openweather", "bad", nil)
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *sdk.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected wrapped *sdk.APIError, got %v", err)
	}
	if apiErr.ErrorCode != "credential_verification_failed" {
		t.Fatalf("error code = %q", apiErr.ErrorCode)
	}
}

func TestResolveAccountAndDisconnect(t *testing.T) {
	f := &fakeSDK{
		connections: []sdk.Connection{
			{ID: "conn-1", Service: "github", Status: "active"},
			{ID: "conn-2", Service: "notion", Status: "disconnected"},
		},
	}
	svc := testService(t, f)

	c, err := svc.ResolveAccount(context.Background(), "GitHub")
	if err != nil || c.ID != "conn-1" {
		t.Fatalf("ResolveAccount: %+v err=%v", c, err)
	}
	if _, err := svc.ResolveAccount(context.Background(), "notion"); err != ErrConnectionNotFound {
		t.Fatalf("expected ErrConnectionNotFound, got %v", err)
	}
	if err := svc.Disconnect(context.Background(), "github", true); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if len(f.disconnected) != 1 || f.disconnected[0] != "github" {
		t.Fatalf("disconnected = %+v", f.disconnected)
	}
}

func strptr(s string) *string { return &s }

// extractState pulls the signed state token out of the returnUri the service
// sent to StartConnectionRequest.
func extractState(t *testing.T, in sdk.StartConnectionRequestInput) string {
	t.Helper()
	u, err := url.Parse(in.ReturnURI)
	if err != nil {
		t.Fatalf("parse returnUri: %v", err)
	}
	return u.Query().Get("state")
}
