// Package openconnector is the business-integration glue between Multica and
// the standalone OpenConnector SDK (server/pkg/openconnector). It owns Multica
// semantics: the signed-state connect handshake, the OAuth request↔connection
// resolution, and the dispatch helpers the Connected Apps gateway uses to list
// providers, list actions, and execute them.
//
// It composes *sdk.Client through the SDK interface so tests can drop in a
// fake. OpenConnector is single-tenant and is itself the source of truth for
// connections: this service reads connection state live from GET /v1/connections
// and carries the scope/owner attribution of a connect handshake in the signed
// state. The Connected Apps service owns the local DB mirror
// (openconnector_connection), written from the attribution this service returns.
package openconnector

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	sdk "github.com/multica-ai/multica/server/pkg/openconnector"
)

// Service-level errors surfaced to the handler layer.
var (
	// ErrProviderNotSupported is returned by BeginConnect when the requested
	// service is not a known OpenConnector provider.
	ErrProviderNotSupported = errors.New("openconnector: provider not supported")
	// ErrConnectNotSuccessful is returned by CompleteCallback when the OAuth
	// authorization did not produce a committed connection.
	ErrConnectNotSuccessful = errors.New("openconnector: connection was not successful")
	// ErrConnectionNotFound is returned by Disconnect / resolve when the
	// service has no active connection.
	ErrConnectionNotFound = errors.New("openconnector: connection not found")
	// ErrConnectPending is returned by CompleteCallback when the request is
	// still in flight (the callback arrived before the connection committed).
	ErrConnectPending = errors.New("openconnector: connection still pending")
)

// defaultStateTTL bounds how long a connect handshake may sit between
// BeginConnect and the OpenConnector callback.
const defaultStateTTL = 5 * time.Minute

// providerCacheTTL bounds how long the provider catalog is reused.
const providerCacheTTL = 5 * time.Minute

// callbackPath is the API path OpenConnector redirects the browser back to.
const callbackPath = "/api/integrations/openconnector/callback"

// SDK is the subset of *sdk.Client the service depends on. Declared as an
// interface so tests can inject a fake. *sdk.Client satisfies it.
type SDK interface {
	ListProviders(ctx context.Context) ([]sdk.Provider, error)
	ListActions(ctx context.Context, service string) ([]sdk.Action, error)
	GetAction(ctx context.Context, actionID string) (*sdk.Action, error)
	ExecuteAction(ctx context.Context, actionID, connectionID string, input map[string]any) (*sdk.ExecuteActionResult, error)
	ListConnections(ctx context.Context) ([]sdk.Connection, error)
	StartConnectionRequest(ctx context.Context, in sdk.StartConnectionRequestInput) (*sdk.ConnectionRequestStart, error)
	GetConnectionRequest(ctx context.Context, requestID string) (*sdk.ConnectionRequest, error)
	ConnectWithAPIKey(ctx context.Context, in sdk.ConnectWithAPIKeyInput) (*sdk.Connection, error)
	Disconnect(ctx context.Context, service string, revoke bool) error
}

// Config configures a Service.
type Config struct {
	// StateSecret signs the connect-state HMAC. Required (non-empty).
	StateSecret []byte
	// CallbackBaseURL is the absolute, public base URL of THIS API, with no
	// trailing slash. The OpenConnector callback URL is built as
	// CallbackBaseURL + callbackPath. Required.
	CallbackBaseURL string
	// FrontendBaseURL is the web app base used to build the post-callback
	// browser redirect. May be empty, in which case CallbackRedirect returns a
	// site-relative path.
	FrontendBaseURL string
	// StateTTL overrides the default connect-state lifetime.
	StateTTL time.Duration
	// Now is overridable for deterministic tests. Nil uses time.Now.
	Now func() time.Time
}

// pendingConnect records an in-flight OAuth authorization keyed by the signed
// state token OpenConnector echoes back on the callback.
type pendingConnect struct {
	connectionRequestID string
	service             string
	exp                 time.Time
}

// Service is the OpenConnector business-integration service.
type Service struct {
	sdk         SDK
	secret      []byte
	callbackURL string
	frontendURL string
	stateTTL    time.Duration
	now         func() time.Time

	// pending maps a signed state token to the OpenConnector connection
	// request it started, because OpenConnector's callback (returnUri) echoes
	// status/service but NOT the connectionRequestId. Bounded by StateTTL.
	pendingMu sync.Mutex
	pending   map[string]pendingConnect

	// providersCache holds the provider catalog between refreshes.
	providersMu  sync.Mutex
	providers    []sdk.Provider
	providersExp time.Time
}

// NewService validates its inputs and returns a ready Service.
func NewService(client SDK, cfg Config) (*Service, error) {
	if client == nil {
		return nil, errors.New("openconnector: SDK client is required")
	}
	if len(cfg.StateSecret) == 0 {
		return nil, errors.New("openconnector: StateSecret is required")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.CallbackBaseURL), "/")
	if base == "" {
		return nil, errors.New("openconnector: CallbackBaseURL is required")
	}
	ttl := cfg.StateTTL
	if ttl <= 0 {
		ttl = defaultStateTTL
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		sdk:         client,
		secret:      cfg.StateSecret,
		callbackURL: base + callbackPath,
		frontendURL: strings.TrimRight(strings.TrimSpace(cfg.FrontendBaseURL), "/"),
		stateTTL:    ttl,
		now:         now,
		pending:     make(map[string]pendingConnect),
	}, nil
}

// Scope values for a connection's authorization scope in Multica's unified
// Connected Apps model (DO-762): the workspace's team account, or a member's
// personal account. They match connectedapps.ScopeTeam / ScopePersonal.
const (
	ScopeTeam     = "team"
	ScopePersonal = "personal"
)

// Attribution names where an OpenConnector connection belongs once connected:
// the workspace's team account, or a member's personal account. It is carried
// in the signed connect-state so the public OAuth callback can write the
// connection's local mirror without a session.
type Attribution struct {
	Scope       string // ScopeTeam | ScopePersonal
	WorkspaceID string // always set
	OwnerUserID string // set for ScopePersonal
	ActorID     string // the member who connected it
}

// BeginConnect validates the service, starts an OpenConnector OAuth
// authorization request, and returns the authorization URL the caller should
// redirect the user's browser to. attr is sealed into the signed state so the
// callback knows which scope and owner the connection belongs to.
func (s *Service) BeginConnect(ctx context.Context, service, returnTo string, desktop bool, attr Attribution) (string, error) {
	slug := normalizeService(service)
	if slug == "" {
		return "", ErrProviderNotSupported
	}
	if !SafeReturnPath(returnTo) {
		returnTo = ""
	}

	claims := stateClaims{
		Service:     slug,
		ReturnTo:    returnTo,
		Desktop:     desktop,
		Scope:       attr.Scope,
		WorkspaceID: attr.WorkspaceID,
		OwnerUserID: attr.OwnerUserID,
		ActorID:     attr.ActorID,
		Exp:         s.now().Add(s.stateTTL).Unix(),
	}
	state, err := signState(s.secret, claims)
	if err != nil {
		return "", fmt.Errorf("openconnector: sign state: %w", err)
	}

	callbackURL := s.callbackURL + "?state=" + urlQueryEscape(state)
	resp, err := s.sdk.StartConnectionRequest(ctx, sdk.StartConnectionRequestInput{
		Service:   slug,
		ReturnURI: callbackURL,
	})
	if err != nil {
		return "", fmt.Errorf("openconnector: start connection request: %w", err)
	}

	s.pendingMu.Lock()
	s.pending[state] = pendingConnect{
		connectionRequestID: resp.ConnectionRequestID,
		service:             slug,
		exp:                 s.now().Add(s.stateTTL),
	}
	s.sweepPendingLocked()
	s.pendingMu.Unlock()

	return resp.AuthorizationURL, nil
}

// CallbackResult is what CompleteCallback returns to the handler.
type CallbackResult struct {
	Service      string
	ReturnTo     string
	Desktop      bool
	ConnectionID string
	// Attribution is the scope/owner the connect handshake was started with,
	// recovered from the signed state so the handler can write the mirror.
	Attribution Attribution
}

// CompleteCallback verifies the signed state and resolves the OAuth
// authorization into a committed connection id.
func (s *Service) CompleteCallback(ctx context.Context, state, status string) (CallbackResult, error) {
	claims, err := verifyState(s.secret, state, s.now())
	if err != nil {
		return CallbackResult{}, err
	}
	result := CallbackResult{
		Service:  claims.Service,
		ReturnTo: claims.ReturnTo,
		Desktop:  claims.Desktop,
		Attribution: Attribution{
			Scope:       claims.Scope,
			WorkspaceID: claims.WorkspaceID,
			OwnerUserID: claims.OwnerUserID,
			ActorID:     claims.ActorID,
		},
	}
	if !strings.EqualFold(strings.TrimSpace(status), "success") {
		return result, ErrConnectNotSuccessful
	}

	s.pendingMu.Lock()
	pend, ok := s.pending[state]
	delete(s.pending, state)
	s.pendingMu.Unlock()
	if !ok {
		return result, fmt.Errorf("openconnector: unknown connect state")
	}
	if pend.service != claims.Service {
		return result, fmt.Errorf("openconnector: connect state service mismatch")
	}

	req, err := s.sdk.GetConnectionRequest(ctx, pend.connectionRequestID)
	if err != nil {
		return result, fmt.Errorf("openconnector: poll connection request: %w", err)
	}
	switch req.Status {
	case sdk.ConnectionRequestConnected:
		if req.AppID == nil || *req.AppID == "" {
			return result, ErrConnectNotSuccessful
		}
		result.ConnectionID = *req.AppID
		return result, nil
	case sdk.ConnectionRequestFailed, sdk.ConnectionRequestExpired:
		return result, ErrConnectNotSuccessful
	default:
		return result, ErrConnectPending
	}
}

// sweepPendingLocked drops expired pending entries. Callers must hold pendingMu.
func (s *Service) sweepPendingLocked() {
	now := s.now()
	for token, p := range s.pending {
		if now.After(p.exp) {
			delete(s.pending, token)
		}
	}
}

// CallbackRedirect builds the browser redirect target for the callback handler.
func (s *Service) CallbackRedirect(result CallbackResult, success bool) string {
	if result.Desktop {
		q := urlValues()
		if success {
			q.Set("app_connected", result.Service)
		} else if result.Service != "" {
			q.Set("app_connect_error", result.Service)
		} else {
			q.Set("error", "openconnector_connect_failed")
		}
		if result.ReturnTo != "" && SafeReturnPath(result.ReturnTo) {
			q.Set("return_to", result.ReturnTo)
		}
		return s.frontendURL + "/apps/return?" + q.Encode()
	}
	if result.ReturnTo != "" && SafeReturnPath(result.ReturnTo) {
		path, rawQuery, _ := strings.Cut(result.ReturnTo, "?")
		q := parseQuery(rawQuery)
		if success {
			q.Set("app_connected", result.Service)
		} else {
			q.Set("app_connect_error", result.Service)
		}
		return s.frontendURL + path + "?" + q.Encode()
	}
	q := urlValues()
	q.Set("tab", "apps")
	if success {
		q.Set("connected", result.Service)
	} else {
		q.Set("error", "openconnector_connect_failed")
	}
	return s.frontendURL + "/settings?" + q.Encode()
}

// ConnectAPIKey connects a key-typed provider with a member-supplied API key
// (POST /v1/connections/{service}/connect/api-key) and returns the resulting
// connection. Key providers cannot start an OAuth flow, so this is the only
// path Multica can take for them without sending the member to the
// OpenConnector console.
func (s *Service) ConnectAPIKey(ctx context.Context, service, apiKey string, extra map[string]string) (ConnectionView, error) {
	slug := normalizeService(service)
	if slug == "" {
		return ConnectionView{}, ErrProviderNotSupported
	}
	conn, err := s.sdk.ConnectWithAPIKey(ctx, sdk.ConnectWithAPIKeyInput{
		Service: slug,
		APIKey:  apiKey,
		Extra:   extra,
	})
	if err != nil {
		return ConnectionView{}, err
	}
	return connectionToView(*conn), nil
}

func connectionToView(c sdk.Connection) ConnectionView {
	return ConnectionView{
		ID:          c.ID,
		Service:     c.Service,
		Status:      c.Status,
		DisplayName: c.DisplayName,
	}
}

// ConnectionView is the API-facing view of one OpenConnector connection.
type ConnectionView struct {
	ID          string `json:"id"`
	Service     string `json:"service"`
	Status      string `json:"status"`
	DisplayName string `json:"display_name"`
}

// ListConnections returns every active OpenConnector connection.
func (s *Service) ListConnections(ctx context.Context) ([]ConnectionView, error) {
	conns, err := s.sdk.ListConnections(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ConnectionView, 0, len(conns))
	for _, c := range conns {
		out = append(out, connectionToView(c))
	}
	return out, nil
}

// ResolveAccount finds the active connection for a service, used by the
// gateway to determine connect status and to execute actions.
func (s *Service) ResolveAccount(ctx context.Context, service string) (sdk.Connection, error) {
	slug := normalizeService(service)
	conns, err := s.sdk.ListConnections(ctx)
	if err != nil {
		return sdk.Connection{}, err
	}
	for _, c := range conns {
		if normalizeService(c.Service) == slug && c.IsActive() {
			return c, nil
		}
	}
	return sdk.Connection{}, ErrConnectionNotFound
}

// Disconnect removes the stored credential for a service, requesting remote
// token revocation when revoke is true.
func (s *Service) Disconnect(ctx context.Context, service string, revoke bool) error {
	slug := normalizeService(service)
	if slug == "" {
		return ErrConnectionNotFound
	}
	if _, err := s.ResolveAccount(ctx, slug); err != nil {
		return ErrConnectionNotFound
	}
	return s.sdk.Disconnect(ctx, slug, revoke)
}

// AppView is the gateway-facing view of one OpenConnector provider.
type AppView struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Category      string `json:"category,omitempty"`
	Connectable   bool   `json:"connectable"`
	ConnectMethod string `json:"connect_method,omitempty"`
}

// Connect methods for a provider.
const (
	ConnectOAuth = "oauth"
	ConnectKey   = "key"
)

// ListApps returns every OpenConnector provider as a connectable app.
func (s *Service) ListApps(ctx context.Context) ([]AppView, error) {
	providers, err := s.providerCatalog(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AppView, 0, len(providers))
	for _, p := range providers {
		slug := normalizeService(p.Service)
		if slug == "" {
			continue
		}
		method := ConnectOAuth
		if !hasAuthType(p.AuthTypes, "oauth2", "oauth_grant") {
			method = ConnectKey
		}
		out = append(out, AppView{
			Slug:          slug,
			Name:          p.DisplayName,
			Category:      p.PrimaryCategory().DisplayName,
			Connectable:   true,
			ConnectMethod: method,
		})
	}
	return out, nil
}

// IsProvider reports whether slug is an OpenConnector provider. It reads the
// cached catalog, refreshing it on TTL.
func (s *Service) IsProvider(ctx context.Context, slug string) bool {
	slug = normalizeService(slug)
	if slug == "" {
		return false
	}
	providers, err := s.providerCatalog(ctx)
	if err != nil {
		return false
	}
	for _, p := range providers {
		if normalizeService(p.Service) == slug {
			return true
		}
	}
	return false
}

// Tool is the gateway-facing view of one OpenConnector action.
type Tool struct {
	Slug            string         `json:"slug"` // action id, e.g. github.get_current_user
	Name            string         `json:"name"`
	Description     string         `json:"description"`
	InputParameters map[string]any `json:"input_parameters"`
	OperationType   string         `json:"-"` // read | write | …
	Service         string         `json:"-"`
}

// ListTools returns the actions of one service as gateway tools.
func (s *Service) ListTools(ctx context.Context, service string) ([]Tool, error) {
	slug := normalizeService(service)
	if slug == "" {
		return nil, nil
	}
	actions, err := s.sdk.ListActions(ctx, slug)
	if err != nil {
		return nil, err
	}
	out := make([]Tool, 0, len(actions))
	for _, a := range actions {
		out = append(out, actionToTool(a))
	}
	return out, nil
}

// GetTool fetches one action by id, scoped to service for the gateway.
func (s *Service) GetTool(ctx context.Context, service, actionID string) (*Tool, error) {
	slug := normalizeService(service)
	if slug == "" {
		return nil, fmt.Errorf("openconnector: unknown service")
	}
	action, err := s.sdk.GetAction(ctx, actionID)
	if err != nil {
		return nil, err
	}
	if normalizeService(action.Service) != slug {
		return nil, fmt.Errorf("openconnector: action %q does not belong to service %q", actionID, slug)
	}
	t := actionToTool(*action)
	return &t, nil
}

// ExecuteTool runs an action and returns its result data. It returns
// (nil, nil) data shape as an empty map on no output.
func (s *Service) ExecuteTool(ctx context.Context, service, connectionID, actionID string, args map[string]any) (map[string]any, error) {
	slug := normalizeService(service)
	if slug == "" {
		return nil, fmt.Errorf("openconnector: unknown service")
	}
	res, err := s.sdk.ExecuteAction(ctx, actionID, connectionID, args)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return map[string]any{}, nil
	}
	return res.Data, nil
}

func actionToTool(a sdk.Action) Tool {
	return Tool{
		Slug:            a.ID,
		Name:            a.Name,
		Description:     a.Description,
		InputParameters: a.InputSchema,
		OperationType:   a.OperationType,
		Service:         a.Service,
	}
}

func (s *Service) providerCatalog(ctx context.Context) ([]sdk.Provider, error) {
	s.providersMu.Lock()
	defer s.providersMu.Unlock()
	if s.providers != nil && s.now().Before(s.providersExp) {
		return s.providers, nil
	}
	providers, err := s.sdk.ListProviders(ctx)
	if err != nil {
		if s.providers != nil {
			return s.providers, nil
		}
		return nil, fmt.Errorf("openconnector: list providers: %w", err)
	}
	s.providers = providers
	s.providersExp = s.now().Add(providerCacheTTL)
	return providers, nil
}

func hasAuthType(types []string, wants ...string) bool {
	for _, have := range types {
		for _, want := range wants {
			if strings.EqualFold(strings.TrimSpace(have), want) {
				return true
			}
		}
	}
	return false
}

func normalizeService(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
