package openconnector

import (
	"testing"
	"time"
)

func TestStateRoundTrip(t *testing.T) {
	secret := []byte("secret")
	now := time.Now()
	token, err := signState(secret, stateClaims{Service: "github", ReturnTo: "/issue/1", Desktop: true, Exp: now.Add(time.Hour).Unix()})
	if err != nil {
		t.Fatalf("signState: %v", err)
	}
	claims, err := verifyState(secret, token, now)
	if err != nil {
		t.Fatalf("verifyState: %v", err)
	}
	if claims.Service != "github" || claims.ReturnTo != "/issue/1" || !claims.Desktop {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestVerifyStateRejectsTamper(t *testing.T) {
	secret := []byte("secret")
	now := time.Now()
	token, _ := signState(secret, stateClaims{Service: "github", Exp: now.Add(time.Hour).Unix()})
	if _, err := verifyState(secret, token+"x", now); err != ErrStateSignature {
		t.Fatalf("expected signature error, got %v", err)
	}
	if _, err := verifyState([]byte("other"), token, now); err != ErrStateSignature {
		t.Fatalf("expected signature error for wrong secret, got %v", err)
	}
	if _, err := verifyState(secret, "not-a-token", now); err != ErrStateMalformed {
		t.Fatalf("expected malformed error, got %v", err)
	}
}

func TestVerifyStateExpired(t *testing.T) {
	secret := []byte("secret")
	now := time.Now()
	token, _ := signState(secret, stateClaims{Service: "github", Exp: now.Add(-time.Second).Unix()})
	if _, err := verifyState(secret, token, now); err != ErrStateExpired {
		t.Fatalf("expected expired error, got %v", err)
	}
}

func TestSafeReturnPath(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"/issue/1", true},
		{"/a?b=c", true},
		{"//evil", false},
		{"/\\evil", false},
		{"https://evil", false},
		{"/a\nb", false},
	}
	for _, c := range cases {
		if got := SafeReturnPath(c.in); got != c.want {
			t.Errorf("SafeReturnPath(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
