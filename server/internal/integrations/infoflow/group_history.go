package infoflow

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

// Default bounds for the recent-context buffer. InfoFlow's all-messages
// forward stream delivers every group message to the robot, so the buffer is
// the channel's own rolling record of the surrounding conversation. The count
// and recency caps keep an @-addressed turn's inlined context bounded.
const (
	// defaultHistorySize caps the buffered messages per conversation.
	defaultHistorySize = 20
	// defaultHistoryWindow is the recency window: entries older than this are
	// dropped from the buffer (and so never inlined as context).
	defaultHistoryWindow = 15 * time.Minute
)

// groupHistoryBuffer is a bounded, per-conversation record of recently
// forwarded group messages. The forward stream delivers every group message,
// but the engine's trigger gate drops the ones not addressed to this robot, so
// this buffer is the channel's own record of the surrounding conversation —
// the only history an @-addressed turn can inline without a separate platform
// read (the InfoFlow equivalent of Lark's MUL-3084 recent-context prefetch).
//
// It is best-effort by contract: recording never fails, and an empty or stale
// buffer simply omits the <recent_context> block. The history only ever becomes
// read-context attached to a turn a member explicitly directed at the bot; a
// non-addressed group message still never creates its own session row.
type groupHistoryBuffer struct {
	mu       sync.Mutex
	size     int
	window   time.Duration
	now      func() time.Time
	messages map[string][]historyEntry
}

// historyEntry is one buffered group message.
type historyEntry struct {
	messageID string
	senderID  string
	text      string
	at        time.Time
}

// newGroupHistoryBuffer builds a buffer with the production defaults. size<=0
// and window<=0 select the defaults; a nil now uses time.Now.
func newGroupHistoryBuffer(size int, window time.Duration, now func() time.Time) *groupHistoryBuffer {
	if size <= 0 {
		size = defaultHistorySize
	}
	if window <= 0 {
		window = defaultHistoryWindow
	}
	if now == nil {
		now = time.Now
	}
	return &groupHistoryBuffer{
		size:     size,
		window:   window,
		now:      now,
		messages: make(map[string][]historyEntry),
	}
}

// record appends one forwarded group message and trims the conversation to the
// configured size and window. It is safe for concurrent use.
func (b *groupHistoryBuffer) record(chatID, messageID, senderID, text string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.now()
	entries := b.messages[chatID]

	// Skip an already-buffered id: a redelivery of the same platform message
	// must not evict a distinct, earlier message from the capped buffer.
	duplicate := false
	for _, e := range entries {
		if e.messageID == messageID {
			duplicate = true
			break
		}
	}
	if !duplicate {
		entries = append(entries, historyEntry{
			messageID: messageID,
			senderID:  senderID,
			text:      text,
			at:        now,
		})
	}

	cutoff := now.Add(-b.window)
	kept := entries[:0]
	for _, e := range entries {
		if e.at.Before(cutoff) {
			continue
		}
		kept = append(kept, e)
	}
	if len(kept) > b.size {
		kept = kept[len(kept)-b.size:]
	}
	if len(kept) == 0 {
		delete(b.messages, chatID)
		return
	}
	b.messages[chatID] = kept
}

// inlineRecentContext prepends the buffered surrounding conversation to an
// addressed group message as a <recent_context> block. The trigger message
// itself is excluded and the block is omitted when there is nothing to show.
// It mutates only in.Text (in.CommandText keeps the member's own typed text, so
// the enrichment never becomes the Chat title). It never fails the inbound
// path.
func (b *groupHistoryBuffer) inlineRecentContext(in *channel.InboundMessage) {
	entries := b.recent(in.Source.ChatID, in.MessageID)
	if len(entries) == 0 {
		return
	}
	block := renderRecentContext(entries)
	if block == "" {
		return
	}
	if in.Text != "" {
		in.Text = block + "\n\n" + in.Text
	} else {
		in.Text = block
	}
}

// recent returns the buffered messages for a conversation, oldest-first,
// excluding the trigger message and deduped by message id. The buffer is
// already time-ascending (arrival order) and size/recency bounded.
func (b *groupHistoryBuffer) recent(chatID, excludeMessageID string) []historyEntry {
	b.mu.Lock()
	defer b.mu.Unlock()

	src := b.messages[chatID]
	seen := make(map[string]bool, len(src))
	out := make([]historyEntry, 0, len(src))
	for _, e := range src {
		if e.messageID == excludeMessageID || seen[e.messageID] {
			continue
		}
		seen[e.messageID] = true
		out = append(out, e)
	}
	return out
}

// renderRecentContext renders buffered messages as a <recent_context> block:
// one "[<speaker>]: <text>" line per message, speakers labelled with stable
// positional "User N" labels in first-appearance order. It returns "" when
// nothing renders (all-empty bodies).
func renderRecentContext(entries []historyEntry) string {
	labeler := newHistorySpeakerLabeler()
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		text := strings.TrimSpace(e.text)
		if text == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("[%s]: %s", labeler.label(e.senderID), text))
	}
	if len(lines) == 0 {
		return ""
	}
	return fmt.Sprintf("<recent_context count=\"%d\">\n%s\n</recent_context>", len(lines), strings.Join(lines, "\n"))
}

// historySpeakerLabeler assigns stable positional "User N" labels to the
// senders within one rendered block, in first-appearance order. InfoFlow's
// inbound envelope carries only an opaque sender id (no display name), so this
// is the same positional fallback Lark's enricher uses when a name cannot be
// resolved.
type historySpeakerLabeler struct {
	seen map[string]string
	n    int
}

func newHistorySpeakerLabeler() *historySpeakerLabeler {
	return &historySpeakerLabeler{seen: make(map[string]string)}
}

func (l *historySpeakerLabeler) label(senderID string) string {
	key := senderID
	if key == "" {
		key = "unknown"
	}
	if label, ok := l.seen[key]; ok {
		return label
	}
	l.n++
	label := fmt.Sprintf("User %d", l.n)
	l.seen[key] = label
	return label
}
