package infoflow

import (
	"context"
	"fmt"
	"testing"

	"github.com/multica-ai/multica/server/internal/integrations/channel/engine"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// Fixtures below are the REAL production WS event frames captured from NAS 126
// on 2026-12-23 (passive tcpdump of the live connection), minus the long
// base64 signature fields the adapter never reads. They are the authoritative
// shape — NOT the read-API shape the round-2 parser was written against.
//
// Real shape facts:
//   - parts live under message.body[] (not message.content.blocks[]);
//   - an AT block names the addressed robot by "robotid" (= IM id) + "name";
//   - a TEXT block carries "content";
//   - the MESSAGE_RECEIVE directed event carries a TOP-LEVEL "targetAgentId"
//     (= the addressed robot's agent id); the ALL_MESSAGE_FORWARD broadcast
//     copies carry none, so robotid is their only addressing signal.

const (
	liveGroupID    = 13851200
	jianzhuAgentID = 43120 // 见著
	jianzhuImID    = 4100139586
	doAgentID      = 56936 // DO
	doImID         = 4100155845
	liveSenderID   = "dongyuezhao"
)

const atDO = `[{"name":"DO","robotid":4100155845,"type":"AT"},{"content":"测试","type":"TEXT"}]`
const atJianzhu = `[{"name":"见著","robotid":4100139586,"type":"AT"},{"content":"PO回归验证","type":"TEXT"}]`
const atBoth = `[{"name":"DO","robotid":4100155845,"type":"AT"},{"content":" ","type":"TEXT"},{"name":"见著","robotid":4100139586,"type":"AT"},{"content":"哈哈","type":"TEXT"}]`

// recvFrame builds a MESSAGE_RECEIVE frame (top-level targetAgentId present).
func recvFrame(t *testing.T, targetAgentID int64, messageID, body string) string {
	t.Helper()
	return fmt.Sprintf(`{
		"agentid": %d,
		"eventtype": "MESSAGE_RECEIVE",
		"groupid": %d,
		"message": {
			"body": %s,
			"header": {"msgtype":"MIXED","messageid":"%s","fromuserid":"%s","toid":%d,"totype":"GROUP"}
		},
		"targetAgentId": %d
	}`, targetAgentID, liveGroupID, body, messageID, liveSenderID, liveGroupID, targetAgentID)
}

// forwardFrame builds an ALL_MESSAGE_FORWARD frame (no targetAgentId).
func forwardFrame(t *testing.T, receiverAgentID int64, messageID, body string) string {
	t.Helper()
	return fmt.Sprintf(`{
		"agentid": %d,
		"eventtype": "ALL_MESSAGE_FORWARD",
		"groupid": %d,
		"message": {
			"body": %s,
			"header": {"msgtype":"MIXED","messageid":"%s","fromuserid":"%s","toid":%d,"totype":"GROUP"}
		}
	}`, receiverAgentID, liveGroupID, body, messageID, liveSenderID, liveGroupID)
}

func TestLiveWS_MESSAGE_RECEIVE_ExtractsTargetAndRobotid(t *testing.T) {
	payload := payloadFromJSON(t, recvFrame(t, doAgentID, "recv-do-1", atDO))
	a := extractGroupAddressing(payload)
	if a == nil {
		t.Fatal("extractGroupAddressing() = nil for a live MESSAGE_RECEIVE")
	}
	if a.TargetAgentID != doAgentID {
		t.Errorf("TargetAgentID = %d, want %d", a.TargetAgentID, doAgentID)
	}
	if len(a.AtRobotIDs) != 1 || a.AtRobotIDs[0] != doImID {
		t.Errorf("AtRobotIDs = %v, want [%d]", a.AtRobotIDs, doImID)
	}
	// The robotid is the IM id, NOT the agent id — no cross-contamination.
	if len(a.AtAgentIDs) != 0 {
		t.Errorf("AtAgentIDs = %v, want empty (live AT block carries robotid, not agentId)", a.AtAgentIDs)
	}
}

func TestLiveWS_FORWARD_HasRobotidButNoTarget(t *testing.T) {
	payload := payloadFromJSON(t, forwardFrame(t, jianzhuAgentID, "fwd-do-1", atDO))
	a := extractGroupAddressing(payload)
	if a == nil {
		t.Fatal("extractGroupAddressing() = nil for a live FORWARD copy")
	}
	if a.TargetAgentID != 0 {
		t.Errorf("TargetAgentID = %d, want 0 (FORWARD has no directed target)", a.TargetAgentID)
	}
	if len(a.AtRobotIDs) != 1 || a.AtRobotIDs[0] != doImID {
		t.Errorf("AtRobotIDs = %v, want [%d]", a.AtRobotIDs, doImID)
	}
}

func TestLiveWS_AdapterVerdict(t *testing.T) {
	tests := []struct {
		name   string
		frame  string
		want   bool
		reason string
	}{
		{"MESSAGE_RECEIVE @DO", recvFrame(t, doAgentID, "recv-do-2", atDO), true, "command_target"},
		{"MESSAGE_RECEIVE @见著", recvFrame(t, jianzhuAgentID, "recv-jz-2", atJianzhu), true, "command_target"},
		{"FORWARD @DO (permissive: robotid present)", forwardFrame(t, jianzhuAgentID, "fwd-do-2", atDO), true, "at_robot"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, verdict, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, tt.frame))
			if !ok {
				t.Fatal("live frame was dropped at decode")
			}
			if verdict.Addressed != tt.want || verdict.Reason != tt.reason {
				t.Fatalf("verdict = %+v, want addressed=%v reason=%q", verdict, tt.want, tt.reason)
			}
			if msg.AddressedToBot != tt.want {
				t.Errorf("AddressedToBot = %v, want %v", msg.AddressedToBot, tt.want)
			}
		})
	}
}

// TestLiveWS_IdentityGate runs the identity-aware gate across BOTH robots for
// every real frame class. This is the end-to-end proof that "@ me triggers,
// @ the other robot does not, and the FORWARD broadcast copies also judge
// correctly via robotid" — the exact property production needs.
func TestLiveWS_IdentityGate(t *testing.T) {
	jianzhu := engine.ResolvedInstallation{Platform: db.ChannelInstallation{
		Config: mustJSON(t, installConfig{AppID: "appkey-B", Robot: &robotIdentity{AgentID: jianzhuAgentID, ImID: jianzhuImID}}),
	}}
	do := engine.ResolvedInstallation{Platform: db.ChannelInstallation{
		Config: mustJSON(t, installConfig{AppID: "appkey-B", Robot: &robotIdentity{AgentID: doAgentID, ImID: doImID}}),
	}}
	gate := groupAddressingResolver{}

	tests := []struct {
		name    string
		frame   string
		jianzhu bool // should 见著 trigger
		do      bool // should DO trigger
	}{
		{"MESSAGE_RECEIVE @DO", recvFrame(t, doAgentID, "recv-do-g", atDO), false, true},
		{"MESSAGE_RECEIVE @见著", recvFrame(t, jianzhuAgentID, "recv-jz-g", atJianzhu), true, false},
		{"FORWARD @DO (each bot judges robotid)", forwardFrame(t, doAgentID, "fwd-do-g", atDO), false, true},
		{"FORWARD @见著 (each bot judges robotid)", forwardFrame(t, jianzhuAgentID, "fwd-jz-g", atJianzhu), true, false},
		{"FORWARD @DO+@见著 (both named)", forwardFrame(t, jianzhuAgentID, "fwd-both-g", atBoth), true, true},
		{"MESSAGE_RECEIVE @DO+@见著 directed at 见著", recvFrame(t, jianzhuAgentID, "recv-both-g", atBoth), true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, _, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, tt.frame))
			if !ok {
				t.Fatal("live frame was dropped at decode")
			}
			jzGot, jzReason := gate.GroupAddressedToBot(context.Background(), jianzhu, msg)
			doGot, doReason := gate.GroupAddressedToBot(context.Background(), do, msg)
			if jzGot != tt.jianzhu {
				t.Errorf("见著 gate = %v (%s), want %v", jzGot, jzReason, tt.jianzhu)
			}
			if doGot != tt.do {
				t.Errorf("DO gate = %v (%s), want %v", doGot, doReason, tt.do)
			}
		})
	}
}

// TestLiveWS_TextExtraction proves the live TEXT block (content key) flattens
// into the agent-readable text.
func TestLiveWS_TextExtraction(t *testing.T) {
	payload := payloadFromJSON(t, recvFrame(t, doAgentID, "recv-do-txt", atDO))
	if got := extractText(payload, true); got != "测试" {
		t.Fatalf("extractText() = %q, want the live text block content", got)
	}
}
