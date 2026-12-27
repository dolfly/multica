package selfhostlicense

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestIssueAndParseRoundTrip(t *testing.T) {
	key := Key("test-token")
	expires := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	lic := License{
		LicenseID: "lic-1",
		Plan:      "pro",
		Seats:     5,
		IssuedAt:  time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
		ExpiresAt: &expires,
		Note:      "order-123",
	}
	encoded, err := Issue(key, lic)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	got, err := Parse(key, encoded)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.LicenseID != lic.LicenseID || got.Plan != lic.Plan || got.Seats != lic.Seats {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Fatalf("expiry mismatch: %+v", got.ExpiresAt)
	}
	if got.Note != lic.Note {
		t.Fatalf("note mismatch: %q", got.Note)
	}
}

func TestParseRejectsTamperAndWrongKey(t *testing.T) {
	key := Key("test-token")
	lic := License{LicenseID: "lic-1", Plan: "pro", Seats: 1, IssuedAt: time.Now().UTC()}
	encoded, err := Issue(key, lic)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	if _, err := Parse(Key("other-token"), encoded); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wrong key: got %v, want ErrInvalid", err)
	}
	// Corrupt the auth tag itself: decode it, flip one byte, re-encode. Flipping
	// the last base64url character is unreliable — the final char of a 16-byte
	// tag carries four ignored padding bits, so 'A'↔'B' can decode to the same
	// tag and GCM would still authenticate (flaky ~1 in 4 runs).
	parts := strings.Split(encoded, ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected encoded shape: %q", encoded)
	}
	tag, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode tag: %v", err)
	}
	if len(tag) == 0 {
		t.Fatal("empty tag")
	}
	tag[len(tag)-1] ^= 0x01
	parts[2] = base64.RawURLEncoding.EncodeToString(tag)
	if _, err := Parse(key, strings.Join(parts, ".")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("tampered: got %v, want ErrInvalid", err)
	}
	for name, in := range map[string]string{
		"empty":       "",
		"garbage":     "not-a-license",
		"bad prefix":  "MULTICA-LIC2." + encoded[len("MULTICA-LIC1."):],
		"wrong parts": "MULTICA-LIC1.abc",
	} {
		if _, err := Parse(key, in); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: got %v, want ErrInvalid", name, err)
		}
	}
}

func TestParseRejectsMissingRequiredFields(t *testing.T) {
	key := Key("test-token")
	base := License{LicenseID: "lic-1", Plan: "pro", Seats: 1, IssuedAt: time.Now().UTC()}

	// Missing license id.
	noID := base
	noID.LicenseID = ""
	if enc, err := Issue(key, noID); err != nil {
		t.Fatalf("Issue: %v", err)
	} else if _, err := Parse(key, enc); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing lic_id: got %v, want ErrInvalid", err)
	}

	// Missing issued_at (zero time).
	noIssued := base
	noIssued.IssuedAt = time.Time{}
	if enc, err := Issue(key, noIssued); err != nil {
		t.Fatalf("Issue: %v", err)
	} else if _, err := Parse(key, enc); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing issued_at: got %v, want ErrInvalid", err)
	}
}

func TestParseRejectsEmptyKey(t *testing.T) {
	if _, err := Parse(nil, "MULTICA-LIC1.abc.def"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("got %v, want ErrInvalid", err)
	}
	if _, err := Issue(nil, License{LicenseID: "x"}); err == nil {
		t.Fatal("Issue with empty key should fail")
	}
}
