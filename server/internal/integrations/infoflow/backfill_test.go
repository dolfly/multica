package infoflow

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

func TestBackfillRobotIdentity(t *testing.T) {
	ctx := context.Background()
	id := mustUUID(t, "aaaaaaaa-0000-0000-0000-000000000001")
	logger := discardLogger()
	creds := credentials{AppKey: "appkey", AppSecret: "secret"}

	t.Run("nil persist is a no-op", func(t *testing.T) {
		probed := false
		backfillRobotIdentity(ctx, nil, channel.Config{ID: id, Raw: []byte(`{}`)}, creds, logger,
			func(context.Context, string, string, string) *robotIdentity {
				probed = true
				return &robotIdentity{AgentID: 1}
			})
		if probed {
			t.Fatal("probe ran despite a nil persist hook")
		}
	})

	t.Run("complete identity skips probe and persist", func(t *testing.T) {
		raw := mustJSON(t, installConfig{AppID: "appkey", Robot: &robotIdentity{AgentID: 77, ImID: 4100000001}})
		probed, persisted := false, false
		backfillRobotIdentity(ctx, func(context.Context, pgtype.UUID, []byte) error { persisted = true; return nil },
			channel.Config{ID: id, Raw: raw}, creds, logger,
			func(context.Context, string, string, string) *robotIdentity {
				probed = true
				return &robotIdentity{AgentID: 99}
			})
		if probed || persisted {
			t.Fatalf("complete identity still probed/persisted: probed=%v persisted=%v", probed, persisted)
		}
	})

	t.Run("partial identity (agentId only) re-probes for imId", func(t *testing.T) {
		// Round-2 rows were backfilled with agentId but no imId; they must
		// re-probe so the IM id lands and the FORWARD-copy gate can judge
		// "robotid == my imId".
		raw := mustJSON(t, installConfig{AppID: "appkey", Robot: &robotIdentity{AgentID: 77}})
		probed := false
		backfillRobotIdentity(ctx, func(context.Context, pgtype.UUID, []byte) error { return nil },
			channel.Config{ID: id, Raw: raw}, creds, logger,
			func(context.Context, string, string, string) *robotIdentity {
				probed = true
				return &robotIdentity{AgentID: 77, ImID: 4100000001}
			})
		if !probed {
			t.Fatal("partial identity did not re-probe")
		}
	})

	t.Run("missing identity is probed and persisted", func(t *testing.T) {
		raw := mustJSON(t, installConfig{AppID: "appkey"})
		var gotID pgtype.UUID
		var gotJSON []byte
		backfillRobotIdentity(ctx, func(_ context.Context, installationID pgtype.UUID, robotJSON []byte) error {
			gotID, gotJSON = installationID, robotJSON
			return nil
		}, channel.Config{ID: id, Raw: raw}, creds, logger,
			func(context.Context, string, string, string) *robotIdentity {
				return &robotIdentity{AgentID: 43120, UserIDs: []string{"u-43120"}}
			})
		if gotID != id {
			t.Fatalf("persisted id = %v, want %v", gotID, id)
		}
		var probed robotIdentity
		if err := json.Unmarshal(gotJSON, &probed); err != nil {
			t.Fatalf("persisted robot JSON %s: %v", gotJSON, err)
		}
		if probed.AgentID != 43120 || len(probed.UserIDs) != 1 || probed.UserIDs[0] != "u-43120" {
			t.Fatalf("persisted robot = %+v, want agent 43120 / [u-43120]", probed)
		}
	})

	t.Run("failed probe does not persist", func(t *testing.T) {
		raw := mustJSON(t, installConfig{AppID: "appkey"})
		persisted := false
		backfillRobotIdentity(ctx, func(context.Context, pgtype.UUID, []byte) error { persisted = true; return nil },
			channel.Config{ID: id, Raw: raw}, creds, logger,
			func(context.Context, string, string, string) *robotIdentity { return nil })
		if persisted {
			t.Fatal("persist ran after a failed probe")
		}
	})

	t.Run("persist error is swallowed", func(t *testing.T) {
		raw := mustJSON(t, installConfig{AppID: "appkey"})
		// Must not panic or propagate; the build continues.
		backfillRobotIdentity(ctx, func(context.Context, pgtype.UUID, []byte) error { return context.Canceled },
			channel.Config{ID: id, Raw: raw}, creds, logger,
			func(context.Context, string, string, string) *robotIdentity { return &robotIdentity{AgentID: 1} })
	})
}
