package infoflow

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

func TestGroupHistoryBufferCapsSizeAndDedups(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	b := newGroupHistoryBuffer(3, time.Hour, clock)

	for i := 1; i <= 5; i++ {
		b.record("g:1", fmt.Sprintf("m%d", i), "s", fmt.Sprintf("msg %d", i))
	}
	// Duplicate id must be collapsed, not appended.
	b.record("g:1", "m5", "s", "msg 5 again")

	got := b.recent("g:1", "")
	if len(got) != 3 {
		t.Fatalf("recent returned %d entries, want 3 (size cap)", len(got))
	}
	want := []string{"m3", "m4", "m5"}
	for i, e := range got {
		if e.messageID != want[i] {
			t.Errorf("entry %d = %q, want %q (oldest-first, capped)", i, e.messageID, want[i])
		}
	}
}

func TestGroupHistoryBufferDropsEntriesOutsideWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	b := newGroupHistoryBuffer(10, time.Minute, clock)

	b.record("g:1", "m1", "s1", "stale")
	now = now.Add(2 * time.Minute)
	b.record("g:1", "m2", "s2", "fresh")

	// m1 is older than the 1-minute window relative to m2's arrival.
	got := b.recent("g:1", "m2")
	if len(got) != 0 {
		t.Fatalf("recent returned %d entries, want 0 (stale entry dropped)", len(got))
	}
}

func TestGroupHistoryBufferExcludesTriggerMessage(t *testing.T) {
	b := newGroupHistoryBuffer(10, time.Hour, nil)
	b.record("g:1", "m1", "s1", "before")
	b.record("g:1", "m2", "s2", "trigger")

	got := b.recent("g:1", "m2")
	if len(got) != 1 || got[0].messageID != "m1" {
		t.Fatalf("recent(exclude m2) = %+v, want [m1]", got)
	}
}

func TestInlineRecentContext(t *testing.T) {
	b := newGroupHistoryBuffer(10, time.Hour, nil)
	b.record("g:123", "m1", "alice", "hello")
	b.record("g:123", "m2", "bob", "what changed?")
	b.record("g:123", "m3", "alice", "@bot summarize")

	in := channel.InboundMessage{
		Source:      channel.Source{ChatID: "g:123", ChatType: channel.ChatTypeGroup},
		MessageID:   "m3",
		Text:        "@bot summarize",
		CommandText: "@bot summarize",
	}
	b.inlineRecentContext(&in)

	if !strings.Contains(in.Text, "<recent_context count=\"2\">") {
		t.Fatalf("inlined text missing <recent_context> block: %q", in.Text)
	}
	if !strings.Contains(in.Text, "[User 1]: hello") {
		t.Errorf("inlined text missing first speaker line: %q", in.Text)
	}
	if !strings.Contains(in.Text, "[User 2]: what changed?") {
		t.Errorf("inlined text missing second speaker line: %q", in.Text)
	}
	if !strings.HasSuffix(in.Text, "@bot summarize") {
		t.Errorf("inlined text lost the trigger message: %q", in.Text)
	}
	if strings.Contains(in.Text, "m3") {
		t.Errorf("inlined text contains the trigger message id: %q", in.Text)
	}
	if in.CommandText != "@bot summarize" {
		t.Errorf("CommandText = %q, want the member's own text (never the enrichment)", in.CommandText)
	}
}

func TestInlineRecentContextNoHistory(t *testing.T) {
	b := newGroupHistoryBuffer(10, time.Hour, nil)
	in := channel.InboundMessage{
		Source:      channel.Source{ChatID: "g:empty"},
		MessageID:   "m1",
		Text:        "hi",
		CommandText: "hi",
	}
	b.inlineRecentContext(&in)
	if in.Text != "hi" || in.CommandText != "hi" {
		t.Fatalf("inlineRecentContext changed an empty-history message: %q/%q", in.Text, in.CommandText)
	}
}

func TestRenderRecentContext(t *testing.T) {
	entries := []historyEntry{
		{messageID: "m1", senderID: "a", text: "hello"},
		{messageID: "m2", senderID: "b", text: "   "},
		{messageID: "m3", senderID: "a", text: "again"},
	}
	got := renderRecentContext(entries)
	want := "<recent_context count=\"2\">\n[User 1]: hello\n[User 1]: again\n</recent_context>"
	if got != want {
		t.Fatalf("renderRecentContext = %q, want %q", got, want)
	}
	if renderRecentContext(nil) != "" {
		t.Fatal("renderRecentContext(nil) should be empty")
	}
}

// TestOnEventInlinesRecentGroupContext exercises the full onEvent path: an
// idle (non-addressed) group message is recorded, and a later @-addressed
// message inlines it as surrounding context while keeping CommandText clean.
func TestOnEventInlinesRecentGroupContext(t *testing.T) {
	var got channel.InboundMessage
	ch := &infoflowChannel{
		appKey:  "appkey",
		creds:   credentials{AppKey: "appkey", AppSecret: "secret"},
		logger:  discardLogger(),
		history: newGroupHistoryBuffer(10, time.Hour, nil),
		handler: func(_ context.Context, msg channel.InboundMessage) error {
			got = msg
			return nil
		},
	}

	idle := eventFromPayload(t, `{"groupid":123,"eventtype":"MESSAGE_RECEIVE","message":{"header":{"msgtype":"text","messageid":"g1","fromuserid":"m1"},"body":[{"type":"TEXT","content":"what's for lunch"}]}}`)
	if err := ch.onEvent(context.Background(), idle); err != nil {
		t.Fatalf("onEvent(idle): %v", err)
	}
	if got.AddressedToBot {
		t.Fatal("idle chatter should not be addressed")
	}

	trigger := eventFromPayload(t, `{"groupid":123,"eventtype":"MESSAGE_RECEIVE","message":{"header":{"msgtype":"text","messageid":"g2","fromuserid":"m2"},"body":[{"type":"AT","atall":true},{"type":"TEXT","content":"@bot summarize"}]}}`)
	if err := ch.onEvent(context.Background(), trigger); err != nil {
		t.Fatalf("onEvent(trigger): %v", err)
	}

	if !got.AddressedToBot {
		t.Fatal("the @-addressed message should be addressed")
	}
	if !strings.Contains(got.Text, "what's for lunch") {
		t.Errorf("addressed turn missing inlined surrounding context: %q", got.Text)
	}
	if got.CommandText != "@bot summarize" {
		t.Errorf("CommandText = %q, want the member's own typed text", got.CommandText)
	}
}
