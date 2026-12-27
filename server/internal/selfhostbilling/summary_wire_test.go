package selfhostbilling

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// TestSummaryWireShape locks the summary payload to the frontend wire contract
// WorkspaceSubscriptionSummarySchema (packages/core/api/schemas.ts), which
// reads snake_case keys (Cloud's on-the-wire shape). A camelCase tag here would
// pass Go tests but fail the client's zod parse, so the billing page would
// render "unavailable" despite a 200 response.
func TestSummaryWireShape(t *testing.T) {
	ctx := context.Background()
	id := ws("44444444-4444-4444-4444-444444444444")
	store := newFakeStore()
	store.put(uuidToPG(id), wsSub("pro", 3, 4))
	store.putSlots(uuidToPG(id), 2, 1, 0)

	got, err := New(store).Summary(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{
		"entitlement", "billing_interval", "human_members", "seat_capacity",
		"cancel_at_period_end", "grace_until", "has_stripe_customer",
		"available_actions", "autopilot_addon", "plan_change", "scheduled_plan_change",
	} {
		if _, ok := root[key]; !ok {
			t.Errorf("missing top-level wire key %q", key)
		}
	}
	for _, key := range []string{
		"billingInterval", "humanMembers", "seatCapacity", "cancelAtPeriodEnd",
		"graceUntil", "hasStripeCustomer", "availableActions",
	} {
		if _, ok := root[key]; ok {
			t.Errorf("unexpected camelCase wire key %q", key)
		}
	}

	var ent map[string]json.RawMessage
	if err := json.Unmarshal(root["entitlement"], &ent); err != nil {
		t.Fatal(err)
	}
	if _, ok := ent["workspace_id"]; !ok {
		t.Error("missing entitlement.workspace_id")
	}
	if _, ok := ent["workspaceId"]; ok {
		t.Error("unexpected entitlement.workspaceId")
	}

	var limits map[string]json.RawMessage
	if err := json.Unmarshal(ent["limits"], &limits); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"autopilot_runs", "storage_bytes", "dashboard_history_days", "app_tool_calls"} {
		if _, ok := limits[key]; !ok {
			t.Errorf("missing limits.%s", key)
		}
	}
	if _, ok := limits["autopilotRuns"]; ok {
		t.Error("unexpected limits.autopilotRuns")
	}

	var sc map[string]json.RawMessage
	if err := json.Unmarshal(root["seat_capacity"], &sc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"purchased", "used", "reserved", "available", "overcommitted", "version", "pending_quantity"} {
		if _, ok := sc[key]; !ok {
			t.Errorf("missing seat_capacity.%s", key)
		}
	}
	// active_purchase is optional (not nullable) in the schema; the local
	// backend must omit it, not send null.
	if _, ok := sc["active_purchase"]; ok {
		t.Error("seat_capacity.active_purchase must be omitted when there is no purchase")
	}

	var aa map[string]json.RawMessage
	if err := json.Unmarshal(root["available_actions"], &aa); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"checkout", "portal", "purchase_seats", "change_plan", "check_plan_change",
		"cancel_scheduled_plan_change", "purchase_autopilot_runs", "start_trial",
	} {
		if _, ok := aa[key]; !ok {
			t.Errorf("missing available_actions.%s", key)
		}
	}
}

func TestSummaryLicenseWireShape(t *testing.T) {
	ctx := context.Background()
	id := ws("44444444-4444-4444-4444-444444444444")
	store := newFakeStore()
	sub := wsSub("pro", 3, 4)
	sub.LicenseID = pgtype.Text{String: "lic-1", Valid: true}
	sub.LicenseExpiresAt = pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true}
	sub.LicenseNote = pgtype.Text{String: "order-1", Valid: true}
	store.put(uuidToPG(id), sub)
	store.putSlots(uuidToPG(id), 2, 1, 0)

	got, err := New(store).Summary(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	var lic map[string]json.RawMessage
	if err := json.Unmarshal(root["license"], &lic); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "expires_at", "note"} {
		if _, ok := lic[key]; !ok {
			t.Errorf("missing license.%s", key)
		}
	}
	if _, ok := lic["expiresAt"]; ok {
		t.Error("unexpected license.expiresAt")
	}
}

func TestSummaryTrialWireShape(t *testing.T) {
	ctx := context.Background()
	id := ws("44444444-4444-4444-4444-444444444444")
	store := newFakeStore()
	sub := wsSub("pro", 2, 1)
	store.put(uuidToPG(id), sub)

	got, err := New(store).Summary(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Trial != nil {
		t.Fatalf("expected no trial for a subscription without trial_end_at, got %+v", got.Trial)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	// trial, plan_change and scheduled_plan_change are nullable on the wire.
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	if v, ok := root["trial"]; !ok || string(v) != "null" {
		t.Errorf("trial must serialize as null when absent, got %s", v)
	}
}
