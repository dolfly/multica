// Package openconnector is a small, standalone Go SDK for the OpenConnector
// (oomol-lab/open-connector) runtime HTTP API.
//
// OpenConnector exposes provider Actions through its `/v1/*` runtime API and
// an MCP endpoint. This package wraps the REST surface the Multica Connected
// Apps integration needs: provider discovery, action discovery and execution,
// and the connection (OAuth / API-key) lifecycle.
//
// It is intentionally self-contained — its only third-party dependency is
// github.com/go-resty/resty/v2, and it imports no other Multica package, so it
// can be reused elsewhere or extracted into its own module unchanged.
//
// Every `/v1/*` response uses a uniform JSON envelope:
//
//	{"success": true, "message": "OK", "data": {...}, "meta": {...}}
//	{"success": false, "message": "...", "data": null, "errorCode": "...", "meta": {...}}
//
// The client unwraps that envelope: on success it decodes `data` into the
// typed result; on failure it returns an *APIError carrying the transport
// status, errorCode, and message.
//
// Authentication is bearer-based. The runtime token (an `oct_…` persistent
// runtime token) authenticates the runtime endpoints (`/v1/providers`,
// `/v1/actions…`, `/v1/health`); the administrator token authenticates the
// connection-management endpoints (`/v1/connections…`,
// `/v1/connection-requests…`, `/api/connections…`). OpenConnector keeps the
// two scopes separate, so both tokens are configured independently.
package openconnector
