package openconnector

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

func errServiceRequired(method string) error {
	return errors.New("openconnector: " + method + ": service is required")
}

// ActionExecution is the execution metadata OpenConnector attaches to every
// action: which auth types it can run under and whether a credential is
// required.
type ActionExecution struct {
	LocallyExecutable bool     `json:"locallyExecutable"`
	CatalogOnly       bool     `json:"catalogOnly"`
	RequiredAuthTypes []string `json:"requiredAuthTypes"`
	AuthTypesSource   string   `json:"authTypesSource"`
	NoAuthRunnable    bool     `json:"noAuthRunnable"`
	NeedsCredential   bool     `json:"needsCredential"`
}

// ActionFollowUp names a suggested next action id.
type ActionFollowUp struct {
	ActionID string `json:"actionId"`
}

// Action mirrors OpenConnector's action definition. `id` is the stable
// `<service>.<name>` action id used to execute; `service` is the provider slug.
type Action struct {
	ID                  string           `json:"id"`
	Service             string           `json:"service"`
	Name                string           `json:"name"`
	Description         string           `json:"description"`
	OperationType       string           `json:"operationType"`
	RequiredScopes      []string         `json:"requiredScopes"`
	ProviderPermissions []string         `json:"providerPermissions"`
	InputSchema         map[string]any   `json:"inputSchema"`
	OutputSchema        map[string]any   `json:"outputSchema"`
	FollowUpActions     []ActionFollowUp `json:"followUpActions"`
	AsyncLifecycle      any              `json:"asyncLifecycle"`
	Execution           ActionExecution  `json:"execution"`
}

// ActionSearchResult is the compact action summary returned by
// GET /v1/actions/search.
type ActionSearchResult struct {
	ID            string         `json:"id"`
	Service       string         `json:"service"`
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	OperationType string         `json:"operationType"`
	Authenticated bool           `json:"authenticated"`
	InputSchema   map[string]any `json:"inputSchema"`
	OutputSchema  map[string]any `json:"outputSchema"`
}

// ListActions returns the actions of one provider. Passing an empty service
// returns the list of services with actions (each a bare `{service}` object),
// which callers rarely want; the Multica integration always filters by
// service.
func (c *Client) ListActions(ctx context.Context, service string) ([]Action, error) {
	path := "/v1/actions"
	if service != "" {
		path += "?service=" + url.QueryEscape(service)
	}
	var out []Action
	if err := c.do(c.newRequest(ctx), http.MethodGet, path, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetAction fetches one action definition by its `<service>.<name>` id.
func (c *Client) GetAction(ctx context.Context, actionID string) (*Action, error) {
	if actionID == "" {
		return nil, errors.New("openconnector: GetAction: actionID is required")
	}
	var out Action
	if err := c.do(c.newRequest(ctx), http.MethodGet, "/v1/actions/"+url.PathEscape(actionID), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SearchActions lists action search hits, optionally scoped to one service.
// limit is capped upstream at 50.
func (c *Client) SearchActions(ctx context.Context, query, service string, limit int) ([]ActionSearchResult, error) {
	q := url.Values{}
	q.Set("q", query)
	if service != "" {
		q.Set("service", service)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out []ActionSearchResult
	if err := c.do(c.newRequest(ctx), http.MethodGet, "/v1/actions/search?"+q.Encode(), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ExecuteActionRequest is the body of POST /v1/actions/{actionId}.
type ExecuteActionRequest struct {
	// Input is the structured action input, matching the action's inputSchema.
	Input map[string]any `json:"input"`
}

// ExecuteActionResult is the result of a successful action execution. The
// action output is in Data; the envelope meta carries executionId/actionId.
type ExecuteActionResult struct {
	Data map[string]any `json:"-"`
	Meta map[string]any `json:"-"`
}

// ExecuteAction runs an action by id. connectionID is the stable OpenConnector
// connection id (appId) to act as; it is sent as the x-oo-connector-app-id
// header. An empty connectionID selects the provider's default connection.
func (c *Client) ExecuteAction(ctx context.Context, actionID, connectionID string, input map[string]any) (*ExecuteActionResult, error) {
	if actionID == "" {
		return nil, errors.New("openconnector: ExecuteAction: actionID is required")
	}
	if input == nil {
		input = map[string]any{}
	}
	req := c.newRequest(ctx)
	if connectionID != "" {
		req = req.SetHeader("x-oo-connector-app-id", connectionID)
	}
	req = req.SetBody(ExecuteActionRequest{Input: input})

	// ExecuteAction needs both the decoded data and the meta, so decode the
	// envelope manually rather than through do.
	resp, err := req.Execute(http.MethodPost, "/v1/actions/"+url.PathEscape(actionID))
	if err != nil {
		return nil, err
	}
	if resp.IsError() {
		return nil, parseAPIError(resp.StatusCode(), resp.Body())
	}
	body := resp.Body()
	var env envelope
	if err := jsonUnmarshal(body, &env); err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, &APIError{HTTPStatus: resp.StatusCode(), Message: env.Message, ErrorCode: env.ErrorCode, RawBody: body}
	}
	data := map[string]any{}
	if len(env.Data) > 0 {
		if err := jsonUnmarshal(env.Data, &data); err != nil {
			return nil, err
		}
	}
	return &ExecuteActionResult{Data: data, Meta: env.Meta}, nil
}
