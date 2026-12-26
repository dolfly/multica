package openconnector

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Connection mirrors OpenConnector's managed connection view returned by the
// connection-management endpoints. `id` is the stable connection id (the
// "appId") Multica stores and later passes to action execution.
type Connection struct {
	ID                string   `json:"id"`
	ProviderAccountID string   `json:"providerAccountId"`
	Service           string   `json:"service"`
	Status            string   `json:"status"` // active | reauth_required | error | disconnected
	Alias             string   `json:"alias"`
	AuthType          string   `json:"authType"`
	DisplayName       string   `json:"displayName"`
	AccountLabel      string   `json:"accountLabel"`
	IsDefault         bool     `json:"isDefault"`
	Scopes            []string `json:"scopes"`
	Scope             *string  `json:"scope"`
	Comment           *string  `json:"comment"`
}

// IsActive reports whether the connection is usable.
func (c Connection) IsActive() bool { return strings.EqualFold(c.Status, "active") }

// ConnectionRequestStatus is the lifecycle state of an OAuth authorization
// request.
type ConnectionRequestStatus string

const (
	ConnectionRequestInitiated ConnectionRequestStatus = "initiated"
	ConnectionRequestConnected ConnectionRequestStatus = "connected"
	ConnectionRequestFailed    ConnectionRequestStatus = "failed"
	ConnectionRequestExpired   ConnectionRequestStatus = "expired"
)

// ConnectionRequest is the result of polling GET /v1/connection-requests/{id}.
// When Status is "connected", AppID carries the new connection id.
type ConnectionRequest struct {
	ConnectionRequestID string                  `json:"connectionRequestId"`
	Service             string                  `json:"service"`
	Status              ConnectionRequestStatus `json:"status"`
	AppID               *string                 `json:"appId"`
	ErrorCode           *string                 `json:"errorCode"`
	ErrorMessage        *string                 `json:"errorMessage"`
	ExpiresAt           string                  `json:"expiresAt"`
	CreatedAt           int64                   `json:"createdAt"`
	UpdatedAt           int64                   `json:"updatedAt"`
}

// StartConnectionRequestInput is the body of
// POST /v1/connections/{service}/connect.
type StartConnectionRequestInput struct {
	Service string
	// ReturnURI is where OpenConnector redirects the browser after the OAuth
	// flow completes, with status/service/code/message query params appended.
	ReturnURI string
	// Scope confines the new connection to an isolation scope. Empty means
	// unscoped (the administrator principal).
	Scope string
	// AuthorizationOptionIDs selects specific OAuth authorization options.
	AuthorizationOptionIDs []string
	// Extra / SecretExtra carry provider-specific OAuth configuration.
	Extra       map[string]any
	SecretExtra map[string]string
}

// ConnectionRequestStart is the result of starting an OAuth authorization
// request. AuthorizationURL is where the caller redirects the browser.
type ConnectionRequestStart struct {
	AuthorizationURL    string `json:"authorizationUrl"`
	StateHandle         string `json:"stateHandle"`
	ConnectionRequestID string `json:"connectionRequestId"`
	Status              string `json:"status"`
	ExpiresAt           string `json:"expiresAt"`
}

type startConnectionRequestBody struct {
	Scope                  *string           `json:"scope,omitempty"`
	ReturnURI              string            `json:"returnUri,omitempty"`
	AuthorizationOptionIDs []string          `json:"authorizationOptionIds,omitempty"`
	Extra                  map[string]any    `json:"extra,omitempty"`
	SecretExtra            map[string]string `json:"secretExtra,omitempty"`
}

// ListConnections returns every managed connection (administrator view).
func (c *Client) ListConnections(ctx context.Context) ([]Connection, error) {
	req, err := c.newAdminRequest(ctx)
	if err != nil {
		return nil, err
	}
	var out []Connection
	if err := c.do(req, http.MethodGet, "/v1/connections", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetConnection returns one connection by its stable id (appId).
func (c *Client) GetConnection(ctx context.Context, appID string) (*Connection, error) {
	if appID == "" {
		return nil, errors.New("openconnector: GetConnection: appID is required")
	}
	req, err := c.newAdminRequest(ctx)
	if err != nil {
		return nil, err
	}
	var out Connection
	if err := c.do(req, http.MethodGet, "/v1/connections/by-id/"+url.PathEscape(appID), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StartConnectionRequest begins an OAuth authorization for a provider. The
// returned AuthorizationURL is where the caller redirects the user's browser.
func (c *Client) StartConnectionRequest(ctx context.Context, in StartConnectionRequestInput) (*ConnectionRequestStart, error) {
	if strings.TrimSpace(in.Service) == "" {
		return nil, errServiceRequired("StartConnectionRequest")
	}
	req, err := c.newAdminRequest(ctx)
	if err != nil {
		return nil, err
	}
	var scope *string
	if in.Scope != "" {
		scope = &in.Scope
	}
	req = req.SetBody(startConnectionRequestBody{
		Scope:                  scope,
		ReturnURI:              in.ReturnURI,
		AuthorizationOptionIDs: in.AuthorizationOptionIDs,
		Extra:                  in.Extra,
		SecretExtra:            in.SecretExtra,
	})
	var out ConnectionRequestStart
	if err := c.do(req, http.MethodPost, "/v1/connections/"+url.PathEscape(in.Service)+"/connect", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetConnectionRequest polls an OAuth authorization request for its terminal
// state. Callers poll no faster than once every two seconds.
func (c *Client) GetConnectionRequest(ctx context.Context, requestID string) (*ConnectionRequest, error) {
	if requestID == "" {
		return nil, errors.New("openconnector: GetConnectionRequest: requestID is required")
	}
	req, err := c.newAdminRequest(ctx)
	if err != nil {
		return nil, err
	}
	var out ConnectionRequest
	if err := c.do(req, http.MethodGet, "/v1/connection-requests/"+url.PathEscape(requestID), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConnectWithAPIKey connects a provider with a member-supplied API key
// (POST /v1/connections/{service}/connect/api-key).
type ConnectWithAPIKeyInput struct {
	Service string
	APIKey  string
	Extra   map[string]string
	Scope   string
}

type connectWithAPIKeyBody struct {
	Scope   *string           `json:"scope,omitempty"`
	APIKey  string            `json:"apiKey"`
	Extra   map[string]string `json:"extra,omitempty"`
	Comment *string           `json:"comment,omitempty"`
}

// ConnectWithAPIKey registers an API-key credential for a provider and returns
// the resulting connection.
func (c *Client) ConnectWithAPIKey(ctx context.Context, in ConnectWithAPIKeyInput) (*Connection, error) {
	if strings.TrimSpace(in.Service) == "" {
		return nil, errServiceRequired("ConnectWithAPIKey")
	}
	if in.APIKey == "" {
		return nil, errors.New("openconnector: ConnectWithAPIKey: APIKey is required")
	}
	req, err := c.newAdminRequest(ctx)
	if err != nil {
		return nil, err
	}
	var scope *string
	if in.Scope != "" {
		scope = &in.Scope
	}
	req = req.SetBody(connectWithAPIKeyBody{Scope: scope, APIKey: in.APIKey, Extra: in.Extra})
	var out Connection
	if err := c.do(req, http.MethodPost, "/v1/connections/"+url.PathEscape(in.Service)+"/connect/api-key", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Disconnect deletes the stored credential for a provider
// (DELETE /api/connections/{service}). With revoke true the runtime also
// requests remote token revocation (best effort). The admin connection
// endpoints return the raw result (not the runtime envelope), so the success
// body is ignored.
func (c *Client) Disconnect(ctx context.Context, service string, revoke bool) error {
	if strings.TrimSpace(service) == "" {
		return errServiceRequired("Disconnect")
	}
	req, err := c.newAdminRequest(ctx)
	if err != nil {
		return err
	}
	resp, err := req.SetBody(map[string]any{"revoke": revoke}).
		Execute(http.MethodDelete, "/api/connections/"+url.PathEscape(service))
	if err != nil {
		return fmt.Errorf("openconnector: DELETE /api/connections/%s: %w", service, err)
	}
	if resp.IsError() {
		apiErr := parseAPIError(resp.StatusCode(), resp.Body())
		// Treat an already-gone connection as idempotent success.
		if apiErr.IsNotFound() {
			return nil
		}
		return apiErr
	}
	return nil
}
