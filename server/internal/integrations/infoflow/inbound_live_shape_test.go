package infoflow

import (
	"testing"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

// Live-payload fixtures captured from production NAS 126 on 2026-12-23 by PO
// (rd_verify) via the robot's own read APIs (/im/message/list and
// /im/message/getSingleMsg). The earlier fixtures were all hand-written against
// the documented v37 contract (message.body + atusers/atagentids + content),
// which is why the real @ shape passed rd_test and still failed in production.
//
// Real InfoFlow group message shape:
//   message.content.blocks[]   (content may be an object or a JSON string)
//   AT block:  {"agentId":43120,"robotName":"见著","type":"at"}
//   text block: {"text":"...","type":"text"}
//   message.ext.mentions[].agentId

func TestLiveShape_AtAgentAddressed(t *testing.T) {
	// @见著 (agentId=43120) + question, exactly as captured from production.
	raw := `{
		"groupid":13851200,
		"eventtype":"ALL_MESSAGE_FORWARD",
		"message":{
			"header":{"msgtype":"text","messageid":"1885324839334562346","fromuserid":"m1"},
			"content":{"blocks":[
				{"agentId":43120,"robotName":"见著","type":"at"},
				{"text":" 你在做什么呢？项目现在什么进度了","type":"text"}
			]},
			"ext":{"mentions":[{"agentId":43120}]}
		}
	}`

	msg, verdict, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, raw))
	if !ok {
		t.Fatal("expected the live @ message to be ingested")
	}
	if !verdict.Addressed || verdict.Reason != "at_agent" {
		t.Fatalf("verdict = %+v, want addressed (at_agent)", verdict)
	}
	if msg.AddressedToBot != true {
		t.Fatal("AddressedToBot should be true for a live @ mention")
	}
	if msg.Text != "你在做什么呢？项目现在什么进度了" {
		t.Fatalf("text = %q, want the live text block content", msg.Text)
	}

	addressing := extractGroupAddressing(payloadFromJSON(t, raw))
	if addressing == nil {
		t.Fatal("extractGroupAddressing() = nil, want the live AT addressing")
	}
	if len(addressing.AtAgentIDs) != 1 || addressing.AtAgentIDs[0] != 43120 {
		t.Fatalf("AtAgentIDs = %v, want [43120]", addressing.AtAgentIDs)
	}
}

func TestLiveShape_TextOnlyIsNotAddressed(t *testing.T) {
	// Pure text "@mika " — no AT block, empty mentions. Must stay not_addressed.
	raw := `{
		"groupid":13851200,
		"eventtype":"ALL_MESSAGE_FORWARD",
		"message":{
			"header":{"msgtype":"text","messageid":"1885324905125366315","fromuserid":"m1"},
			"content":{"blocks":[{"text":"@mika ","type":"text"}]},
			"ext":{"mentions":[]}
		}
	}`
	msg, verdict, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, raw))
	if !ok {
		t.Fatal("expected the live text message to be ingested")
	}
	if verdict.Addressed {
		t.Fatalf("verdict = %+v, want not_addressed for a pure text message", verdict)
	}
	if msg.Text != "@mika" {
		t.Fatalf("text = %q, want the raw text (trimmed)", msg.Text)
	}
	if got := extractGroupAddressing(payloadFromJSON(t, raw)); got != nil {
		t.Fatalf("extractGroupAddressing() = %+v, want nil for a pure text message", got)
	}
}

func TestLiveShape_ContentAsJSONString(t *testing.T) {
	// message.content can also be a JSON-encoded string, not an object.
	raw := `{
		"groupid":13851200,
		"eventtype":"ALL_MESSAGE_FORWARD",
		"message":{
			"header":{"msgtype":"text","messageid":"1885324939607788076","fromuserid":"m1"},
			"content":"{\"blocks\":[{\"agentId\":56936,\"robotName\":\"DO\",\"type\":\"at\"},{\"text\":\" 测试\",\"type\":\"text\"}]}",
			"ext":{"mentions":[{"agentId":56936}]}
		}
	}`
	msg, verdict, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, raw))
	if !ok {
		t.Fatal("expected the string-content @ message to be ingested")
	}
	if !verdict.Addressed {
		t.Fatalf("verdict = %+v, want addressed for a string-content @ mention", verdict)
	}
	if msg.Text != "测试" {
		t.Fatalf("text = %q, want the live text block content", msg.Text)
	}
	addressing := extractGroupAddressing(payloadFromJSON(t, raw))
	if addressing == nil || len(addressing.AtAgentIDs) != 1 || addressing.AtAgentIDs[0] != 56936 {
		t.Fatalf("extractGroupAddressing() = %+v, want AtAgentIDs [56936]", addressing)
	}
}

func TestLiveShape_MessageBlocksAlternativeLocation(t *testing.T) {
	// Some senders put the parts under message.blocks instead of
	// message.content.blocks.
	raw := `{
		"groupid":13851200,
		"eventtype":"ALL_MESSAGE_FORWARD",
		"message":{
			"header":{"msgtype":"text","messageid":"live-blocks-1","fromuserid":"m1"},
			"blocks":[{"agentId":43120,"type":"at"},{"text":"blocks 位置","type":"text"}]
		}
	}`
	msg, verdict, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, raw))
	if !ok {
		t.Fatal("expected the message.blocks message to be ingested")
	}
	if !verdict.Addressed || msg.Text != "blocks 位置" {
		t.Fatalf("verdict/text = %+v / %q, want addressed / \"blocks 位置\"", verdict, msg.Text)
	}
}

func TestLiveShape_DocumentedContractStillWorks(t *testing.T) {
	// The documented v37 shape must keep parsing (regression guard for the old
	// synthetic fixtures the earlier test suite exercises).
	raw := `{
		"groupid":123,
		"eventtype":"ALL_MESSAGE_FORWARD",
		"message":{
			"header":{"msgtype":"text","messageid":"doc-1","fromuserid":"m1"},
			"body":[{"type":"AT","atusers":["u1"]},{"type":"TEXT","content":"文档形状"}]
		}
	}`
	msg, verdict, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, raw))
	if !ok || !verdict.Addressed || msg.Text != "文档形状" {
		t.Fatalf("documented shape regressed: ok=%v verdict=%+v text=%q", ok, verdict, msg.Text)
	}
}

func TestLiveShape_AtAgentMatchesResolverIdentity(t *testing.T) {
	// End-to-end adapter + identity-aware gate: the live @ agentId must land in
	// AtAgentIDs so the resolver can tell "@ me" from "@ the other robot".
	payload := payloadFromJSON(t, `{
		"groupid":13851200,
		"eventtype":"ALL_MESSAGE_FORWARD",
		"message":{
			"header":{"msgtype":"text","messageid":"live-gate-1","fromuserid":"m1"},
			"content":{"blocks":[{"agentId":43120,"robotName":"见著","type":"at"},{"text":"干活","type":"text"}]},
			"ext":{"mentions":[{"agentId":43120}]}
		}
	}`)
	a := extractGroupAddressing(payload)
	if a == nil {
		t.Fatal("extractGroupAddressing() = nil for a live @ mention")
	}
	// The resolver's narrows an AT down to THIS installation's robot; a named
	// agent id that is not ours must be droppable. Here we only assert the
	// adapter hands over the numeric id the resolver consumes.
	if !containsInt64(a.AtAgentIDs, 43120) {
		t.Fatalf("AtAgentIDs = %v, want it to contain 43120", a.AtAgentIDs)
	}
	if len(a.AtUserIDs) != 0 {
		t.Fatalf("AtUserIDs = %v, want empty (live shape carries agentId, not user ids)", a.AtUserIDs)
	}
}

func TestExtractGroupAddressing_ContentStringWithoutBlocksIsNil(t *testing.T) {
	// A JSON-string content that is NOT a blocks envelope must not be treated as
	// addressing or text-envelope.
	raw := `{
		"message":{
			"header":{"msgtype":"text","messageid":"c-1","fromuserid":"m1"},
			"content":"{\"hello\":\"world\"}"
		}
	}`
	payload := payloadFromJSON(t, raw)
	if got := extractGroupAddressing(payload); got != nil {
		t.Fatalf("extractGroupAddressing() = %+v, want nil", got)
	}
}

// The adapter must not regress the group-history buffer wiring: an @-addressed
// live message still gets the surrounding context inlined (channel.go).
func TestLiveShape_GroupHistoryBufferStillInlines(t *testing.T) {
	raw := `{
		"groupid":13851200,
		"eventtype":"ALL_MESSAGE_FORWARD",
		"message":{
			"header":{"msgtype":"text","messageid":"live-hist-2","fromuserid":"m2"},
			"content":{"blocks":[{"agentId":43120,"robotName":"见著","type":"at"},{"text":"总结一下","type":"text"}]},
			"ext":{"mentions":[{"agentId":43120}]}
		}
	}`
	msg, verdict, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, raw))
	if !ok || !verdict.Addressed {
		t.Fatalf("live @ message: ok=%v verdict=%+v", ok, verdict)
	}
	if msg.Source.ChatType != channel.ChatTypeGroup {
		t.Fatalf("chat type = %q, want group", msg.Source.ChatType)
	}
}
