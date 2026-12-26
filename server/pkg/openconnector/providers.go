package openconnector

import (
	"context"
	"net/http"
	"net/url"
)

// ProviderCategory is one catalog category of a provider.
type ProviderCategory struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// Provider mirrors the OpenConnector provider (service) descriptor returned by
// GET /v1/providers. `service` is the stable slug Multica uses as a toolkit
// slug; everything else is display metadata.
type Provider struct {
	Service     string             `json:"service"`
	DisplayName string             `json:"displayName"`
	IconURL     *string            `json:"iconUrl"`
	HomepageURL *string            `json:"homepageUrl"`
	Categories  []ProviderCategory `json:"categories"`
	Scenario    string             `json:"scenario"`
	AuthTypes   []string           `json:"authTypes"`
}

// PrimaryCategory returns the first category, or an empty struct.
func (p Provider) PrimaryCategory() ProviderCategory {
	if len(p.Categories) == 0 {
		return ProviderCategory{}
	}
	return p.Categories[0]
}

// ListProviders returns every provider in the catalog. OpenConnector ships
// 1700+ providers, so callers should cache the result; the list changes only
// when the catalog does.
func (c *Client) ListProviders(ctx context.Context) ([]Provider, error) {
	var out []Provider
	if err := c.do(c.newRequest(ctx), http.MethodGet, "/v1/providers", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetProviderSetup fetches the setup requirements for one provider
// (GET /v1/providers/{service}/setup). This is an administrator-scope
// endpoint, so it authenticates with the admin token.
type ProviderSetup struct {
	Service string           `json:"service"`
	Auth    []map[string]any `json:"auth"`
	OAuth   *map[string]any  `json:"oauthClient"`
}

// GetProviderSetup is a thin typed wrapper; the auth array is free-form
// because its shape varies per provider.
func (c *Client) GetProviderSetup(ctx context.Context, service string) (*ProviderSetup, error) {
	if service == "" {
		return nil, errServiceRequired("GetProviderSetup")
	}
	req, err := c.newAdminRequest(ctx)
	if err != nil {
		return nil, err
	}
	var out ProviderSetup
	if err := c.do(req, http.MethodGet, "/v1/providers/"+url.PathEscape(service)+"/setup", &out); err != nil {
		return nil, err
	}
	return &out, nil
}
