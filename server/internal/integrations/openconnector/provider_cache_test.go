package openconnector

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	sdk "github.com/multica-ai/multica/server/pkg/openconnector"
)

// TO (DO-753 rd_test) supplementary cases: provider-catalog resilience and
// service-scoping guards the gateway's routing decisions depend on.

// flakyProviderSDK serves the catalog once, then fails every refresh.
type flakyProviderSDK struct {
	fakeSDK
	mu      sync.Mutex
	calls   int
	failErr error
}

func (f *flakyProviderSDK) ListProviders(ctx context.Context) ([]sdk.Provider, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.calls > 1 {
		return nil, f.failErr
	}
	return f.fakeSDK.ListProviders(ctx)
}

// TestProviderCatalogServesStaleCacheOnRefreshError pins the documented
// resilience behavior: after the first successful load, a failed refresh
// keeps serving the stale catalog instead of breaking app routing.
func TestProviderCatalogServesStaleCacheOnRefreshError(t *testing.T) {
	f := &flakyProviderSDK{failErr: errors.New("upstream down")}
	f.providers = []sdk.Provider{{Service: "github", DisplayName: "GitHub", AuthTypes: []string{"oauth2"}}}

	now := time.Now()
	svc, err := NewService(f, Config{
		StateSecret:     []byte("secret"),
		CallbackBaseURL: "https://api.multica.ai",
		Now:             func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	ctx := context.Background()

	if !svc.IsProvider(ctx, "github") {
		t.Fatal("expected github to be a provider on first load")
	}

	// Advance past the cache TTL: refreshes fail, but the stale catalog must
	// still answer. Note: a failed refresh does not extend the expiry, so
	// every later read retries the upstream once (self-healing, no backoff).
	now = now.Add(providerCacheTTL + time.Minute)
	if !svc.IsProvider(ctx, "github") {
		t.Fatal("expected stale catalog to keep serving after refresh failure")
	}
	if _, err := svc.ListApps(ctx); err != nil {
		t.Fatalf("ListApps with stale cache: %v", err)
	}
	f.mu.Lock()
	calls := f.calls
	f.mu.Unlock()
	if calls != 3 {
		t.Fatalf("ListProviders calls = %d, want 3 (load + one failed refresh per read)", calls)
	}
}

func TestIsProviderRejectsBlankAndNormalizesCase(t *testing.T) {
	f := &fakeSDK{providers: []sdk.Provider{{Service: "github", DisplayName: "GitHub"}}}
	svc := testService(t, f)
	ctx := context.Background()
	if svc.IsProvider(ctx, "") || svc.IsProvider(ctx, "   ") {
		t.Fatal("blank slug must not be a provider")
	}
	if !svc.IsProvider(ctx, " GitHub ") {
		t.Fatal("expected case/space-insensitive provider match")
	}
}

// TestGetToolRejectsCrossServiceAction pins the service scoping guard: an
// action id that exists but belongs to another provider must not resolve.
func TestGetToolRejectsCrossServiceAction(t *testing.T) {
	f := &fakeSDK{actions: map[string][]sdk.Action{
		"github": {{ID: "github.get_current_user", Service: "github", Name: "get_current_user"}},
	}}
	svc := testService(t, f)
	if _, err := svc.GetTool(context.Background(), "gitlab", "github.get_current_user"); err == nil {
		t.Fatal("expected cross-service GetTool to fail")
	}
	if _, err := svc.GetTool(context.Background(), " ", "github.get_current_user"); err == nil {
		t.Fatal("expected blank service to fail")
	}
}

// TestExecuteToolRejectsBlankService pins that a blank service never reaches
// the SDK (which would execute against an unknown provider).
func TestExecuteToolRejectsBlankService(t *testing.T) {
	f := &fakeSDK{}
	svc := testService(t, f)
	if _, err := svc.ExecuteTool(context.Background(), " ", "conn-1", "github.get_current_user", nil); err == nil {
		t.Fatal("expected blank service to fail")
	}
	if len(f.executed) != 0 {
		t.Fatalf("SDK must not be called, executed = %+v", f.executed)
	}
}
