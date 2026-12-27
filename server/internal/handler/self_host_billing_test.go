package handler

// DO-755 rd_test supplemental coverage (TO). GO's PR ships package-level unit
// tests over fakes; these tests run the new self-hosted subscription surface
// end to end against a real Postgres: the sqlc upsert/select/delete queries,
// the summary shape, the license-management authorization, the Stripe
// endpoints' self-hosted answer, and the workspace-teardown cleanup.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/internal/entitlement"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/selfhostbilling"
	"github.com/multica-ai/multica/server/internal/selfhostlicense"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// testLicenseToken is the deployment token the license test surface is wired
// with. The license package's Issue/Parse round-trips against it.
const testLicenseToken = "test-license-token"

func issueTestLicense(t *testing.T, lic selfhostlicense.License) string {
	t.Helper()
	enc, err := selfhostlicense.Issue(selfhostlicense.Key(testLicenseToken), lic)
	if err != nil {
		t.Fatalf("issue license: %v", err)
	}
	return enc
}

// useSelfHostedBilling wires the local license backend into the shared
// handler the way cmd/server/router.go does for a flagged self-hosted
// deployment, and removes the workspace's subscription rows afterwards.
func useSelfHostedBilling(t *testing.T) *selfhostbilling.Service {
	t.Helper()
	local := selfhostbilling.New(db.New(testPool)).WithLicenseToken(testLicenseToken)

	prevSubs := testHandler.SelfHostedSubscriptions
	prevEntitlements := testHandler.Entitlements
	prevFeatures := testHandler.Features
	prevSeatCapacity := testHandler.SeatCapacity
	testHandler.SelfHostedSubscriptions = local
	testHandler.Entitlements = local
	testHandler.Features = local
	testHandler.SeatCapacity = local
	t.Cleanup(func() {
		testHandler.SelfHostedSubscriptions = prevSubs
		testHandler.Entitlements = prevEntitlements
		testHandler.Features = prevFeatures
		testHandler.SeatCapacity = prevSeatCapacity
		if _, err := testPool.Exec(context.Background(),
			`DELETE FROM workspace_subscription WHERE workspace_id = $1`, testWorkspaceID); err != nil {
			t.Errorf("cleanup workspace_subscription: %v", err)
		}
	})
	// The local backend serves only when the Cloud client is absent/disabled.
	useCloudProxy(t, &fakeCloudProxy{enabled: false})
	return local
}

func decodeSummary(t *testing.T, w *httptest.ResponseRecorder) selfhostbilling.Summary {
	t.Helper()
	var summary selfhostbilling.Summary
	if err := json.Unmarshal(w.Body.Bytes(), &summary); err != nil {
		t.Fatalf("decode summary: %v (body=%s)", err, w.Body.String())
	}
	return summary
}

func TestSelfHostedSubscriptionSummaryDisabledByDefaultFlag(t *testing.T) {
	useSelfHostedBilling(t)
	withFeatureFlag(t, testHandler, featureflags.BillingWorkspaceSubscriptions, false)

	req := withCloudSubscriptionWorkspace(newRequest(http.MethodGet, "/api/cloud-subscriptions/summary", nil), "member")
	w := httptest.NewRecorder()
	testHandler.GetSelfHostedWorkspaceSubscriptionSummary(w, req)

	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "workspace_subscriptions_disabled") {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestSelfHostedSubscriptionSummaryNotWiredFailsClosed(t *testing.T) {
	// Flag on but no local backend wired (e.g. startup with the flag off):
	// the registered route falls through to the Cloud proxy boundary, whose
	// historical fail-closed answer must be preserved exactly.
	withFeatureFlag(t, testHandler, featureflags.BillingWorkspaceSubscriptions, true)
	useCloudProxy(t, &fakeCloudProxy{enabled: false})

	req := withCloudSubscriptionWorkspace(newRequest(http.MethodGet, "/api/cloud-subscriptions/summary", nil), "member")
	w := httptest.NewRecorder()
	testHandler.GetCloudWorkspaceSubscriptionSummary(w, req)

	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "cloud_runtime_not_configured") {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestSelfHostedSubscriptionSummaryDefaultsToFreePlan(t *testing.T) {
	useSelfHostedBilling(t)
	withFeatureFlag(t, testHandler, featureflags.BillingWorkspaceSubscriptions, true)

	req := withCloudSubscriptionWorkspace(newRequest(http.MethodGet, "/api/cloud-subscriptions/summary", nil), "member")
	w := httptest.NewRecorder()
	testHandler.GetSelfHostedWorkspaceSubscriptionSummary(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	summary := decodeSummary(t, w)
	if summary.Entitlement.Plan != "free" || summary.Entitlement.Status != "inactive" {
		t.Fatalf("entitlement = %+v, want free/inactive", summary.Entitlement)
	}
	if summary.Entitlement.Seats != 0 || summary.Entitlement.Version != 0 {
		t.Fatalf("no subscription row must report seats=0 version=0, got %+v", summary.Entitlement)
	}
	if summary.Entitlement.Limits.AutopilotRuns.Mode != "unlimited" ||
		summary.Entitlement.Limits.AppToolCalls.Mode != "unlimited" {
		t.Fatalf("metered cloud budgets must stay unlimited self-hosted: %+v", summary.Entitlement.Limits)
	}
	if summary.Entitlement.Limits.StorageBytes == nil ||
		summary.Entitlement.Limits.StorageBytes.Mode != "limited" ||
		summary.Entitlement.Limits.StorageBytes.Limit == nil ||
		*summary.Entitlement.Limits.StorageBytes.Limit != int64(1<<30) {
		t.Fatalf("free plan storage limit = %+v, want limited 1 GiB", summary.Entitlement.Limits.StorageBytes)
	}
	if summary.SeatCapacity != nil {
		t.Fatalf("free plan must not report seat capacity, got %+v", summary.SeatCapacity)
	}
	actions := summary.AvailableActions
	if actions.Checkout || actions.Portal || actions.PurchaseSeats || actions.ChangePlan ||
		actions.CheckPlanChange || actions.CancelScheduledPlanChange || actions.PurchaseAutopilotRuns || actions.StartTrial {
		t.Fatalf("every Stripe action must be false self-hosted, got %+v", actions)
	}
	if summary.HumanMembers < 1 {
		t.Fatalf("humanMembers = %d, want at least the fixture owner", summary.HumanMembers)
	}
}

func TestSelfHostedSetLicenseLifecycle(t *testing.T) {
	useSelfHostedBilling(t)
	withFeatureFlag(t, testHandler, featureflags.BillingWorkspaceSubscriptions, true)

	put := func(role string, license string) *httptest.ResponseRecorder {
		req := withCloudSubscriptionWorkspace(newRequest(http.MethodPut, "/api/cloud-subscriptions/license", map[string]any{"license": license}), role)
		w := httptest.NewRecorder()
		testHandler.SetSelfHostedWorkspaceSubscription(w, req)
		return w
	}

	// Probe the workspace's real headcount first: the shared fixture's
	// membership depends on which other tests already ran in the shard.
	w := put("owner", issueTestLicense(t, selfhostlicense.License{LicenseID: "lic-probe", Plan: "pro", Seats: 100, IssuedAt: time.Now().UTC()}))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT probe status = %d, body = %s", w.Code, w.Body.String())
	}
	probe := decodeSummary(t, w)
	if probe.SeatCapacity == nil || probe.SeatCapacity.Used < 1 {
		t.Fatalf("probe seatCapacity = %+v, want at least the fixture owner", probe.SeatCapacity)
	}
	used := probe.SeatCapacity.Used

	w = put("owner", issueTestLicense(t, selfhostlicense.License{LicenseID: "lic-pro", Plan: "pro", Seats: int32(used + 2), IssuedAt: time.Now().UTC()}))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT pro status = %d, body = %s", w.Code, w.Body.String())
	}
	summary := decodeSummary(t, w)
	if summary.Entitlement.Plan != "pro" || summary.Entitlement.Status != "active" ||
		summary.Entitlement.Seats != int32(used+2) || summary.Entitlement.Version != 2 {
		t.Fatalf("entitlement after PUT = %+v, want pro/active seats=%d version=2", summary.Entitlement, used+2)
	}
	if summary.SeatCapacity == nil || summary.SeatCapacity.Purchased != used+2 ||
		summary.SeatCapacity.Used != used || summary.SeatCapacity.Available != 2 || summary.SeatCapacity.Overcommitted {
		t.Fatalf("seatCapacity = %+v, want purchased=%d used=%d available=2", summary.SeatCapacity, used+2, used)
	}

	// The read endpoint serves the recorded plan to a plain member.
	getReq := withCloudSubscriptionWorkspace(newRequest(http.MethodGet, "/api/cloud-subscriptions/summary", nil), "member")
	getW := httptest.NewRecorder()
	testHandler.GetSelfHostedWorkspaceSubscriptionSummary(getW, getReq)
	if got := decodeSummary(t, getW); got.Entitlement.Plan != "pro" || got.Entitlement.Seats != int32(used+2) {
		t.Fatalf("GET after PUT = %+v, want pro seats=%d", got.Entitlement, used+2)
	}

	// Downgrade to free: seats normalize to zero, version keeps bumping.
	w = put("admin", issueTestLicense(t, selfhostlicense.License{LicenseID: "lic-free", Plan: "free", Seats: 0, IssuedAt: time.Now().UTC()}))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT free status = %d, body = %s", w.Code, w.Body.String())
	}
	summary = decodeSummary(t, w)
	if summary.Entitlement.Plan != "free" || summary.Entitlement.Status != "inactive" ||
		summary.Entitlement.Seats != 0 || summary.Entitlement.Version != 3 {
		t.Fatalf("entitlement after downgrade = %+v, want free/inactive seats=0 version=3", summary.Entitlement)
	}
	if summary.SeatCapacity != nil {
		t.Fatalf("free plan must drop seat capacity, got %+v", summary.SeatCapacity)
	}
}

func TestSelfHostedSetLicenseValidation(t *testing.T) {
	useSelfHostedBilling(t)
	withFeatureFlag(t, testHandler, featureflags.BillingWorkspaceSubscriptions, true)

	put := func(role string, body map[string]any) *httptest.ResponseRecorder {
		req := withCloudSubscriptionWorkspace(newRequest(http.MethodPut, "/api/cloud-subscriptions/license", body), role)
		w := httptest.NewRecorder()
		testHandler.SetSelfHostedWorkspaceSubscription(w, req)
		return w
	}

	expired := time.Now().Add(-time.Hour).UTC()
	cases := []struct {
		name string
		body map[string]any
	}{
		{"missing license", map[string]any{}},
		{"invalid license", map[string]any{"license": "not-a-license"}},
		{"expired license", map[string]any{"license": issueTestLicense(t, selfhostlicense.License{LicenseID: "lic-exp", Plan: "pro", Seats: 2, IssuedAt: time.Now().Add(-2 * time.Hour).UTC(), ExpiresAt: &expired})}},
		{"unknown plan", map[string]any{"license": issueTestLicense(t, selfhostlicense.License{LicenseID: "lic-plan", Plan: "enterprise", Seats: 3, IssuedAt: time.Now().UTC()})}},
		{"paid plan without seats", map[string]any{"license": issueTestLicense(t, selfhostlicense.License{LicenseID: "lic-seats", Plan: "pro", Seats: 0, IssuedAt: time.Now().UTC()})}},
		{"negative seats", map[string]any{"license": issueTestLicense(t, selfhostlicense.License{LicenseID: "lic-neg", Plan: "pro", Seats: -1, IssuedAt: time.Now().UTC()})}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if w := put("owner", tc.body); w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
		})
	}

	t.Run("member cannot manage the license", func(t *testing.T) {
		license := issueTestLicense(t, selfhostlicense.License{LicenseID: "lic-mem", Plan: "pro", Seats: 3, IssuedAt: time.Now().UTC()})
		if w := put("member", map[string]any{"license": license}); w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
		}
	})
}

func TestSelfHostedStripeEndpointsAnswerNoStripe(t *testing.T) {
	useSelfHostedBilling(t)
	withFeatureFlag(t, testHandler, featureflags.BillingWorkspaceSubscriptions, true)

	cases := []struct {
		name   string
		method string
		path   string
		role   string
		body   map[string]any
		invoke func(http.ResponseWriter, *http.Request)
	}{
		{"prices", http.MethodGet, "/api/cloud-subscriptions/prices", "member", nil, testHandler.GetCloudWorkspaceSubscriptionPrices},
		{"checkout", http.MethodPost, "/api/cloud-subscriptions/checkout-sessions", "owner", map[string]any{"plan": "pro", "interval": "month", "idempotency_key": "do755-checkout-1"}, testHandler.CreateCloudWorkspaceSubscriptionCheckout},
		{"portal", http.MethodPost, "/api/cloud-subscriptions/portal-sessions", "owner", nil, testHandler.CreateCloudWorkspaceSubscriptionPortal},
		{"trial", http.MethodPost, "/api/cloud-subscriptions/trial", "owner", nil, testHandler.StartCloudWorkspaceSubscriptionTrial},
		{"seat reconcile", http.MethodPost, "/api/cloud-subscriptions/seats/reconcile", "admin", nil, testHandler.ReconcileCloudWorkspaceSubscriptionSeats},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := withCloudSubscriptionWorkspace(newRequest(tc.method, tc.path, tc.body), tc.role)
			if tc.name == "portal" {
				req.Header.Set(idempotencyKeyHeader, "do755-portal-1")
			}
			w := httptest.NewRecorder()
			tc.invoke(w, req)

			if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "self_hosted_no_stripe") {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestSelfHostedEntitlementFollowsRecordedPlan(t *testing.T) {
	local := useSelfHostedBilling(t)
	withFeatureFlag(t, testHandler, featureflags.BillingWorkspaceSubscriptions, true)
	ctx := context.Background()
	wsUUID := uuid.MustParse(testWorkspaceID)

	// No subscription row: the free plan enforces the member limit, forbids
	// guests, and locks every paid feature.
	d := local.Gate(ctx, wsUUID, entitlement.GateMembers)
	if d.Gate.Action != entitlement.ActionEnforce || d.Gate.Limit == nil || *d.Gate.Limit != 3 {
		t.Fatalf("free members gate = %+v, want enforce limit 3", d.Gate)
	}
	d = local.Gate(ctx, wsUUID, entitlement.GateGuestCount)
	if d.Gate.Action != entitlement.ActionEnforce || d.Gate.Limit == nil || *d.Gate.Limit != 0 {
		t.Fatalf("free guest-count gate = %+v, want enforce limit 0", d.Gate)
	}
	d = local.Gate(ctx, wsUUID, entitlement.GateStorageBytes)
	if d.Gate.Action != entitlement.ActionEnforce || d.Gate.Limit == nil || *d.Gate.Limit != 1<<30 {
		t.Fatalf("free storage gate = %+v, want enforce limit 1 GiB", d.Gate)
	}
	for _, feature := range entitlement.Features() {
		if f := local.Feature(ctx, wsUUID, feature); f.Action != entitlement.ActionEnforce {
			t.Fatalf("free plan must lock %s, got %+v", feature, f)
		}
	}

	// A recorded paid plan unseats the member and guest caps and unlocks
	// Business-tier features; Pro still locks the Business-only features and
	// its per-seat storage allowance stays enforced.
	if _, err := local.SetPlan(ctx, wsUUID, selfhostbilling.SetPlanParams{Plan: selfhostbilling.PlanPro, Seats: 2}); err != nil {
		t.Fatalf("SetPlan pro: %v", err)
	}
	for _, gate := range []entitlement.GateName{entitlement.GateMembers, entitlement.GateGuestCount} {
		if d := local.Gate(ctx, wsUUID, gate); d.Gate.Action != entitlement.ActionOff {
			t.Fatalf("pro %s gate = %+v, want off", gate, d.Gate)
		}
	}
	d = local.Gate(ctx, wsUUID, entitlement.GateStorageBytes)
	if d.Gate.Action != entitlement.ActionEnforce || d.Gate.Limit == nil || *d.Gate.Limit != 2*10<<30 {
		t.Fatalf("pro storage gate = %+v, want enforce limit 20 GiB (2 seats x 10 GiB)", d.Gate)
	}
	for _, feature := range []entitlement.FeatureName{
		entitlement.FeaturePrivateProjects, entitlement.FeatureGuests,
		entitlement.FeatureAgentInvocationMembers, entitlement.FeatureTeamAppAccounts,
		entitlement.FeatureSecretScanning,
	} {
		if f := local.Feature(ctx, wsUUID, feature); f.Action != entitlement.ActionEnforce {
			t.Fatalf("pro plan must lock %s, got %+v", feature, f)
		}
	}
	for _, feature := range []entitlement.FeatureName{
		entitlement.FeatureRuntimeMemberSharing, entitlement.FeatureSkillAccessMembers,
	} {
		if f := local.Feature(ctx, wsUUID, feature); f.Action != entitlement.ActionOff {
			t.Fatalf("pro plan must keep %s unlocked, got %+v", feature, f)
		}
	}

	// scale lifts the storage ceiling.
	if _, err := local.SetPlan(ctx, wsUUID, selfhostbilling.SetPlanParams{Plan: selfhostbilling.PlanScale, Seats: 2}); err != nil {
		t.Fatalf("SetPlan scale: %v", err)
	}
	if d := local.Gate(ctx, wsUUID, entitlement.GateStorageBytes); d.Gate.Action != entitlement.ActionOff {
		t.Fatalf("scale storage gate = %+v, want off", d.Gate)
	}
}

func TestSelfHostedSeatCapacityAgainstRealCounts(t *testing.T) {
	local := useSelfHostedBilling(t)
	withFeatureFlag(t, testHandler, featureflags.BillingWorkspaceSubscriptions, true)
	ctx := context.Background()
	wsUUID := uuid.MustParse(testWorkspaceID)

	// Free plan: seats are unmanaged, reservation always allowed.
	dec, err := local.ReserveInvitation(ctx, wsUUID, uuid.New(), time.Now().Add(time.Hour))
	if err != nil || dec.Managed || !dec.Allowed {
		t.Fatalf("free plan reservation = %+v, %v; want unmanaged allowed", dec, err)
	}

	// Measure the workspace's real headcount instead of assuming one: the
	// shared fixture's membership depends on which other tests already ran
	// in the shard.
	if _, err := local.SetPlan(ctx, wsUUID, selfhostbilling.SetPlanParams{Plan: selfhostbilling.PlanPro, Seats: 100}); err != nil {
		t.Fatalf("SetPlan pro seats=100: %v", err)
	}
	probe, err := local.Summary(ctx, wsUUID)
	if err != nil {
		t.Fatalf("probe summary: %v", err)
	}
	if probe.SeatCapacity == nil {
		t.Fatal("pro plan must report seat capacity")
	}
	used := probe.SeatCapacity.Used
	if used < 1 {
		t.Fatalf("fixture workspace has no active human members (used=%d)", used)
	}

	// Exactly as many purchased seats as active members is full.
	if _, err := local.SetPlan(ctx, wsUUID, selfhostbilling.SetPlanParams{Plan: selfhostbilling.PlanPro, Seats: int32(used)}); err != nil {
		t.Fatalf("SetPlan pro seats=%d: %v", used, err)
	}
	dec, err = local.ReserveInvitation(ctx, wsUUID, uuid.New(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if !dec.Managed || dec.Allowed || dec.Reason != "capacity_full" {
		t.Fatalf("full workspace reservation = %+v, want managed capacity_full", dec)
	}
	if dec.Capacity == nil || dec.Capacity.PurchasedSeats != used || dec.Capacity.UsedSeats != used {
		t.Fatalf("capacity = %+v, want purchased=%d used=%d", dec.Capacity, used, used)
	}

	if _, err := local.SetPlan(ctx, wsUUID, selfhostbilling.SetPlanParams{Plan: selfhostbilling.PlanPro, Seats: int32(used + 1)}); err != nil {
		t.Fatalf("SetPlan pro seats=%d: %v", used+1, err)
	}
	dec, err = local.ReserveInvitation(ctx, wsUUID, uuid.New(), time.Now().Add(time.Hour))
	if err != nil || !dec.Managed || !dec.Allowed {
		t.Fatalf("reservation with headroom = %+v, %v; want managed allowed", dec, err)
	}
}

func TestSelfHostedWorkspaceTeardownDeletesSubscriptionRow(t *testing.T) {
	local := useSelfHostedBilling(t)
	ctx := context.Background()

	slug := "selfhost-sub-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	wsID := dbfx.Workspace(t, "Self-hosted subscription teardown", slug)
	wsUUID := uuid.MustParse(wsID)
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM workspace_subscription WHERE workspace_id = $1`, wsID)
	})

	if _, err := local.SetPlan(ctx, wsUUID, selfhostbilling.SetPlanParams{Plan: selfhostbilling.PlanBusiness, Seats: 5}); err != nil {
		t.Fatalf("SetPlan: %v", err)
	}
	if err := testHandler.deleteWorkspaceData(ctx, parseUUID(wsID), testUserID); err != nil {
		t.Fatalf("delete workspace: %v", err)
	}
	var n int
	if err := testPool.QueryRow(ctx,
		`SELECT count(*) FROM workspace_subscription WHERE workspace_id = $1`, wsID).Scan(&n); err != nil {
		t.Fatalf("count subscription rows: %v", err)
	}
	if n != 0 {
		t.Fatalf("%d workspace_subscription row(s) survived the workspace teardown", n)
	}
}
