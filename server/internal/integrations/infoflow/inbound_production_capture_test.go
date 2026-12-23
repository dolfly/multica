package infoflow

// rd_test round 2 (DO-712) — independent tests authored by TO.
// PO's rd_verify critique of round 1: every adapter fixture was a synthetic
// payload hand-written to the DOCUMENTED contract; no live-captured payload
// ever ran through the parser, which is exactly why the defect shipped.
// These tests therefore use PO's verbatim production captures (from the
// rd_verify send-back, fetched read-only via the platform's own API) as the
// ground truth, plus the production two-bot scenario and the backfill
// write→read round trip that self-heals the gate.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
	"github.com/multica-ai/multica/server/internal/integrations/channel/engine"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// Verbatim production captures (PO, 2026-12-23, NAS 126 group g:13851200).
// message.content is embedded exactly as the platform returned it.
const (
	// dolfly @见著 (agentId 43120) + question — a REAL at produced by the
	// member picker: at block + ext.mentions.
	captureJianzhuContent = `{"blocks":[{"agentId":43120,"robotName":"见著","type":"at"},{"text":" 你在做什么呢？项目现在什么进度了","type":"text"}]}`
	captureJianzhuExt     = `{"mentions":[{"agentId":43120}]}`
	// dolfly @DO (agentId 56936) + 测试 — real at to the OTHER bot.
	captureDOContent = `{"blocks":[{"agentId":56936,"robotName":"DO","type":"at"},{"text":" 测试","type":"text"}]}`
	captureDOExt     = `{"mentions":[{"agentId":56936}]}`
	// dolfly typed "@mika " as plain text — NOT an at, must never trigger.
	capturePlainTextContent = `{"blocks":[{"text":"@mika ","type":"text"}]}`
	capturePlainTextExt     = `{"mentions":[]}`
)

func liveGroupEvent(t *testing.T, messageID, content, ext string) string {
	t.Helper()
	return `{
		"groupid":13851200,
		"eventtype":"ALL_MESSAGE_FORWARD",
		"message":{
			"header":{"msgtype":"text","messageid":"` + messageID + `","fromuserid":"dolfly"},
			"content":` + content + `,
			"ext":` + ext + `
		}
	}`
}

func installationWithRobot(t *testing.T, agentID int64) engine.ResolvedInstallation {
	t.Helper()
	return engine.ResolvedInstallation{
		Platform: db.ChannelInstallation{Config: mustJSON(t, installConfig{AppID: "appkey-B", Robot: &robotIdentity{AgentID: agentID}})},
	}
}

// TestProductionCapture_AtJianzhuAddressed runs the verbatim @见著 capture
// (content as the OBJECT form the forward stream carries) end to end.
func TestProductionCapture_AtJianzhuAddressed(t *testing.T) {
	var got channel.InboundMessage
	ch := &infoflowChannel{
		appKey:  "appkey-B",
		creds:   credentials{AppKey: "appkey-B", AppSecret: "secret"},
		logger:  discardLogger(),
		history: newGroupHistoryBuffer(10, 0, nil),
		handler: func(_ context.Context, msg channel.InboundMessage) error { got = msg; return nil },
	}

	raw := liveGroupEvent(t, "1885324839334562346", captureJianzhuContent, captureJianzhuExt)
	if err := ch.onEvent(context.Background(), eventFromPayload(t, raw)); err != nil {
		t.Fatalf("onEvent: %v", err)
	}
	if !got.AddressedToBot {
		t.Fatal("the verbatim production @见著 capture is still judged not addressed — defect A unfixed")
	}
	// The AT block must not leak into the text; the live "text" key must be read.
	if got.Text != "你在做什么呢？项目现在什么进度了" {
		t.Fatalf("text = %q, want the live text part, trimmed, without the mention", got.Text)
	}
	if got.CommandText != got.Text {
		t.Fatalf("CommandText = %q, want same as Text (no prefix stripping on a live at)", got.CommandText)
	}
}

// TestProductionCapture_AtJianzhuContentAsString is the same capture with
// message.content transported as a JSON STRING (the other live encoding).
func TestProductionCapture_AtJianzhuContentAsString(t *testing.T) {
	encoded, err := json.Marshal(captureJianzhuContent) // object -> quoted string
	if err != nil {
		t.Fatal(err)
	}
	payload := payloadFromJSON(t, liveGroupEvent(t, "1885324839334562346", string(encoded), captureJianzhuExt))
	a := extractGroupAddressing(payload)
	if a == nil || !containsInt64(a.AtAgentIDs, 43120) {
		t.Fatalf("string-encoded content: addressing = %+v, want agent 43120", a)
	}
	if got := extractText(payload, true); got != "你在做什么呢？项目现在什么进度了" {
		t.Fatalf("string-encoded content: text = %q", got)
	}
}

// TestProductionCapture_PlainTextMentionNeverTriggers pins the negative half:
// dolfly's typed "@mika " (no at block, empty mentions) must stay not
// addressed even though the text starts with @.
func TestProductionCapture_PlainTextMentionNeverTriggers(t *testing.T) {
	payload := payloadFromJSON(t, liveGroupEvent(t, "1885324905125366315", capturePlainTextContent, capturePlainTextExt))
	if a := extractGroupAddressing(payload); a != nil {
		t.Fatalf("typed @mika produced addressing %+v — a plain-text mention must never trigger", a)
	}
	if got := extractText(payload, true); got != "@mika" {
		t.Fatalf("text = %q, want the typed text preserved (trimmed)", got)
	}
}

// TestProductionCapture_TwoBotsOneMention is the production failure PO
// predicted: the group hosts TWO multica bots (见著 43120, DO 56936). One real
// @见著 message must trigger 见著's installation and be dropped by DO's
// installation — otherwise both bots wake and answer each other.
func TestProductionCapture_TwoBotsOneMention(t *testing.T) {
	raw := liveGroupEvent(t, "1885324839334562346", captureJianzhuContent, captureJianzhuExt)
	payload := payloadFromJSON(t, raw)
	a := extractGroupAddressing(payload)
	if a == nil {
		t.Fatal("capture not parsed")
	}
	msg := channel.InboundMessage{
		MessageID:      "1885324839334562346",
		AddressedToBot: true, // adapter verdict (identity unknown at parse time)
		Source:         channel.Source{ChannelType: TypeInfoFlow, ChatID: "g:13851200", ChatType: channel.ChatTypeGroup},
		Raw:            mustJSON(t, rawEvent{AppID: "appkey-B", MessageID: "1885324839334562346", Addressing: a}),
	}

	triggered, reason := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), installationWithRobot(t, 43120), msg)
	if !triggered || reason != "at_agent_match" {
		t.Fatalf("见著's installation: (%v, %q), want (true, at_agent_match)", triggered, reason)
	}

	dropped, reason := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), installationWithRobot(t, 56936), msg)
	if dropped || reason != "at_agent_miss" {
		t.Fatalf("DO's installation: (%v, %q), want (false, at_agent_miss) — double-trigger still possible", dropped, reason)
	}
}

// TestProductionCapture_MentionsOnlyAddressing covers the redundant-authority
// path: an event whose blocks carry NO at part but whose ext.mentions names
// the agent is still addressed, and the resolver can judge it.
func TestProductionCapture_MentionsOnlyAddressing(t *testing.T) {
	payload := payloadFromJSON(t, liveGroupEvent(t, "m-mentions-only",
		`{"blocks":[{"text":"hello","type":"text"}]}`,
		`{"mentions":[{"agentId":43120}]}`))
	a := extractGroupAddressing(payload)
	if a == nil || !containsInt64(a.AtAgentIDs, 43120) {
		t.Fatalf("mentions-only: addressing = %+v, want agent 43120 from ext.mentions", a)
	}
}

// TestGroupMessageParts_LegacyAndLiveUnion: one message carrying BOTH the
// documented body shape and the live content.blocks — text comes from the
// higher-priority body, addressing is the UNION (deduplicated) of both.
func TestGroupMessageParts_LegacyAndLiveUnion(t *testing.T) {
	payload := payloadFromJSON(t, `{
		"groupid":1,
		"eventtype":"MESSAGE_RECEIVE",
		"message":{
			"header":{"msgtype":"text","messageid":"m-union","fromuserid":"u1"},
			"body":[
				{"type":"AT","atall":false,"atagentids":[43120]},
				{"type":"TEXT","content":"legacy text"}
			],
			"content":{"blocks":[
				{"agentId":43120,"robotName":"见著","type":"at"},
				{"agentId":56936,"robotName":"DO","type":"at"},
				{"text":"live text","type":"text"}
			]},
			"ext":{"mentions":[{"agentId":43120},{"agentId":56936}]}
		}
	}`)

	if got := extractText(payload, true); got != "legacy text" {
		t.Fatalf("text = %q, want the documented body to win over content.blocks", got)
	}
	a := extractGroupAddressing(payload)
	if a == nil {
		t.Fatal("addressing not parsed")
	}
	if len(a.AtAgentIDs) != 2 || !containsInt64(a.AtAgentIDs, 43120) || !containsInt64(a.AtAgentIDs, 56936) {
		t.Fatalf("AtAgentIDs = %v, want the deduplicated union [43120 56936]", a.AtAgentIDs)
	}
}

// TestParseRobotIdentity_DeepNestingAndTermination pushes the recursive
// unwrap past the observed two envelopes and through hostile shapes; every
// case must terminate.
func TestParseRobotIdentity_DeepNestingAndTermination(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int64 // 0 = nil identity
	}{
		{"three envelopes", `{"code":"ok","data":{"more":1,"data":{"data":{"agentId":56936,"name":"DO"}}}}`, 56936},
		{"identity beside envelope", `{"data":{"agentId":43120}}`, 43120},
		{"data is a string", `{"data":"not-an-object"}`, 0},
		{"data is null", `{"data":null}`, 0},
		{"data is an array", `{"data":[1,2]}`, 0},
		{"envelope chain ends unknown", `{"data":{"data":{"unrelated":true}}}`, 0},
		{"documented single envelope", `{"data":{"agentId":7,"userId":"u7"}}`, 7},
		{"bare body, no envelope", `{"agentId":9}`, 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseRobotIdentity(json.RawMessage(tc.raw))
			if tc.want == 0 {
				if got != nil {
					t.Fatalf("parseRobotIdentity = %+v, want nil", got)
				}
				return
			}
			if got == nil || got.AgentID != tc.want {
				t.Fatalf("parseRobotIdentity = %+v, want agent %d", got, tc.want)
			}
		})
	}
}

// TestBackfillRobotIdentity_WriteReadRoundTrip is the self-healing chain end
// to end: the JSON the backfill persists must be readable by
// robotIdentityFromConfig (the runtime read path) and then usable by the
// resolver — otherwise the write "succeeds" but the gate stays permissive.
func TestBackfillRobotIdentity_WriteReadRoundTrip(t *testing.T) {
	id := mustUUID(t, "bbbbbbbb-0000-0000-0000-000000000002")
	var persisted []byte
	backfillRobotIdentity(context.Background(),
		func(_ context.Context, _ pgtype.UUID, robotJSON []byte) error { persisted = robotJSON; return nil },
		channel.Config{ID: id, Raw: mustJSON(t, installConfig{AppID: "appkey-B"})},
		credentials{AppKey: "appkey-B", AppSecret: "secret"},
		discardLogger(),
		func(context.Context, string, string, string) *robotIdentity {
			return &robotIdentity{AgentID: 43120, UserIDs: []string{"uuap-43120"}}
		})
	if persisted == nil {
		t.Fatal("backfill did not persist")
	}

	// Simulate the DB write: config.robot = <persisted JSON> (jsonb_set), then
	// read it back exactly the way the resolver does at runtime.
	var cfg map[string]any
	if err := json.Unmarshal(mustJSON(t, installConfig{AppID: "appkey-B"}), &cfg); err != nil {
		t.Fatal(err)
	}
	var robot any
	if err := json.Unmarshal(persisted, &robot); err != nil {
		t.Fatalf("persisted robot JSON is not valid JSON: %v", err)
	}
	cfg["robot"] = robot
	rewritten, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}

	got := robotIdentityFromConfig(rewritten)
	if got.AgentID != 43120 || len(got.UserIDs) != 1 || got.UserIDs[0] != "uuap-43120" {
		t.Fatalf("round-tripped identity = %+v, want agent 43120 / [uuap-43120] — write and read formats disagree", got)
	}

	// And the healed installation now judges the verbatim production capture.
	raw := liveGroupEvent(t, "1885324839334562346", captureJianzhuContent, captureJianzhuExt)
	a := extractGroupAddressing(payloadFromJSON(t, raw))
	msg := channel.InboundMessage{
		MessageID:      "1885324839334562346",
		AddressedToBot: true,
		Source:         channel.Source{ChannelType: TypeInfoFlow, ChatID: "g:13851200", ChatType: channel.ChatTypeGroup},
		Raw:            mustJSON(t, rawEvent{AppID: "appkey-B", MessageID: "1885324839334562346", Addressing: a}),
	}
	inst := engine.ResolvedInstallation{Platform: db.ChannelInstallation{Config: rewritten}}
	triggered, reason := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), inst, msg)
	if !triggered || reason != "at_agent_match" {
		t.Fatalf("healed installation: (%v, %q), want (true, at_agent_match)", triggered, reason)
	}
}

// TestProductionCapture_AgentIdStringTolerated: a sender that quotes the
// numeric agent id must not silently lose the mention (firstInt64 accepts the
// string form); a garbage id is ignored, never guessed.
func TestProductionCapture_AgentIdStringTolerated(t *testing.T) {
	payload := payloadFromJSON(t, liveGroupEvent(t, "m-strid",
		`{"blocks":[{"agentId":"43120","type":"at"},{"text":"hi","type":"text"}]}`,
		`{"mentions":[]}`))
	a := extractGroupAddressing(payload)
	if a == nil || !containsInt64(a.AtAgentIDs, 43120) {
		t.Fatalf("string agentId: addressing = %+v, want 43120", a)
	}

	bad := payloadFromJSON(t, liveGroupEvent(t, "m-badid",
		`{"blocks":[{"agentId":"not-a-number","type":"at"},{"text":"hi","type":"text"}]}`,
		`{"mentions":[]}`))
	if a := extractGroupAddressing(bad); a != nil && len(a.AtAgentIDs) != 0 {
		t.Fatalf("garbage agentId: AtAgentIDs = %v, want none (never guess an identity)", a.AtAgentIDs)
	}
}

// TestProductionCapture_AtDOSelectsDO is the mirror capture: @DO must trigger
// DO's installation and be dropped by 见著's.
func TestProductionCapture_AtDOSelectsDO(t *testing.T) {
	payload := payloadFromJSON(t, liveGroupEvent(t, "1885324939607788076", captureDOContent, captureDOExt))
	a := extractGroupAddressing(payload)
	if a == nil {
		t.Fatal("@DO capture not parsed")
	}
	msg := channel.InboundMessage{
		MessageID:      "1885324939607788076",
		AddressedToBot: true,
		Source:         channel.Source{ChannelType: TypeInfoFlow, ChatID: "g:13851200", ChatType: channel.ChatTypeGroup},
		Raw:            mustJSON(t, rawEvent{AppID: "appkey-B", MessageID: "1885324939607788076", Addressing: a}),
	}
	if ok, reason := (groupAddressingResolver{}).GroupAddressedToBot(context.Background(), installationWithRobot(t, 56936), msg); !ok || reason != "at_agent_match" {
		t.Fatalf("DO's installation: (%v, %q), want (true, at_agent_match)", ok, reason)
	}
	if ok, reason := (groupAddressingResolver{}).GroupAddressedToBot(context.Background(), installationWithRobot(t, 43120), msg); ok || reason != "at_agent_miss" {
		t.Fatalf("见著's installation: (%v, %q), want (false, at_agent_miss)", ok, reason)
	}
	if got := extractText(payload, true); got != "测试" || strings.Contains(got, "DO") {
		t.Fatalf("text = %q, want the bare 测试 without the robotName leaking in", got)
	}
}
