package openconnector

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
)

// APIError is the canonical error returned by the SDK when OpenConnector
// responds with a non-2xx status or a failure envelope.
//
// OpenConnector's failure shape (HTTP and envelope) is:
//
//	{"success": false, "message": "...", "data": null, "errorCode": "...", "meta": {...}}
//
// HTTPStatus is the transport status as observed locally; Message and
// ErrorCode mirror the failure envelope when one was returned. RawBody is
// preserved verbatim for debugging.
type APIError struct {
	HTTPStatus int    `json:"-"`
	Message    string `json:"message,omitempty"`
	ErrorCode  string `json:"errorCode,omitempty"`
	RawBody    []byte `json:"-"`
}

// Error implements error.
func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.HTTPStatus)
	}
	if e.ErrorCode != "" {
		return fmt.Sprintf("openconnector: %d %s (%s)", e.HTTPStatus, msg, e.ErrorCode)
	}
	return fmt.Sprintf("openconnector: %d %s", e.HTTPStatus, msg)
}

// IsNotFound reports whether the error is an HTTP 404 — useful for idempotent
// delete flows.
func (e *APIError) IsNotFound() bool { return e != nil && e.HTTPStatus == http.StatusNotFound }

// IsUnauthorized reports whether the error is an HTTP 401.
func (e *APIError) IsUnauthorized() bool {
	return e != nil && e.HTTPStatus == http.StatusUnauthorized
}

// IsRateLimited reports whether the error is an HTTP 429.
func (e *APIError) IsRateLimited() bool {
	return e != nil && e.HTTPStatus == http.StatusTooManyRequests
}

// parseAPIError decodes OpenConnector's failure envelope (or any non-2xx
// body). It handles both the runtime envelope shape and the administrator
// endpoints' `{"error":{"code","message"}}` shape. If the body is neither it
// returns an APIError carrying just HTTPStatus and RawBody.
func parseAPIError(status int, body []byte) *APIError {
	out := &APIError{HTTPStatus: status, RawBody: body}
	if len(body) == 0 {
		return out
	}
	var env struct {
		Success   bool   `json:"success"`
		Message   string `json:"message"`
		ErrorCode string `json:"errorCode"`
	}
	if err := json.Unmarshal(body, &env); err == nil && (env.Message != "" || env.ErrorCode != "") {
		out.Message = env.Message
		out.ErrorCode = env.ErrorCode
		return out
	}
	var admin struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &admin); err == nil {
		out.Message = admin.Error.Message
		out.ErrorCode = admin.Error.Code
	}
	return out
}

// jsonUnmarshal decodes with json.Number so integer IDs above 2^53 keep their
// exact value (a float64 would silently change the last digits).
func jsonUnmarshal(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}
