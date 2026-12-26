package openconnector

import (
	"net/url"
	"strings"
	"testing"
)

// TO (DO-753 rd_test) supplementary cases: CallbackRedirect is the
// open-redirect boundary of the connect flow — pin its URL building for the
// success/failure, desktop/web, and unsafe-returnTo shapes.

func TestCallbackRedirect(t *testing.T) {
	newSvc := func(t *testing.T, frontend string) *Service {
		t.Helper()
		svc, err := NewService(&fakeSDK{}, Config{
			StateSecret:     []byte("secret"),
			CallbackBaseURL: "https://api.multica.ai",
			FrontendBaseURL: frontend,
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		return svc
	}

	t.Run("web success with returnTo keeps path and marks connected", func(t *testing.T) {
		svc := newSvc(t, "https://multica.ai")
		got := svc.CallbackRedirect(CallbackResult{Service: "github", ReturnTo: "/settings?tab=apps"}, true)
		u, err := url.Parse(got)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if u.Host != "multica.ai" || u.Path != "/settings" {
			t.Fatalf("redirect = %q", got)
		}
		q := u.Query()
		if q.Get("tab") != "apps" || q.Get("app_connected") != "github" {
			t.Fatalf("query = %q", u.RawQuery)
		}
	})

	t.Run("web failure without returnTo falls back to settings error", func(t *testing.T) {
		svc := newSvc(t, "https://multica.ai")
		got := svc.CallbackRedirect(CallbackResult{Service: "github"}, false)
		u, _ := url.Parse(got)
		if u.Path != "/settings" || u.Query().Get("error") != "openconnector_connect_failed" {
			t.Fatalf("redirect = %q", got)
		}
	})

	t.Run("desktop success goes to the apps return page", func(t *testing.T) {
		svc := newSvc(t, "https://multica.ai")
		got := svc.CallbackRedirect(CallbackResult{Service: "github", Desktop: true, ReturnTo: "/settings"}, true)
		u, _ := url.Parse(got)
		q := u.Query()
		if u.Path != "/apps/return" || q.Get("app_connected") != "github" || q.Get("return_to") != "/settings" {
			t.Fatalf("redirect = %q", got)
		}
	})

	t.Run("protocol-relative returnTo is rejected on both branches", func(t *testing.T) {
		svc := newSvc(t, "https://multica.ai")
		got := svc.CallbackRedirect(CallbackResult{Service: "github", ReturnTo: "//evil.example.com/phish"}, true)
		if strings.Contains(got, "evil.example.com") {
			t.Fatalf("open redirect leaked: %q", got)
		}
		got = svc.CallbackRedirect(CallbackResult{Service: "github", Desktop: true, ReturnTo: "//evil.example.com/phish"}, true)
		if strings.Contains(got, "evil.example.com") {
			t.Fatalf("open redirect leaked (desktop): %q", got)
		}
	})

	t.Run("empty frontend base yields site-relative redirect", func(t *testing.T) {
		svc := newSvc(t, "")
		got := svc.CallbackRedirect(CallbackResult{Service: "github", ReturnTo: "/settings"}, true)
		if !strings.HasPrefix(got, "/settings?") {
			t.Fatalf("redirect = %q", got)
		}
	})
}
