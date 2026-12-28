package handler

// TO (DO-761 rd_test) supplementary handler-level cases for
// POST /api/integrations/openconnector/connect/api-key: request validation
// and the upstream-error mapping the connect dialog's key flow relies on.
// The handler method only touches h.OpenConnector, so these run against a
// real openconnector.Service backed by a fake SDK.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	openconnector "github.com/multica-ai/multica/server/internal/integrations/openconnector"
	ocsdk "github.com/multica-ai/multica/server/pkg/openconnector"
)

// do761OCFakeSDK implements openconnector.SDK; only the methods a test
// exercises need real behavior, the rest return zero values.
type do761OCFakeSDK struct {
	providers        []ocsdk.Provider
	listProvidersErr error
	keyInputs        []ocsdk.ConnectWithAPIKeyInput
	keyResult        *ocsdk.Connection
	keyErr           error
}

func (f *do761OCFakeSDK) ListProviders(context.Context) ([]ocsdk.Provider, error) {
	if f.listProvidersErr != nil {
		return nil, f.listProvidersErr
	}
	return f.providers, nil
}
func (f *do761OCFakeSDK) ListActions(context.Context, string) ([]ocsdk.Action, error) {
	return nil, nil
}
func (f *do761OCFakeSDK) GetAction(context.Context, string) (*ocsdk.Action, error) {
	return nil, errors.New("not implemented")
}
func (f *do761OCFakeSDK) ExecuteAction(context.Context, string, string, map[string]any) (*ocsdk.ExecuteActionResult, error) {
	return nil, errors.New("not implemented")
}
func (f *do761OCFakeSDK) ListConnections(context.Context) ([]ocsdk.Connection, error) {
	return nil, nil
}
func (f *do761OCFakeSDK) StartConnectionRequest(context.Context, ocsdk.StartConnectionRequestInput) (*ocsdk.ConnectionRequestStart, error) {
	return nil, errors.New("not implemented")
}
func (f *do761OCFakeSDK) GetConnectionRequest(context.Context, string) (*ocsdk.ConnectionRequest, error) {
	return nil, errors.New("not implemented")
}
func (f *do761OCFakeSDK) ConnectWithAPIKey(_ context.Context, in ocsdk.ConnectWithAPIKeyInput) (*ocsdk.Connection, error) {
	f.keyInputs = append(f.keyInputs, in)
	if f.keyErr != nil {
		return nil, f.keyErr
	}
	if f.keyResult != nil {
		return f.keyResult, nil
	}
	return &ocsdk.Connection{ID: "conn-key", Service: in.Service, Status: "active", DisplayName: "Key App"}, nil
}
func (f *do761OCFakeSDK) Disconnect(context.Context, string, bool) error { return nil }

func newDO761OCHandler(t *testing.T, f *do761OCFakeSDK) *Handler {
	t.Helper()
	svc, err := openconnector.NewService(f, openconnector.Config{
		StateSecret:     []byte("do761-apikey-secret"),
		CallbackBaseURL: "https://api.multica.test",
		FrontendBaseURL: "https://multica.test",
	})
	if err != nil {
		t.Fatalf("openconnector.NewService: %v", err)
	}
	return &Handler{OpenConnector: svc}
}

func postAPIKeyConnect(h *Handler, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/integrations/openconnector/connect/api-key", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.OpenConnectorConnectAPIKey(w, r)
	return w
}

func errorBody(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode error body: %v (%s)", err, w.Body.String())
	}
	return out["error"]
}

// TestOpenConnectorConnectAPIKeyFeatureDisabled pins that a deployment
// without OPENCONNECTOR_* refuses the endpoint as a deliberate gate (403 with
// a stable code), not a transient 5xx a UI would retry.
func TestOpenConnectorConnectAPIKeyFeatureDisabled(t *testing.T) {
	h := &Handler{}
	w := postAPIKeyConnect(h, `{"service":"openweather","api_key":"k"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (%s)", w.Code, w.Body.String())
	}
	var out map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out["code"] != "openconnector_not_configured" {
		t.Fatalf("code = %q, want openconnector_not_configured", out["code"])
	}
}

// TestOpenConnectorConnectAPIKeyValidation pins the 400s the dialog's inline
// validation mirrors: malformed JSON, a missing service, and a missing key
// are all rejected before the gateway is ever called.
func TestOpenConnectorConnectAPIKeyValidation(t *testing.T) {
	h := newDO761OCHandler(t, &do761OCFakeSDK{})
	cases := []struct {
		name string
		body string
		want string
	}{
		{"malformed json", `{"service":`, "invalid request body"},
		{"missing service", `{"api_key":"k"}`, "service is required"},
		{"blank service", `{"service":"  ","api_key":"k"}`, "service is required"},
		{"missing api key", `{"service":"openweather"}`, "api_key is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postAPIKeyConnect(h, tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (%s)", w.Code, w.Body.String())
			}
			if got := errorBody(t, w); got != tc.want {
				t.Fatalf("error = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestOpenConnectorConnectAPIKeySuccess pins the happy path: the service
// slug is normalized before it reaches the gateway, the key and extra fields
// pass through verbatim, and the connection comes back in the snake_case wire
// shape the frontend schema expects.
func TestOpenConnectorConnectAPIKeySuccess(t *testing.T) {
	fake := &do761OCFakeSDK{}
	h := newDO761OCHandler(t, fake)

	w := postAPIKeyConnect(h, `{"service":" OpenWeather ","api_key":"ow-secret","extra":{"region":"eu"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	if len(fake.keyInputs) != 1 {
		t.Fatalf("gateway calls = %+v", fake.keyInputs)
	}
	in := fake.keyInputs[0]
	if in.Service != "openweather" || in.APIKey != "ow-secret" || in.Extra["region"] != "eu" {
		t.Fatalf("gateway input = %+v", in)
	}
	var conn OpenConnectorConnectionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &conn); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	if conn.ID != "conn-key" || conn.Service != "openweather" || conn.Status != "active" || conn.DisplayName != "Key App" {
		t.Fatalf("connection = %+v", conn)
	}
	// The wire keys must stay snake_case — the frontend schema parses
	// display_name, and a camelCase regression would silently drop it.
	raw := w.Body.String()
	for _, key := range []string{`"id"`, `"service"`, `"status"`, `"display_name"`} {
		if !strings.Contains(raw, key) {
			t.Fatalf("wire body %s missing key %s", raw, key)
		}
	}
}

// TestOpenConnectorConnectAPIKeyErrorMapping pins the acceptance-criterion
// error contract: a rejected key (OpenConnector 4xx, e.g.
// credential_verification_failed) comes back as a 400 carrying the upstream
// reason the dialog toasts; an upstream 5xx or an unreachable gateway comes
// back as a 502 instead of being mislabeled a client error.
func TestOpenConnectorConnectAPIKeyErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{
			name:       "rejected key surfaces upstream reason",
			err:        &ocsdk.APIError{HTTPStatus: 400, Message: "credential verification failed: invalid api key", ErrorCode: "credential_verification_failed"},
			wantStatus: http.StatusBadRequest,
			wantBody:   "credential verification failed: invalid api key",
		},
		{
			name:       "upstream 5xx is a bad gateway",
			err:        &ocsdk.APIError{HTTPStatus: 503, Message: "openconnector unavailable"},
			wantStatus: http.StatusBadGateway,
			wantBody:   "openconnector unavailable",
		},
		{
			name:       "gateway unreachable is a bad gateway",
			err:        errors.New("dial tcp: connection refused"),
			wantStatus: http.StatusBadGateway,
			wantBody:   "failed to connect openconnector provider with api key",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newDO761OCHandler(t, &do761OCFakeSDK{keyErr: tc.err})
			w := postAPIKeyConnect(h, `{"service":"openweather","api_key":"bad"}`)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", w.Code, tc.wantStatus, w.Body.String())
			}
			if got := errorBody(t, w); got != tc.wantBody {
				t.Fatalf("error = %q, want %q", got, tc.wantBody)
			}
		})
	}
}
