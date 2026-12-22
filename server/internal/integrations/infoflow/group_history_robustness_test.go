package infoflow

// rd_test (DO-712) — independent robustness tests authored by TO.
// Angle: concurrency (the SDK dispatch loop and the engine handler run on
// different goroutines), per-chat isolation, window boundary semantics, and
// redelivery behavior — the dimensions a single-threaded happy-path suite
// cannot see.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

// TestGroupHistoryBufferConcurrentStress hammers record/recent/inline from
// many goroutines (SDK dispatch vs. engine handler) and asserts the bounds
// still hold at the end. Must be run with -race to mean anything.
func TestGroupHistoryBufferConcurrentStress(t *testing.T) {
	const (
		size        = 20
		writers     = 8
		perWriter   = 200
		chats       = 4
		readerCount = 3
	)
	b := newGroupHistoryBuffer(size, time.Hour, nil)

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				chat := fmt.Sprintf("g:%d", (w+i)%chats)
				b.record(chat, fmt.Sprintf("w%d-m%d", w, i), fmt.Sprintf("s%d", w), fmt.Sprintf("msg %d/%d", w, i))
			}
		}(w)
	}
	for r := 0; r < readerCount; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				chat := fmt.Sprintf("g:%d", i%chats)
				_ = b.recent(chat, "")
				in := channel.InboundMessage{
					Source:    channel.Source{ChatID: chat, ChatType: channel.ChatTypeGroup},
					MessageID: fmt.Sprintf("reader-%d", r),
					Text:      "@bot ping",
				}
				b.inlineRecentContext(&in)
			}
		}(r)
	}
	wg.Wait()

	for c := 0; c < chats; c++ {
		entries := b.recent(fmt.Sprintf("g:%d", c), "")
		if len(entries) > size {
			t.Fatalf("chat g:%d holds %d entries, want <= %d under concurrency", c, len(entries), size)
		}
		seen := map[string]bool{}
		for _, e := range entries {
			if seen[e.messageID] {
				t.Fatalf("chat g:%d holds duplicate id %q under concurrency", c, e.messageID)
			}
			seen[e.messageID] = true
		}
	}
}

// TestGroupHistoryBufferChatIsolation pins per-conversation bounding: one chat
// overflowing the cap must not evict or interleave another chat's messages —
// a hot group cannot starve a quiet one.
func TestGroupHistoryBufferChatIsolation(t *testing.T) {
	b := newGroupHistoryBuffer(3, time.Hour, nil)

	b.record("g:quiet", "q1", "s1", "quiet one")
	b.record("g:quiet", "q2", "s2", "quiet two")
	for i := 0; i < 10; i++ {
		b.record("g:busy", fmt.Sprintf("b%d", i), "s", fmt.Sprintf("busy %d", i))
	}

	quiet := b.recent("g:quiet", "")
	if len(quiet) != 2 || quiet[0].messageID != "q1" || quiet[1].messageID != "q2" {
		t.Fatalf("quiet chat disturbed by busy chat: %+v", quiet)
	}
	busy := b.recent("g:busy", "")
	if len(busy) != 3 || busy[0].messageID != "b7" {
		t.Fatalf("busy chat not capped at its own bound: %+v", busy)
	}
}

// TestGroupHistoryWindowBoundary pins the exact cutoff semantics: an entry
// recorded at exactly now-window is kept (the trim drops strictly-older
// entries), one a nanosecond older is gone.
func TestGroupHistoryWindowBoundary(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := base
	b := newGroupHistoryBuffer(10, time.Minute, func() time.Time { return now })

	b.record("g:1", "old", "s", "just outside") // t0
	now = base.Add(time.Minute - time.Nanosecond)
	b.record("g:1", "edge", "s", "on the boundary") // t0+window-1ns

	// Advance so "old" is 1ns outside the window and "edge" is exactly on it.
	now = base.Add(time.Minute + time.Nanosecond)
	b.record("g:1", "trigger", "s", "@bot go")

	got := b.recent("g:1", "trigger")
	if len(got) != 1 || got[0].messageID != "edge" {
		t.Fatalf("boundary entries = %+v, want only [edge] (strict-older trim)", got)
	}
}

// TestGroupHistoryTriggerRecordTrimsStaleBeforeInline proves the production
// call order (onEvent records the trigger BEFORE inlining) is what keeps stale
// chatter out of an @-turn's context: the trigger's own record applies the
// window trim, so a group silent for longer than the window contributes no
// context even though recent() alone does not trim by time.
func TestGroupHistoryTriggerRecordTrimsStaleBeforeInline(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	b := newGroupHistoryBuffer(10, 5*time.Minute, func() time.Time { return now })

	b.record("g:1", "m1", "s1", "stale chatter")

	// Group goes silent beyond the window, then an @ arrives: onEvent records
	// the trigger first (trimming m1), then inlines.
	now = now.Add(10 * time.Minute)
	b.record("g:1", "m2", "s2", "@bot summarize")
	in := channel.InboundMessage{
		Source:    channel.Source{ChatID: "g:1", ChatType: channel.ChatTypeGroup},
		MessageID: "m2",
		Text:      "@bot summarize",
	}
	b.inlineRecentContext(&in)

	if strings.Contains(in.Text, "recent_context") || strings.Contains(in.Text, "stale chatter") {
		t.Fatalf("stale chatter inlined into the @-turn: %q", in.Text)
	}
	if in.Text != "@bot summarize" {
		t.Fatalf("trigger text mutated despite empty context: %q", in.Text)
	}
}

// TestGroupHistoryRedeliveredTriggerNotDuplicated covers platform redelivery:
// the same @-message delivered twice must neither be buffered twice nor appear
// in its own (or the next turn's) context twice.
func TestGroupHistoryRedeliveredTriggerNotDuplicated(t *testing.T) {
	b := newGroupHistoryBuffer(10, time.Hour, nil)
	b.record("g:1", "m1", "s1", "earlier")

	for i := 0; i < 2; i++ {
		b.record("g:1", "m2", "s2", "@bot same delivery")
		in := channel.InboundMessage{
			Source:    channel.Source{ChatID: "g:1", ChatType: channel.ChatTypeGroup},
			MessageID: "m2",
			Text:      "@bot same delivery",
		}
		b.inlineRecentContext(&in)
		if n := strings.Count(in.Text, "@bot same delivery"); n != 1 {
			t.Fatalf("delivery %d: trigger appears %d times in enriched text, want 1 (its own line only)", i, n)
		}
		if n := strings.Count(in.Text, "earlier"); n != 1 {
			t.Fatalf("delivery %d: earlier message appears %d times, want 1", i, n)
		}
	}

	// The next turn sees the (single) redelivered trigger once, not twice.
	b.record("g:1", "m3", "s3", "@bot again")
	in := channel.InboundMessage{
		Source:    channel.Source{ChatID: "g:1", ChatType: channel.ChatTypeGroup},
		MessageID: "m3",
		Text:      "@bot again",
	}
	b.inlineRecentContext(&in)
	if n := strings.Count(in.Text, "@bot same delivery"); n != 1 {
		t.Fatalf("redelivered trigger appears %d times in next turn's context, want 1", n)
	}
}

// TestInlineRecentContextEmptyTriggerText pins the defensive empty-text path:
// the context block becomes the whole Text with no leading blank separator.
// (Production note: inboundFromEventDetailed drops empty-text events before
// this runs, so this guards the API contract, not a live path.)
func TestInlineRecentContextEmptyTriggerText(t *testing.T) {
	b := newGroupHistoryBuffer(10, time.Hour, nil)
	b.record("g:1", "m1", "s1", "context line")

	in := channel.InboundMessage{
		Source:    channel.Source{ChatID: "g:1", ChatType: channel.ChatTypeGroup},
		MessageID: "m2",
		Text:      "",
	}
	b.inlineRecentContext(&in)

	if !strings.HasPrefix(in.Text, "<recent_context") {
		t.Fatalf("empty-text trigger got a leading separator: %q", in.Text)
	}
	if !strings.Contains(in.Text, "context line") {
		t.Fatalf("context missing from enriched text: %q", in.Text)
	}
}

// TestOnEventIdleGroupMessageRecordedButDeliveredUnchanged is the adapter-side
// half of acceptance #3: an idle (non-addressed) group message IS recorded for
// future context, but the copy handed to the engine is byte-identical to the
// member's own text and still carries AddressedToBot=false, so the engine gate
// drops it and it can never create a run.
func TestOnEventIdleGroupMessageRecordedButDeliveredUnchanged(t *testing.T) {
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

	idle := eventFromPayload(t, `{"groupid":123,"eventtype":"MESSAGE_RECEIVE","message":{"header":{"msgtype":"text","messageid":"i1","fromuserid":"m1"},"body":[{"type":"TEXT","content":"just chatter"}]}}`)
	if err := ch.onEvent(context.Background(), idle); err != nil {
		t.Fatalf("onEvent(idle): %v", err)
	}

	if got.AddressedToBot {
		t.Fatal("idle chatter marked addressed — would create a run downstream")
	}
	if got.Text != "just chatter" {
		t.Fatalf("idle chatter text mutated before the engine gate: %q", got.Text)
	}
	if got.CommandText != "just chatter" {
		t.Fatalf("idle chatter command text mutated: %q", got.CommandText)
	}

	// ...yet it must be in the buffer so a later @-turn can quote it.
	entries := ch.history.recent("g:123", "")
	if len(entries) != 1 || entries[0].messageID != "i1" {
		t.Fatalf("idle chatter not recorded for future context: %+v", entries)
	}
}
