package openconnector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
)

// DefaultUserAgent is sent on every request unless overridden via [Options.UserAgent].
const DefaultUserAgent = "multica-openconnector-go/0.1"

// DefaultTimeout is the per-request timeout applied to the underlying resty
// client when [Options.Timeout] is zero.
const DefaultTimeout = 30 * time.Second

// Options configures a [Client]. RuntimeToken is required; AdminToken is
// required only for the connection-management methods.
type Options struct {
	// RuntimeToken is the OpenConnector runtime token (an `oct_…` persistent
	// token) sent as `Authorization: Bearer <RuntimeToken>` on the runtime
	// endpoints (`/v1/providers`, `/v1/actions…`, `/v1/health`). Required.
	RuntimeToken string

	// AdminToken is the OpenConnector administrator token
	// (`OOMOL_CONNECT_ADMIN_TOKEN`), sent on the connection-management
	// endpoints (`/v1/connections…`, `/v1/connection-requests…`,
	// `/api/connections…`). Required only for connect / disconnect / list.
	AdminToken string

	// BaseURL is the OpenConnector runtime origin (e.g.
	// "http://192.168.144.126:8330"). Required — OpenConnector is always
	// self-hosted, so there is no SaaS default.
	BaseURL string

	// UserAgent overrides the User-Agent header. Defaults to [DefaultUserAgent].
	UserAgent string

	// Timeout is the per-request timeout. Zero means [DefaultTimeout].
	// A negative value disables the timeout entirely.
	Timeout time.Duration

	// HTTPClient lets callers inject a custom *http.Client, adopted in full
	// via resty.NewWithClient. If both this client's Timeout and
	// [Options.Timeout] are set, [Options.Timeout] wins.
	HTTPClient *http.Client

	// RetryCount is the number of retries resty performs on transient
	// failures. Zero means no retries.
	RetryCount int

	// RetryWaitTime is the base delay between retries when RetryCount > 0.
	RetryWaitTime time.Duration
}

// Client is the OpenConnector REST client. It is safe for concurrent use.
type Client struct {
	rc           *resty.Client
	baseURL      string
	runtimeToken string
	adminToken   string
	userAgent    string
}

// NewClient constructs a Client from [Options]. It returns an error when the
// options are obviously broken (empty runtime token, empty or malformed base
// URL).
func NewClient(opts Options) (*Client, error) {
	if strings.TrimSpace(opts.RuntimeToken) == "" {
		return nil, errors.New("openconnector: RuntimeToken is required")
	}
	if strings.TrimSpace(opts.BaseURL) == "" {
		return nil, errors.New("openconnector: BaseURL is required")
	}

	baseURL := opts.BaseURL
	if _, err := url.Parse(baseURL); err != nil {
		return nil, fmt.Errorf("openconnector: invalid BaseURL %q: %w", baseURL, err)
	}
	baseURL = strings.TrimRight(baseURL, "/")

	ua := opts.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}

	timeout := opts.Timeout
	switch {
	case timeout == 0:
		timeout = DefaultTimeout
	case timeout < 0:
		timeout = 0 // resty treats 0 as "no timeout"
	}

	rc := newRestyClient(opts.HTTPClient).
		SetBaseURL(baseURL).
		SetHeader("Content-Type", "application/json").
		SetHeader("Accept", "application/json").
		SetHeader("User-Agent", ua).
		SetTimeout(timeout)

	if opts.RetryCount > 0 {
		rc = rc.SetRetryCount(opts.RetryCount)
		if opts.RetryWaitTime > 0 {
			rc = rc.SetRetryWaitTime(opts.RetryWaitTime)
		}
	}

	return &Client{
		rc:           rc,
		baseURL:      baseURL,
		runtimeToken: strings.TrimSpace(opts.RuntimeToken),
		adminToken:   strings.TrimSpace(opts.AdminToken),
		userAgent:    ua,
	}, nil
}

// newRestyClient constructs a resty.Client honoring an injected *http.Client
// in full when one is provided.
func newRestyClient(hc *http.Client) *resty.Client {
	if hc != nil {
		return resty.NewWithClient(hc)
	}
	return resty.New()
}

// BaseURL returns the resolved API root after defaulting.
func (c *Client) BaseURL() string { return c.baseURL }

// HasAdminToken reports whether an administrator token is configured, which is
// required for the connection-management endpoints.
func (c *Client) HasAdminToken() bool { return c.adminToken != "" }

// newRequest returns a resty.Request bound to the given context, authenticated
// with the runtime token by default.
func (c *Client) newRequest(ctx context.Context) *resty.Request {
	return c.rc.R().SetContext(ctx).SetHeader("Authorization", "Bearer "+c.runtimeToken)
}

// newAdminRequest returns a resty.Request authenticated with the admin token.
// It errors at call time when no admin token is configured, so callers get a
// clear failure rather than a 401 from the upstream.
func (c *Client) newAdminRequest(ctx context.Context) (*resty.Request, error) {
	if c.adminToken == "" {
		return nil, errors.New("openconnector: AdminToken is required for connection management")
	}
	return c.rc.R().SetContext(ctx).SetHeader("Authorization", "Bearer "+c.adminToken), nil
}

// envelope is the uniform OpenConnector response wrapper for the runtime API.
type envelope struct {
	Success   bool            `json:"success"`
	Message   string          `json:"message"`
	Data      json.RawMessage `json:"data"`
	ErrorCode string          `json:"errorCode"`
	Meta      map[string]any  `json:"meta"`
}

// do executes a request against the runtime API and decodes the `data` field
// of the success envelope into out. out may be nil when the caller only cares
// about success. On a failure envelope or non-2xx status it returns *APIError.
func (c *Client) do(req *resty.Request, method, path string, out any) error {
	resp, err := req.Execute(method, path)
	if err != nil {
		return fmt.Errorf("openconnector: %s %s: %w", method, path, err)
	}
	if resp.IsError() {
		return parseAPIError(resp.StatusCode(), resp.Body())
	}
	body := resp.Body()
	env := envelope{}
	if err := jsonUnmarshal(body, &env); err != nil {
		return fmt.Errorf("openconnector: %s %s: decode envelope: %w", method, path, err)
	}
	if !env.Success {
		return &APIError{
			HTTPStatus: resp.StatusCode(),
			Message:    env.Message,
			ErrorCode:  env.ErrorCode,
			RawBody:    body,
		}
	}
	if out != nil {
		// `data` may be an object or an array; decode it straight into the
		// caller's type (json.Number preserved by jsonUnmarshal).
		if err := jsonUnmarshal(env.Data, out); err != nil {
			return fmt.Errorf("openconnector: %s %s: decode data: %w", method, path, err)
		}
	}
	return nil
}
