// Package selfhostlicense implements the self-hosted license codec (DO-757
// license mode). An operator with the deployment's MULTICA_LICENSE_TOKEN can
// issue a signed license string that an admin pastes into the Billing tab; the
// server decrypts it with the same token and records the contained plan/seat
// facts.
//
// Format: MULTICA-LIC1.<base64url(nonce || ciphertext)>.<base64url(tag)>.
// The payload is JSON, sealed with AES-256-GCM under key = SHA-256(token). The
// GCM auth tag both authenticates and detects tampering; the format prefix is
// used as additional authenticated data so a license cannot be replayed under
// a different format name.
package selfhostlicense

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// Prefix is the license format identifier, also the GCM additional
// authenticated data.
const Prefix = "MULTICA-LIC1"

// version is the only supported payload version.
const version = 1

// ErrInvalid reports a license that cannot be decrypted, authenticated, or
// structurally parsed. It deliberately does not distinguish "not a license"
// from "tampered license" so callers surface one readable message either way.
var ErrInvalid = errors.New("invalid license")

// License is the decrypted license payload. Field names are the wire contract
// and deliberately short to keep the base64 payload compact.
type License struct {
	Version   int        `json:"v"`
	LicenseID string     `json:"lic_id"`
	Plan      string     `json:"plan"`
	Seats     int32      `json:"seats"`
	Workspace string     `json:"ws,omitempty"`
	IssuedAt  time.Time  `json:"issued_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Note      string     `json:"note,omitempty"`
}

// Key derives the AES-256 key from the deployment token.
func Key(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Issue encrypts and signs a license for a workspace-agnostic deployment key.
// The caller owns validating the business fields (plan, seats); Issue only
// encodes. It is exported so tests and a future issuing CLI can mint licenses.
func Issue(key []byte, lic License) (string, error) {
	if len(key) == 0 {
		return "", errors.New("license key is empty")
	}
	lic.Version = version
	plaintext, err := json.Marshal(lic)
	if err != nil {
		return "", err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, plaintext, []byte(Prefix))
	// GCM appends the auth tag; split it so the wire keeps nonce+ciphertext
	// and tag as separate base64url fields.
	overhead := gcm.Overhead()
	ciphertext := sealed[:len(sealed)-overhead]
	tag := sealed[len(sealed)-overhead:]
	payload := make([]byte, 0, len(nonce)+len(ciphertext))
	payload = append(payload, nonce...)
	payload = append(payload, ciphertext...)
	return Prefix + "." + enc(payload) + "." + enc(tag), nil
}

// Parse decrypts and structurally validates a license. Business validation
// (plan enum, seat rules, workspace binding, expiry) is the caller's job.
func Parse(key []byte, encoded string) (License, error) {
	if len(key) == 0 {
		return License{}, ErrInvalid
	}
	parts := strings.Split(encoded, ".")
	if len(parts) != 3 || parts[0] != Prefix {
		return License{}, ErrInvalid
	}
	gcm, err := newGCM(key)
	if err != nil {
		return License{}, ErrInvalid
	}
	payload, err := dec(parts[1])
	if err != nil || len(payload) < gcm.NonceSize() {
		return License{}, ErrInvalid
	}
	tag, err := dec(parts[2])
	if err != nil || len(tag) != gcm.Overhead() {
		return License{}, ErrInvalid
	}
	nonce := payload[:gcm.NonceSize()]
	ciphertext := payload[gcm.NonceSize():]
	sealed := make([]byte, 0, len(ciphertext)+len(tag))
	sealed = append(sealed, ciphertext...)
	sealed = append(sealed, tag...)
	plaintext, err := gcm.Open(nil, nonce, sealed, []byte(Prefix))
	if err != nil {
		return License{}, ErrInvalid
	}
	var lic License
	if err := json.Unmarshal(plaintext, &lic); err != nil {
		return License{}, ErrInvalid
	}
	if lic.Version != version {
		return License{}, ErrInvalid
	}
	if lic.LicenseID == "" {
		return License{}, ErrInvalid
	}
	if lic.IssuedAt.IsZero() {
		return License{}, ErrInvalid
	}
	return lic, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func enc(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func dec(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}
