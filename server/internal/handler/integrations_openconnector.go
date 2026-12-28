package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	openconnector "github.com/multica-ai/multica/server/internal/integrations/openconnector"
	openconnectorsdk "github.com/multica-ai/multica/server/pkg/openconnector"
)

// OpenConnector integration handlers (DO-753). OpenConnector is single-tenant
// and self-hosted: connections are the administrator principal's, not one
// Multica user's, so these handlers carry no per-user scoping. The connect
// endpoints are session-gated (RequireHumanActor in the router); the callback
// is public for the same reason as Composio's — identity comes from the
// HMAC-signed `state` query param, not a session cookie. The whole block
// returns 403 when h.OpenConnector is nil (OPENCONNECTOR_* unset).

// OpenConnectorConnectInitRequest is the POST /connect/init body.
type OpenConnectorConnectInitRequest struct {
	Service  string `json:"service"`
	ReturnTo string `json:"return_to,omitempty"`
	Desktop  bool   `json:"desktop,omitempty"`
}

// OpenConnectorConnectInitResponse carries the provider authorization URL the
// frontend redirects the user to.
type OpenConnectorConnectInitResponse struct {
	RedirectURL string `json:"redirect_url"`
}

// OpenConnectorConnectionResponse is the wire shape for one connection.
type OpenConnectorConnectionResponse struct {
	ID          string `json:"id"`
	Service     string `json:"service"`
	Status      string `json:"status"`
	DisplayName string `json:"display_name"`
}

// OpenConnectorConnectAPIKeyRequest is the POST /connect/api-key body.
type OpenConnectorConnectAPIKeyRequest struct {
	Service string            `json:"service"`
	APIKey  string            `json:"api_key"`
	Extra   map[string]string `json:"extra,omitempty"`
}

// OpenConnectorProviderResponse is the wire shape for one connectable app.
type OpenConnectorProviderResponse struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Category      string `json:"category,omitempty"`
	Connectable   bool   `json:"connectable"`
	ConnectMethod string `json:"connect_method,omitempty"`
}

// OpenConnectorConnectInit starts an OAuth authorization for a provider and
// returns the authorization URL to redirect the browser to.
func (h *Handler) OpenConnectorConnectInit(w http.ResponseWriter, r *http.Request) {
	if h.OpenConnector == nil {
		writeFeatureDisabled(w, "openconnector_not_configured", "openconnector integration not configured")
		return
	}
	var req OpenConnectorConnectInitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Service) == "" {
		writeError(w, http.StatusBadRequest, "service is required")
		return
	}
	redirectURL, err := h.OpenConnector.BeginConnect(r.Context(), req.Service, req.ReturnTo, req.Desktop)
	if err != nil {
		// Surface a client-side rejection (e.g. an api_key-only provider that
		// cannot start an OAuth flow) as a 4xx with the connector's message
		// instead of swallowing every failure into a 502.
		if errors.Is(err, openconnector.ErrProviderNotSupported) {
			writeError(w, http.StatusBadRequest, "provider not supported")
			return
		}
		var apiErr *openconnectorsdk.APIError
		if errors.As(err, &apiErr) {
			status, msg := http.StatusBadRequest, apiErr.Message
			if apiErr.HTTPStatus >= 500 {
				status = http.StatusBadGateway
			}
			if msg == "" {
				msg = "openconnector rejected the connect request"
			}
			writeError(w, status, msg)
			return
		}
		writeError(w, http.StatusBadGateway, "failed to start openconnector connect")
		return
	}
	writeJSON(w, http.StatusOK, OpenConnectorConnectInitResponse{RedirectURL: redirectURL})
}

// OpenConnectorConnectAPIKey (POST
// /api/integrations/openconnector/connect/api-key) connects a key-typed
// provider with a member-supplied API key. Key providers cannot start an OAuth
// flow, so this is their only connect path inside Multica.
func (h *Handler) OpenConnectorConnectAPIKey(w http.ResponseWriter, r *http.Request) {
	if h.OpenConnector == nil {
		writeFeatureDisabled(w, "openconnector_not_configured", "openconnector integration not configured")
		return
	}
	var req OpenConnectorConnectAPIKeyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Service) == "" {
		writeError(w, http.StatusBadRequest, "service is required")
		return
	}
	if req.APIKey == "" {
		writeError(w, http.StatusBadRequest, "api_key is required")
		return
	}
	conn, err := h.OpenConnector.ConnectAPIKey(r.Context(), req.Service, req.APIKey, req.Extra)
	if err != nil {
		if errors.Is(err, openconnector.ErrProviderNotSupported) {
			writeError(w, http.StatusBadRequest, "provider not supported")
			return
		}
		var apiErr *openconnectorsdk.APIError
		if errors.As(err, &apiErr) {
			status, msg := http.StatusBadRequest, apiErr.Message
			if apiErr.HTTPStatus >= 500 {
				status = http.StatusBadGateway
			}
			if msg == "" {
				msg = "openconnector rejected the key"
			}
			writeError(w, status, msg)
			return
		}
		writeError(w, http.StatusBadGateway, "failed to connect openconnector provider with api key")
		return
	}
	writeJSON(w, http.StatusOK, OpenConnectorConnectionResponse{
		ID:          conn.ID,
		Service:     conn.Service,
		Status:      conn.Status,
		DisplayName: conn.DisplayName,
	})
}

// OpenConnectorCallback (GET /api/integrations/openconnector/callback) is the
// browser redirect target OpenConnector sends the user back to after the OAuth
// flow. Identity comes solely from the HMAC-signed `state` query param.
func (h *Handler) OpenConnectorCallback(w http.ResponseWriter, r *http.Request) {
	if h.OpenConnector == nil {
		writeFeatureDisabled(w, "openconnector_not_configured", "openconnector integration not configured")
		return
	}
	q := r.URL.Query()
	result, err := h.OpenConnector.CompleteCallback(r.Context(), q.Get("state"), q.Get("status"))
	if err != nil {
		// Every failure (tampered/expired state, non-success status, pending,
		// write error) collapses to the generic failure redirect.
		http.Redirect(w, r, h.OpenConnector.CallbackRedirect(result, false), http.StatusFound)
		return
	}
	http.Redirect(w, r, h.OpenConnector.CallbackRedirect(result, true), http.StatusFound)
}

// ListOpenConnectorProviders (GET /api/integrations/openconnector/providers)
// returns the connectable OpenConnector providers for the Settings UI.
func (h *Handler) ListOpenConnectorProviders(w http.ResponseWriter, r *http.Request) {
	if h.OpenConnector == nil {
		writeFeatureDisabled(w, "openconnector_not_configured", "openconnector integration not configured")
		return
	}
	apps, err := h.OpenConnector.ListApps(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to list openconnector providers")
		return
	}
	out := make([]OpenConnectorProviderResponse, 0, len(apps))
	for _, a := range apps {
		out = append(out, OpenConnectorProviderResponse{
			Slug:          a.Slug,
			Name:          a.Name,
			Category:      a.Category,
			Connectable:   a.Connectable,
			ConnectMethod: a.ConnectMethod,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// ListOpenConnectorConnections (GET /api/integrations/openconnector/connections)
// returns the active OpenConnector connections.
func (h *Handler) ListOpenConnectorConnections(w http.ResponseWriter, r *http.Request) {
	if h.OpenConnector == nil {
		writeFeatureDisabled(w, "openconnector_not_configured", "openconnector integration not configured")
		return
	}
	conns, err := h.OpenConnector.ListConnections(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list openconnector connections")
		return
	}
	out := make([]OpenConnectorConnectionResponse, 0, len(conns))
	for _, c := range conns {
		out = append(out, OpenConnectorConnectionResponse{
			ID:          c.ID,
			Service:     c.Service,
			Status:      c.Status,
			DisplayName: c.DisplayName,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// DeleteOpenConnectorConnection (DELETE
// /api/integrations/openconnector/connections/{service}) disconnects a
// provider, requesting remote token revocation.
func (h *Handler) DeleteOpenConnectorConnection(w http.ResponseWriter, r *http.Request) {
	if h.OpenConnector == nil {
		writeFeatureDisabled(w, "openconnector_not_configured", "openconnector integration not configured")
		return
	}
	err := h.OpenConnector.Disconnect(r.Context(), chi.URLParam(r, "service"), true)
	if err != nil {
		if errors.Is(err, openconnector.ErrConnectionNotFound) {
			writeError(w, http.StatusNotFound, "openconnector connection not found")
			return
		}
		writeError(w, http.StatusBadGateway, "failed to disconnect openconnector connection")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
