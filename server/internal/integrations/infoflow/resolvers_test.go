package infoflow

import (
	"context"
	"testing"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
	"github.com/multica-ai/multica/server/internal/integrations/channel/engine"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func TestInfoflowSessionRouting(t *testing.T) {
	msg := channel.InboundMessage{Source: channel.Source{ChatID: "g:42"}}
	key, config := infoflowSessionRouting(msg)
	if key != "g:42" {
		t.Errorf("binding key = %q, want g:42", key)
	}
	if config != nil {
		t.Errorf("binding config = %v, want nil", config)
	}
}

func TestNewInfoFlowResolverSet_RequiredFields(t *testing.T) {
	// A nil *db.Queries is fine here: we only assert the bundle is wired, not
	// that its resolvers can reach the database.
	set := NewInfoFlowResolverSet(nil, nil, nil, nil)
	if set.Installation == nil || set.Identity == nil || set.Dedup == nil ||
		set.Session == nil || set.Audit == nil {
		t.Fatalf("required resolvers missing: %+v", set)
	}
	if set.Media != nil {
		t.Errorf("Media = %v, want nil (no media resolver without object storage)", set.Media)
	}
	if set.OriginType != "infoflow_chat" {
		t.Errorf("OriginType = %q, want infoflow_chat", set.OriginType)
	}
	if set.Replier != nil {
		t.Errorf("Replier = %v, want nil", set.Replier)
	}
}

func TestDecodeRawEvent_Errors(t *testing.T) {
	if _, err := decodeRawEvent(channel.InboundMessage{Raw: []byte(`not-json`)}); err == nil {
		t.Error("expected an error for invalid raw")
	}
	if _, err := decodeRawEvent(channel.InboundMessage{Raw: []byte(`{"message_id":"m"}`)}); err == nil {
		t.Error("expected an error when app_id is missing")
	}
}

func TestGroupAddressingResolver(t *testing.T) {
	// The installation row is what tells the gate WHICH robot received the
	// message; the envelope only says who was named.
	withRobot := func(identity *robotIdentity) engine.ResolvedInstallation {
		cfg := installConfig{AppID: "appkey-B"}
		if identity != nil {
			cfg.Robot = identity
		}
		return engine.ResolvedInstallation{Platform: db.ChannelInstallation{Config: mustJSON(t, cfg)}}
	}
	envelope := func(t *testing.T, a *groupAddressing, addressed bool) channel.InboundMessage {
		t.Helper()
		msg := channel.InboundMessage{
			MessageID:      "m1",
			AddressedToBot: addressed,
			Source:         channel.Source{ChannelType: TypeInfoFlow, ChatID: "g:123", ChatType: channel.ChatTypeGroup},
			Raw:            mustJSON(t, rawEvent{AppID: "appkey-B", MessageID: "m1", Addressing: a}),
		}
		return msg
	}

	tests := []struct {
		name       string
		robot      *robotIdentity
		addressing *groupAddressing
		adapter    bool
		want       bool
		wantReason string
	}{
		{
			name:       "no addressing node keeps the adapter verdict (addressed)",
			robot:      &robotIdentity{AgentID: 77},
			addressing: nil,
			adapter:    true,
			want:       true,
			wantReason: "adapter_verdict",
		},
		{
			name:       "no addressing node keeps the adapter verdict (dropped)",
			robot:      &robotIdentity{AgentID: 77},
			addressing: nil,
			adapter:    false,
			want:       false,
			wantReason: "adapter_verdict",
		},
		{
			name:       "at all addresses every robot",
			robot:      &robotIdentity{AgentID: 77},
			addressing: &groupAddressing{AtAll: true},
			adapter:    false,
			want:       true,
			wantReason: "at_all",
		},
		{
			name:       "named agent is this robot",
			robot:      &robotIdentity{AgentID: 77},
			addressing: &groupAddressing{AtAgentIDs: []int64{12, 77}},
			adapter:    true,
			want:       true,
			wantReason: "at_agent_match",
		},
		{
			name:       "named agent is the other robot in the group",
			robot:      &robotIdentity{AgentID: 77},
			addressing: &groupAddressing{AtAgentIDs: []int64{12}},
			adapter:    true,
			want:       false,
			wantReason: "at_agent_miss",
		},
		{
			name:       "named user is this robot",
			robot:      &robotIdentity{UserIDs: []string{"bot-77"}},
			addressing: &groupAddressing{AtUserIDs: []string{"bot-77"}},
			adapter:    true,
			want:       true,
			wantReason: "at_user_match",
		},
		{
			name:       "named user is somebody else",
			robot:      &robotIdentity{UserIDs: []string{"bot-77"}},
			addressing: &groupAddressing{AtUserIDs: []string{"bot-12"}},
			adapter:    true,
			want:       false,
			wantReason: "at_user_miss",
		},
		{
			// "@botA @botB" where I am botB by uuap id and botA is another
			// agent: one hit in any namespace settles it.
			name:       "mixed namespace names me by user id",
			robot:      &robotIdentity{AgentID: 77, UserIDs: []string{"bot-77"}},
			addressing: &groupAddressing{AtAgentIDs: []int64{12}, AtUserIDs: []string{"bot-77"}},
			adapter:    true,
			want:       true,
			wantReason: "at_user_match",
		},
		{
			name:       "mixed namespace names me by agent id",
			robot:      &robotIdentity{AgentID: 77, UserIDs: []string{"bot-77"}},
			addressing: &groupAddressing{AtAgentIDs: []int64{77}, AtUserIDs: []string{"u-human"}},
			adapter:    true,
			want:       true,
			wantReason: "at_agent_match",
		},
		{
			name:       "every judged namespace names only others",
			robot:      &robotIdentity{AgentID: 77, UserIDs: []string{"bot-77"}},
			addressing: &groupAddressing{AtAgentIDs: []int64{12}, AtUserIDs: []string{"u-human"}},
			adapter:    true,
			want:       false,
			wantReason: "at_agent_miss",
		},
		{
			name:       "command targets this robot",
			robot:      &robotIdentity{AgentID: 77},
			addressing: &groupAddressing{CommandName: "triage", TargetAgentID: 77},
			adapter:    true,
			want:       true,
			wantReason: "command_target_match",
		},
		{
			name:       "command targets the other robot",
			robot:      &robotIdentity{AgentID: 77},
			addressing: &groupAddressing{CommandName: "triage", TargetAgentID: 12},
			adapter:    true,
			want:       false,
			wantReason: "command_target_miss",
		},
		{
			name:       "command without a target is addressed",
			robot:      &robotIdentity{AgentID: 77},
			addressing: &groupAddressing{CommandName: "triage"},
			adapter:    true,
			want:       true,
			wantReason: "command",
		},
		{
			name:       "named agent but unknown identity stays permissive",
			robot:      nil,
			addressing: &groupAddressing{AtAgentIDs: []int64{12}},
			adapter:    true,
			want:       true,
			wantReason: "addressed_without_identity",
		},
		{
			name:       "named user but unknown identity stays permissive",
			robot:      &robotIdentity{},
			addressing: &groupAddressing{AtUserIDs: []string{"bot-12"}},
			adapter:    true,
			want:       true,
			wantReason: "addressed_without_identity",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := groupAddressingResolver{}.GroupAddressedToBot(
				context.Background(), withRobot(tc.robot), envelope(t, tc.addressing, tc.adapter))
			if got != tc.want || reason != tc.wantReason {
				t.Errorf("GroupAddressedToBot() = %v, %q, want %v, %q", got, reason, tc.want, tc.wantReason)
			}
		})
	}
}

func TestGroupAddressingResolver_InvalidEnvelopeStaysPermissive(t *testing.T) {
	msg := channel.InboundMessage{
		AddressedToBot: true,
		Source:         channel.Source{ChannelType: TypeInfoFlow, ChatType: channel.ChatTypeGroup},
		Raw:            []byte(`not-json`),
	}
	got, reason := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), engine.ResolvedInstallation{}, msg)
	if !got || reason != "invalid_envelope" {
		t.Errorf("GroupAddressedToBot() = %v, %q, want true, invalid_envelope", got, reason)
	}
}

func TestRobotIdentityFromPlatform(t *testing.T) {
	if got := robotIdentityFromPlatform(nil); got.AgentID != 0 || len(got.UserIDs) != 0 {
		t.Errorf("robotIdentityFromPlatform(nil) = %+v, want zero", got)
	}
	inst := db.ChannelInstallation{Config: mustJSON(t, installConfig{
		AppID: "appkey-B",
		Robot: &robotIdentity{AgentID: 77, UserIDs: []string{"bot-77"}},
	})}
	got := robotIdentityFromPlatform(inst)
	if got.AgentID != 77 || len(got.UserIDs) != 1 || got.UserIDs[0] != "bot-77" {
		t.Errorf("robotIdentityFromPlatform() = %+v", got)
	}
	// A row written before the identity probe existed decodes to unknown.
	if got := robotIdentityFromPlatform(db.ChannelInstallation{Config: mustJSON(t, installConfig{AppID: "a"})}); got.AgentID != 0 {
		t.Errorf("robotIdentityFromPlatform(legacy row) = %+v, want zero", got)
	}
}

// Two robots in one group: the same forwarded message reaches both installations,
// and only the one the AT node names may produce a run.
func TestGroupAddressingResolver_TwoRobotsInOneGroup(t *testing.T) {
	payload := `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"g-1","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[77]},{"type":"TEXT","content":"@botA deploy?"}]}}`

	deliveries := []struct {
		name    string
		appKey  string
		robot   *robotIdentity
		address bool
		reason  string
	}{
		{name: "addressed robot", appKey: "appkey-A", robot: &robotIdentity{AgentID: 77}, address: true, reason: "at_agent_match"},
		{name: "other robot in the group", appKey: "appkey-B", robot: &robotIdentity{AgentID: 12}, address: false, reason: "at_agent_miss"},
	}
	for _, d := range deliveries {
		t.Run(d.name, func(t *testing.T) {
			msg, _, ok := inboundFromEventDetailed(d.appKey, eventFromPayload(t, payload))
			if !ok {
				t.Fatal("expected the forwarded message to reach the core")
			}
			inst := engine.ResolvedInstallation{Platform: db.ChannelInstallation{
				Config: mustJSON(t, installConfig{AppID: d.appKey, Robot: d.robot}),
			}}
			got, reason := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), inst, msg)
			if got != d.address || reason != d.reason {
				t.Errorf("GroupAddressedToBot() = %v, %q, want %v, %q", got, reason, d.address, d.reason)
			}
		})
	}
}
