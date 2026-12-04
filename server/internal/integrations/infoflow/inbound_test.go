package infoflow

import (
	"testing"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

func TestInboundFromEvent_PrivateText(t *testing.T) {
	ev := eventFromPayload(t, `{"MsgType":"text","MsgId":"msg-1","FromUserId":"user-1","text":{"content":"  hello bot  "}}`)
	msg, ok := inboundFromEvent("appkey-A", ev)
	if !ok {
		t.Fatal("expected a private text message to be ingested")
	}
	if msg.Source.ChatType != channel.ChatTypeP2P {
		t.Errorf("chat type = %q, want p2p", msg.Source.ChatType)
	}
	if !msg.AddressedToBot {
		t.Error("a 1:1 message is always addressed to the bot")
	}
	if msg.Text != "hello bot" || msg.CommandText != msg.Text {
		t.Errorf("text/command = %q/%q, want hello bot", msg.Text, msg.CommandText)
	}
	if msg.Source.ChatID != "u:user-1" {
		t.Errorf("chat id = %q, want u:user-1", msg.Source.ChatID)
	}
	raw, err := decodeRawEvent(msg)
	if err != nil {
		t.Fatalf("decodeRawEvent: %v", err)
	}
	if raw.AppID != "appkey-A" || raw.MessageID != "msg-1" || raw.SenderID != "user-1" {
		t.Errorf("raw envelope = %+v", raw)
	}
}

func TestInboundFromEvent_GroupText(t *testing.T) {
	ev := eventFromPayload(t, `{
		"groupid": 123,
		"eventtype": "MESSAGE_RECEIVE",
		"message": {
			"header": {"msgtype": "text", "messageid": "gmsg-1", "fromuserid": "member-1"},
			"body": [{"type": "TEXT", "content": "  hi group  "}]
		}
	}`)
	msg, ok := inboundFromEvent("appkey-B", ev)
	if !ok {
		t.Fatal("expected a group text message to be ingested")
	}
	if msg.Source.ChatType != channel.ChatTypeGroup {
		t.Errorf("chat type = %q, want group", msg.Source.ChatType)
	}
	if msg.Source.ChatID != "g:123" {
		t.Errorf("chat id = %q, want g:123", msg.Source.ChatID)
	}
	if msg.Source.SenderID != "member-1" || msg.MessageID != "gmsg-1" {
		t.Errorf("sender/message = %q/%q", msg.Source.SenderID, msg.MessageID)
	}
	if msg.Text != "hi group" {
		t.Errorf("text = %q, want hi group", msg.Text)
	}
}

func TestInboundFromEvent_GroupAddressing(t *testing.T) {
	// One group message per addressing shape. wantAddressed is the adapter's
	// first-pass verdict; the identity-aware refinement in resolvers.go can still
	// narrow a named AT / CMD down to this installation's own robot.
	tests := []struct {
		name           string
		raw            string
		wantAddressed  bool
		wantReason     string
		wantAddressing bool
	}{
		{
			name:           "at all",
			raw:            `{"groupid":123,"eventtype":"MESSAGE_RECEIVE","message":{"header":{"msgtype":"text","messageid":"g1","fromuserid":"m1"},"body":[{"type":"AT","atall":true},{"type":"TEXT","content":"ping"}]}}`,
			wantAddressed:  true,
			wantReason:     "at_all",
			wantAddressing: true,
		},
		{
			name:           "at user (v37 atusers)",
			raw:            `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g2","fromuserid":"m1"},"body":[{"type":"AT","atusers":["u1"]},{"type":"TEXT","content":"ping"}]}}`,
			wantAddressed:  true,
			wantReason:     "at_user",
			wantAddressing: true,
		},
		{
			name:           "at user (legacy atuserids)",
			raw:            `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g3","fromuserid":"m1"},"body":[{"type":"AT","atuserids":["u1"]},{"type":"TEXT","content":"ping"}]}}`,
			wantAddressed:  true,
			wantReason:     "at_user",
			wantAddressing: true,
		},
		{
			name:           "at agent",
			raw:            `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g4","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[77]},{"type":"TEXT","content":"ping"}]}}`,
			wantAddressed:  true,
			wantReason:     "at_agent",
			wantAddressing: true,
		},
		{
			name:           "legacy header at",
			raw:            `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g5","fromuserid":"m1","extra":{"at":{"atAll":false,"atUserIds":["u9"]}}},"body":[{"type":"TEXT","content":"ping"}]}}`,
			wantAddressed:  true,
			wantReason:     "at_user",
			wantAddressing: true,
		},
		{
			name:           "command node",
			raw:            `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g6","fromuserid":"m1"},"body":[{"type":"CMD","commandname":"triage","targetAgentId":77},{"type":"TEXT","content":"triage this"}]}}`,
			wantAddressed:  true,
			wantReason:     "command_target",
			wantAddressing: true,
		},
		{
			name:          "directive prefix without mention",
			raw:           `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g7","fromuserid":"m1"},"body":[{"type":"TEXT","content":"/issue a title"}]}}`,
			wantAddressed: true,
			wantReason:    "trigger_prefix",
		},
		{
			name:          "idle chatter",
			raw:           `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"g8","fromuserid":"m1"},"body":[{"type":"TEXT","content":"anyone seen the deploy?"}]}}`,
			wantAddressed: false,
			wantReason:    "not_addressed",
		},
		{
			name:          "directive lookalike is chatter",
			raw:           `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g9","fromuserid":"m1"},"body":[{"type":"TEXT","content":"/newspaper review"}]}}`,
			wantAddressed: false,
			wantReason:    "not_addressed",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg, verdict, ok := inboundFromEventDetailed("appkey-B", eventFromPayload(t, tc.raw))
			if !ok {
				t.Fatal("expected the message to reach the core")
			}
			if msg.AddressedToBot != tc.wantAddressed {
				t.Errorf("AddressedToBot = %v, want %v", msg.AddressedToBot, tc.wantAddressed)
			}
			if verdict.Addressed != tc.wantAddressed || verdict.Reason != tc.wantReason {
				t.Errorf("verdict = %+v, want addressed=%v reason=%s", verdict, tc.wantAddressed, tc.wantReason)
			}
			// The evidence must survive the round trip: the engine's refinement
			// and the audit both read it from the persisted envelope.
			raw, err := decodeRawEvent(msg)
			if err != nil {
				t.Fatalf("decodeRawEvent: %v", err)
			}
			if !tc.wantAddressing {
				if raw.Addressing != nil {
					t.Errorf("addressing = %+v, want nil when the body has no addressing node", raw.Addressing)
				}
				return
			}
			if raw.Addressing == nil {
				t.Fatal("addressing evidence was not persisted")
			}
		})
	}
}

func TestInboundFromEvent_PrivateAlwaysAddressed(t *testing.T) {
	ev := eventFromPayload(t, `{"MsgType":"text","MsgId":"msg-9","FromUserId":"user-1","text":{"content":"hello"}}`)
	msg, verdict, ok := inboundFromEventDetailed("appkey-A", ev)
	if !ok {
		t.Fatal("expected a private message to be ingested")
	}
	if !msg.AddressedToBot || !verdict.Addressed || verdict.Reason != "private" {
		t.Errorf("verdict = %+v, want addressed=true reason=private", verdict)
	}
	if raw, err := decodeRawEvent(msg); err != nil {
		t.Fatalf("decodeRawEvent: %v", err)
	} else if raw.Addressing != nil {
		t.Errorf("addressing = %+v, want nil for a direct message", raw.Addressing)
	}
}

func TestHasExplicitTriggerPrefix(t *testing.T) {
	for _, text := range []string{"/help", "  /help", "\n\t/new now", "/clear", "/issue title", "/issue"} {
		if !hasExplicitTriggerPrefix(text) {
			t.Errorf("hasExplicitTriggerPrefix(%q) = false, want true", text)
		}
	}
	for _, text := range []string{"/newspaper", "/issues are open", "text /help", "", "hello"} {
		if hasExplicitTriggerPrefix(text) {
			t.Errorf("hasExplicitTriggerPrefix(%q) = true, want false", text)
		}
	}
}

func TestExtractGroupAddressing_IgnoresNonAddressingParts(t *testing.T) {
	payload := payloadFromJSON(t, `{"message":{"body":[{"type":"TEXT","content":"hi"},{"type":"IMAGE","content":"fid-1"}]}}`)
	if got := extractGroupAddressing(payload); got != nil {
		t.Errorf("extractGroupAddressing() = %+v, want nil", got)
	}
	if got := extractGroupAddressing(map[string]any{}); got != nil {
		t.Errorf("extractGroupAddressing(empty) = %+v, want nil", got)
	}
}

func TestInboundFromEvent_Drops(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "missing sender", raw: `{"MsgType":"text","MsgId":"m1","text":{"content":"hi"}}`},
		{name: "missing message id", raw: `{"MsgType":"text","FromUserId":"u1","text":{"content":"hi"}}`},
		{name: "empty text", raw: `{"MsgType":"text","MsgId":"m1","FromUserId":"u1"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ev := eventFromPayload(t, tc.raw)
			if _, ok := inboundFromEvent("app", ev); ok {
				t.Fatalf("expected drop, got ingest for %s", tc.name)
			}
		})
	}
}

func TestExtractText_GroupBodyAndFallback(t *testing.T) {
	group := map[string]any{
		"message": map[string]any{
			"body": []any{
				map[string]any{"type": "TEXT", "content": "one"},
				map[string]any{"type": "IMAGE", "content": "ignored"},
				map[string]any{"type": "MD", "content": "two"},
			},
		},
	}
	if got := extractText(group, true); got != "one\ntwo" {
		t.Errorf("group body text = %q, want one\\ntwo", got)
	}
	fallback := map[string]any{"content": "  plain  "}
	if got := extractText(fallback, true); got != "plain" {
		t.Errorf("group content fallback = %q", got)
	}
	if got := extractText(map[string]any{"md": map[string]any{"content": "  md  "}}, false); got != "md" {
		t.Errorf("md text = %q", got)
	}
}

func TestNormalizeMsgType(t *testing.T) {
	tests := map[string]channel.MsgType{
		"text":     channel.MsgTypeText,
		"MD":       channel.MsgTypeText,
		"":         channel.MsgTypeText,
		"image":    channel.MsgTypeImage,
		"file":     channel.MsgTypeFile,
		"voice":    channel.MsgTypeAudio,
		"video":    channel.MsgTypeVideo,
		"whatever": channel.MsgTypeUnknown,
	}
	for in, want := range tests {
		if got := normalizeMsgType(in); got != want {
			t.Errorf("normalizeMsgType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChatIDRoundTrip(t *testing.T) {
	tests := []struct {
		chatID   string
		wantKind channel.ChatType
		wantRaw  string
	}{
		{chatID: formatChatID(channel.ChatTypeP2P, "u1"), wantKind: channel.ChatTypeP2P, wantRaw: "u1"},
		{chatID: formatChatID(channel.ChatTypeGroup, "42"), wantKind: channel.ChatTypeGroup, wantRaw: "42"},
		{chatID: "unprefixed", wantKind: channel.ChatTypeP2P, wantRaw: "unprefixed"},
	}
	for _, tc := range tests {
		kind, raw := splitChatID(tc.chatID)
		if kind != tc.wantKind || raw != tc.wantRaw {
			t.Errorf("splitChatID(%q) = %q/%q, want %q/%q", tc.chatID, kind, raw, tc.wantKind, tc.wantRaw)
		}
		target := targetFromChatID(tc.chatID)
		if target.ChatType != tc.wantKind || target.ChatID != tc.wantRaw {
			t.Errorf("targetFromChatID(%q) = %+v", tc.chatID, target)
		}
	}
}

func TestGroupIDInt64(t *testing.T) {
	if id, err := groupIDInt64("123"); err != nil || id != 123 {
		t.Errorf("groupIDInt64(123) = %d, %v", id, err)
	}
	for _, bad := range []string{"", "abc", "0", "-1"} {
		if _, err := groupIDInt64(bad); err == nil {
			t.Errorf("groupIDInt64(%q) expected error", bad)
		}
	}
}

// The adapter must not pull group history into a turn: each inbound message
// carries only its own body, so the session's context is exactly the addressed
// messages this robot already ingested (see docs/infoflow-group-trigger-dedup.md).
func TestInboundFromEvent_GroupContextIsOnlyThisMessage(t *testing.T) {
	first := eventFromPayload(t, `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g-1","fromuserid":"m1"},"body":[{"type":"TEXT","content":"first question"}]}}`)
	second := eventFromPayload(t, `{"groupid":123,"message":{"header":{"msgtype":"text","messageid":"g-2","fromuserid":"m2"},"body":[{"type":"TEXT","content":"second question"}]}}`)

	msg1, _, ok := inboundFromEventDetailed("appkey-B", first)
	if !ok {
		t.Fatal("expected the first message to be ingested")
	}
	msg2, _, ok := inboundFromEventDetailed("appkey-B", second)
	if !ok {
		t.Fatal("expected the second message to be ingested")
	}
	if msg1.Text != "first question" {
		t.Errorf("first text = %q, want only its own body", msg1.Text)
	}
	if msg2.Text != "second question" {
		t.Errorf("second text = %q, want only its own body (no group history)", msg2.Text)
	}
	if msg1.CommandText != msg1.Text || msg2.CommandText != msg2.Text {
		t.Error("a group message's command source must be its own body")
	}
	if msg1.MessageID == msg2.MessageID {
		t.Error("distinct messages must keep distinct ids (the dedup key)")
	}
}
