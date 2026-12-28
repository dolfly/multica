package openconnector

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

// Signed-state errors. The handler maps all of them to a generic
// "connect failed" redirect so a tampered/expired state never leaks which
// check failed.
var (
	// ErrStateMalformed is returned when the state token is not the expected
	// "<payload>.<sig>" base64url shape.
	ErrStateMalformed = errors.New("openconnector: state malformed")
	// ErrStateSignature is returned when the HMAC signature does not match.
	ErrStateSignature = errors.New("openconnector: state signature mismatch")
	// ErrStateExpired is returned when the state's exp claim is in the past.
	ErrStateExpired = errors.New("openconnector: state expired")
)

// stateClaims is the payload embedded in the signed connect-state. OpenConnector
// echoes it back on the callback (returnUri) verbatim, so it must carry
// everything the callback needs except the connectionRequestId, which is held
// server-side keyed by the state token (OpenConnector does not echo it).
type stateClaims struct {
	Service     string `json:"s"`
	ReturnTo    string `json:"r,omitempty"`
	Desktop     bool   `json:"d,omitempty"`
	Scope       string `json:"sc,omitempty"`
	WorkspaceID string `json:"w,omitempty"`
	OwnerUserID string `json:"o,omitempty"`
	ActorID     string `json:"a,omitempty"`
	Exp         int64  `json:"e"`
}

// SafeReturnPath reports whether p is a same-origin app path: absolute,
// not protocol-relative, without control characters, and short.
func SafeReturnPath(p string) bool {
	if p == "" || len(p) > 512 || !strings.HasPrefix(p, "/") {
		return false
	}
	if strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return false
		}
	}
	return true
}

// signState produces a URL-safe "<payload>.<sig>" token.
func signState(secret []byte, claims stateClaims) (string, error) {
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := signPayload(secret, payload)
	return payload + "." + sig, nil
}

// verifyState validates the signature and expiry of a token produced by
// signState and returns the embedded claims.
func verifyState(secret []byte, token string, now time.Time) (stateClaims, error) {
	payload, sig, found := strings.Cut(token, ".")
	if !found || payload == "" || sig == "" {
		return stateClaims{}, ErrStateMalformed
	}
	expected := signPayload(secret, payload)
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return stateClaims{}, ErrStateSignature
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return stateClaims{}, ErrStateMalformed
	}
	var claims stateClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return stateClaims{}, ErrStateMalformed
	}
	if now.Unix() > claims.Exp {
		return stateClaims{}, ErrStateExpired
	}
	return claims, nil
}

func signPayload(secret []byte, payload string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func urlQueryEscape(s string) string   { return url.QueryEscape(s) }
func urlValues() url.Values            { return url.Values{} }
func parseQuery(raw string) url.Values { q, _ := url.ParseQuery(raw); return q }
