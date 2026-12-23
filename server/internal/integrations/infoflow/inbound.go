package infoflow

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/dolfly/infoflow/bot/events"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

// Chat id prefixes keep the outbound path self-describing. The engine treats
// Source.ChatID as an opaque binding key and hands it back verbatim as
// OutboundMessage.ChatID, so the adapter encodes the conversation kind into the
// id rather than adding a platform field to the cross-platform envelope.
const (
	chatIDPrefixP2P   = "u:"
	chatIDPrefixGroup = "g:"
)

// rawEvent is the adapter-private envelope persisted in
// channel.InboundMessage.Raw. It carries the receiving installation's AppKey
// (the routing key, since an InfoFlow event does not name its robot) plus the
// normalized fields the resolvers and outbound path need.
type rawEvent struct {
	AppID       string `json:"app_id"`
	MessageID   string `json:"message_id,omitempty"`
	ChatID      string `json:"chat_id,omitempty"`
	ChatType    string `json:"chat_type,omitempty"`
	SenderID    string `json:"sender_id,omitempty"`
	MessageType string `json:"message_type,omitempty"`
	Text        string `json:"text,omitempty"`
	// Addressing is the group message's addressing evidence (AT / CMD body
	// nodes), persisted because the trigger decision is audited and because the
	// identity-aware refinement in resolvers.go must not parse the platform
	// payload a second time. Nil for a direct message, which is addressed by
	// construction.
	Addressing *groupAddressing `json:"addressing,omitempty"`
	// Media is the downloadable half of the message, normalized at decode
	// time. It is persisted rather than re-derived because the engine's
	// MediaResolver contract requires HasMedia to be a pure in-memory check
	// (it runs synchronously on the connector ACK path), and because the
	// resolver must never have to parse the platform payload twice.
	Media []mediaDescriptor `json:"media,omitempty"`
}

// groupAddressing is one group message's addressing evidence. InfoFlow's group
// body is an ordered array of typed parts: an AT node names who was addressed
// ("atusers" in the v37 contract; "atuserids" / "atagentids" in older senders)
// and a CMD node names the agent a command targets. A robot subscribed to the
// all-messages forward stream (eventtype=ALL_MESSAGE_FORWARD) receives every
// group message with these nodes unchanged, so they are the only evidence the
// adapter has that a message was meant for it — an InfoFlow event never names
// the robot it was delivered to.
type groupAddressing struct {
	AtAll         bool     `json:"at_all,omitempty"`
	AtUserIDs     []string `json:"at_user_ids,omitempty"`
	AtAgentIDs    []int64  `json:"at_agent_ids,omitempty"`
	AtRobotIDs    []int64  `json:"at_robot_ids,omitempty"`
	TargetAgentID int64    `json:"target_agent_id,omitempty"`
	CommandName   string   `json:"command_name,omitempty"`
}

// triggerVerdict is the adapter's group-addressing decision plus a short
// machine-readable reason for the structured trigger log.
type triggerVerdict struct {
	Addressed bool
	Reason    string
}

// mediaDescriptor is one artifact on an inbound message that the media
// resolver can turn into a Multica attachment.
//
// InfoFlow delivers images, files and voice the same way: as a chat file the
// robot resolves by FID (im.File.Download). An image key (im.File.GetURL) is
// the fallback for a payload that carries one instead, which is what the
// outbound image API speaks.
type mediaDescriptor struct {
	Kind channel.MsgType `json:"kind"`
	// FID is the platform chat-file id. Set for anything the robot can read
	// back through the file API.
	FID string `json:"fid,omitempty"`
	// ObjectKey is a BOS object key, the form an outbound image carries.
	ObjectKey string `json:"object_key,omitempty"`
	// Ref is a reference whose kind the payload does not pin down — a group
	// body part carries its identifier in "content", which is an FID for a chat
	// file and an object key for an image. The resolver tries both routes rather
	// than guessing which one the deployment's platform speaks.
	Ref       string `json:"ref,omitempty"`
	Filename  string `json:"filename,omitempty"`
	MimeType  string `json:"mime_type,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// fetchable reports whether this descriptor carries anything to download.
// A descriptor without either reference is dropped at decode rather than
// persisted, so a ref that can only ever fail never reaches the resolver.
func (d mediaDescriptor) fetchable() bool {
	return d.Kind != "" && (d.FID != "" || d.ObjectKey != "" || d.Ref != "")
}

// references returns every reference this descriptor offers, in the order the
// resolver should try them: an explicit FID is unambiguous, an explicit object
// key is the outbound form, and Ref is tried both ways.
func (d mediaDescriptor) references() []string {
	var out []string
	seen := map[string]bool{}
	add := func(ref string) {
		if ref == "" || seen[ref] {
			return
		}
		seen[ref] = true
		out = append(out, ref)
	}
	add(d.FID)
	add(d.ObjectKey)
	add(d.Ref)
	return out
}

// inboundFromEvent translates one InfoFlow event into the normalized
// InboundMessage the engine consumes. It returns ok=false only for events that
// must not reach the core at all: lifecycle frames, non-message events, and
// messages without a sender or message id (system / bot-authored). Media-only
// messages are NOT dropped: they reach the core as a placeholder line the
// engine's media resolver replaces with attachments.
func inboundFromEvent(appKey string, ev events.Event) (channel.InboundMessage, bool) {
	msg, _, ok := inboundFromEventDetailed(appKey, ev)
	return msg, ok
}

// inboundFromEventDetailed is inboundFromEvent plus the group-addressing
// verdict, so the adapter can log why a group message was treated as addressed
// without re-parsing the payload.
func inboundFromEventDetailed(appKey string, ev events.Event) (channel.InboundMessage, triggerVerdict, bool) {
	payload := ev.Payload()
	if len(payload) == 0 {
		return channel.InboundMessage{}, triggerVerdict{}, false
	}
	chatType := channel.ChatTypeP2P
	if ev.ChatType == events.ChatGroup {
		chatType = channel.ChatTypeGroup
	}
	senderID := firstString(payload, "FromUserId", "fromuserid", "fromUserId", "senderid", "senderId")
	messageID := firstString(payload, "MsgId", "msgid", "messageId", "messageid")
	rawChatID := senderID
	if chatType == channel.ChatTypeGroup {
		header := firstMap(payload, "message", "header")
		senderID = firstNonEmpty(senderID, firstString(header, "FromUserId", "fromuserid", "senderid", "userid"))
		messageID = firstNonEmpty(messageID, firstString(header, "messageid", "msgid"))
		rawChatID = firstString(payload, "groupid", "groupId")
		if rawChatID == "" {
			rawChatID = firstString(header, "groupid", "groupId")
		}
	}
	if senderID == "" || messageID == "" {
		return channel.InboundMessage{}, triggerVerdict{}, false
	}
	if chatType == channel.ChatTypeGroup && rawChatID == "" {
		return channel.InboundMessage{}, triggerVerdict{}, false
	}

	msgType := normalizeMsgType(ev.MessageType)
	media := extractMedia(payload)
	text := extractText(payload, chatType == channel.ChatTypeGroup)
	if len(media) > 0 {
		// A placeholder per attachment, in platform order, so the message the
		// agent reads names what it is missing if the resolver cannot fetch it.
		// The media resolver binds the same refs onto this same chat_message, and
		// the engine substitutes them into this text.
		if text == "" {
			text = strings.Join(mediaPlaceholderLines(media), "\n")
		} else {
			text = text + "\n" + strings.Join(mediaPlaceholderLines(media), "\n")
		}
	}
	if text == "" {
		return channel.InboundMessage{}, triggerVerdict{}, false
	}

	// Trigger gate. A direct message is addressed by construction. A group
	// message is addressed only when its body carries an explicit addressing
	// node (AT / CMD) or the member used an in-chat directive; everything else
	// is idle group chatter that must not reach identity, a session or a run.
	var addressing *groupAddressing
	verdict := triggerVerdict{Addressed: true, Reason: "private"}
	if chatType == channel.ChatTypeGroup {
		addressing = extractGroupAddressing(payload)
		verdict = groupTriggerVerdict(addressing, text)
	}

	raw := rawEvent{
		AppID:       appKey,
		MessageID:   messageID,
		ChatID:      formatChatID(chatType, rawChatID),
		ChatType:    string(chatType),
		SenderID:    senderID,
		MessageType: string(msgType),
		Text:        text,
		Addressing:  addressing,
		Media:       media,
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return channel.InboundMessage{}, triggerVerdict{}, false
	}

	return channel.InboundMessage{
		EventID: messageID,
		// NOT "every delivered group message is addressed": InfoFlow's
		// all-messages forward stream delivers the whole group to every robot.
		// The verdict comes from the message's own addressing nodes; the engine
		// drops a false verdict before identity, a session or a run.
		AddressedToBot: verdict.Addressed,
		MessageID:      messageID,
		Source:         channel.Source{ChannelType: TypeInfoFlow, ChatID: raw.ChatID, ChatType: chatType, SenderID: senderID},
		Type:           msgType,
		Text:           text,
		CommandText:    text,
		Raw:            encoded,
	}, verdict, true
}

// groupTriggerVerdict decides whether a group message is addressed to the bot
// from the payload alone. It is deliberately permissive about WHO was named:
// an InfoFlow event does not say which robot received it, so the
// identity-aware refinement (resolvers.go, engine.GroupAddressing) narrows a
// named AT / CMD down to this installation's own robot when that identity is
// known.
func groupTriggerVerdict(a *groupAddressing, text string) triggerVerdict {
	if a == nil {
		if hasExplicitTriggerPrefix(text) {
			return triggerVerdict{Addressed: true, Reason: "trigger_prefix"}
		}
		return triggerVerdict{Addressed: false, Reason: "not_addressed"}
	}
	switch {
	case a.AtAll:
		return triggerVerdict{Addressed: true, Reason: "at_all"}
	case len(a.AtUserIDs) > 0:
		return triggerVerdict{Addressed: true, Reason: "at_user"}
	case len(a.AtAgentIDs) > 0:
		return triggerVerdict{Addressed: true, Reason: "at_agent"}
	case a.TargetAgentID != 0:
		return triggerVerdict{Addressed: true, Reason: "command_target"}
	case len(a.AtRobotIDs) > 0:
		return triggerVerdict{Addressed: true, Reason: "at_robot"}
	case a.CommandName != "":
		return triggerVerdict{Addressed: true, Reason: "command"}
	default:
		if hasExplicitTriggerPrefix(text) {
			return triggerVerdict{Addressed: true, Reason: "trigger_prefix"}
		}
		return triggerVerdict{Addressed: false, Reason: "not_addressed"}
	}
}

// triggerPrefixes are the in-chat directives a group member can use without
// @-mentioning the robot. They mirror the engine's control / issue commands;
// the engine still parses the body, this only gates whether it is reached.
var triggerPrefixes = []string{"/help", "/new", "/clear", "/issue"}

// hasExplicitTriggerPrefix reports whether the first non-blank line starts with
// one of the trigger directives. The token must end at a separator, so
// "/newspaper" is ordinary chatter.
func hasExplicitTriggerPrefix(text string) bool {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	for _, prefix := range triggerPrefixes {
		rest := strings.TrimPrefix(trimmed, prefix)
		if rest == trimmed {
			continue
		}
		if rest == "" || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\r' || rest[0] == '\n' {
			return true
		}
	}
	return false
}

// groupMessageParts returns the ordered part arrays a group message may carry,
// in priority order. InfoFlow's live forward stream puts the parts under
// message.content.blocks (content may be a raw JSON string or an object) and
// sometimes message.blocks; the documented contract used message.body. All
// shapes are returned so one inbound message parses regardless of which sender
// produced it.
func groupMessageParts(message map[string]any) [][]any {
	var groups [][]any
	if body, ok := message["body"].([]any); ok {
		groups = append(groups, body)
	}
	if blocks, ok := message["blocks"].([]any); ok {
		groups = append(groups, blocks)
	}
	switch content := message["content"].(type) {
	case map[string]any:
		if blocks, ok := content["blocks"].([]any); ok {
			groups = append(groups, blocks)
		}
	case string:
		if blocks := parseContentBlocks(content); len(blocks) > 0 {
			groups = append(groups, blocks)
		}
	}
	return groups
}

// parseContentBlocks tries to read a blocks array out of a JSON-encoded
// message.content string. It returns nil when the string is a plain text body
// or is not a JSON object carrying a blocks key.
func parseContentBlocks(raw string) []any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) != nil {
		return nil
	}
	blocks, _ := obj["blocks"].([]any)
	return blocks
}

// textFromParts flattens the TEXT / MD parts of one part array into a single
// plain-text string, accepting both the documented "content" key and the live
// "text" key. Non-text parts (AT / CMD / media) are skipped.
func textFromParts(parts []any) string {
	var b strings.Builder
	for _, item := range parts {
		part, ok := item.(map[string]any)
		if !ok {
			continue
		}
		kind := strings.ToUpper(firstString(part, "type", "Type"))
		if kind != "TEXT" && kind != "MD" {
			continue
		}
		content := firstString(part, "content", "Content", "text", "Text")
		if content == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(content)
	}
	return strings.TrimSpace(b.String())
}

// extractGroupAddressing reads the addressing nodes off a group message body.
// It returns nil when the body carries none, which is the common case: a
// message forwarded to every robot in the group is idle chatter unless a node
// names somebody. Both the documented v37 shape ("atusers") and the older
// "atuserids" / "atagentids" spellings are accepted, as are the live
// message.content.blocks shape (AT blocks carrying a numeric "agentId" plus a
// display "robotName") and message.ext.mentions[].agentId, and the legacy
// message.header.extra.at form — because the transport is protocol-open and the
// provider's own senders disagree on the key.
func extractGroupAddressing(payload map[string]any) *groupAddressing {
	message, ok := payload["message"].(map[string]any)
	if !ok {
		return nil
	}
	out := &groupAddressing{}
	found := false
	for _, parts := range groupMessageParts(message) {
		for _, item := range parts {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch strings.ToUpper(firstString(part, "type", "Type")) {
			case "AT":
				found = true
				if atAll, ok := part["atall"].(bool); ok && atAll {
					out.AtAll = true
				}
				out.AtUserIDs = appendUniqueStrings(out.AtUserIDs, firstStringSlice(part, "atusers", "atuserids", "atUserIds", "atUserIDs")...)
				out.AtAgentIDs = appendUniqueInt64(out.AtAgentIDs, firstInt64Slice(part, "atagentids", "atAgentIds", "atAgentIDs")...)
				// Live shape: an AT block names the addressed agent by its numeric
				// id under "agentId" (plus a display "robotName" we tolerate but
				// do not treat as an id).
				out.AtAgentIDs = appendUniqueInt64(out.AtAgentIDs, firstInt64(part, "agentId", "agentid", "agent_id"))
				// Live WS shape: the AT block names the addressed robot by its IM id
				// under "robotid" (plus a display "name"). This is the ONLY addressing
				// signal on the ALL_MESSAGE_FORWARD broadcast copies, which carry no
				// top-level targetAgentId.
				out.AtRobotIDs = appendUniqueInt64(out.AtRobotIDs, firstInt64(part, "robotid", "robotId", "robot_id"))
			case "CMD":
				found = true
				out.CommandName = firstNonEmpty(out.CommandName, firstString(part, "commandname", "commandName"))
				if target := firstInt64(part, "targetAgentId", "targetAgentID", "targetagentid"); target != 0 {
					out.TargetAgentID = target
				}
			}
		}
	}
	// Live shape also records the addressed agents under message.ext.mentions[]
	// (the authoritative "who was @'d" list, redundant with the AT block).
	if ext := firstMap(message, "ext"); ext != nil {
		if mentions, ok := ext["mentions"].([]any); ok {
			for _, item := range mentions {
				mention, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if id := firstInt64(mention, "agentId", "agentid", "agent_id"); id != 0 {
					out.AtAgentIDs = appendUniqueInt64(out.AtAgentIDs, id)
					found = true
				}
			}
		}
	}
	// Live WS shape: the MESSAGE_RECEIVE directed event marks the addressed
	// robot's agent id at the top level ("targetAgentId"). The broadcast
	// ALL_MESSAGE_FORWARD copies have none, so this is the directed event's
	// authoritative addressing signal.
	if id := firstInt64(payload, "targetAgentId", "targetAgentID", "targetagentid"); id != 0 {
		out.TargetAgentID = id
		found = true
	}
	if header := firstMap(message, "header"); header != nil {
		if extra := firstMap(header, "extra"); extra != nil {
			if at, ok := extra["at"].(map[string]any); ok {
				found = true
				if atAll, ok := at["atAll"].(bool); ok && atAll {
					out.AtAll = true
				}
				out.AtUserIDs = appendUniqueStrings(out.AtUserIDs, firstStringSlice(at, "atUserIds", "atuserids", "atusers")...)
			}
		}
	}
	if !found {
		return nil
	}
	return out
}

// extractText flattens the platform's message body into agent-readable text.
// InfoFlow's webhook and WebSocket transports preserve the same protocol-open
// payload, whose content location differs between direct and group messages.
func extractText(payload map[string]any, group bool) string {
	if group {
		if message, ok := payload["message"].(map[string]any); ok {
			for _, parts := range groupMessageParts(message) {
				if text := textFromParts(parts); text != "" {
					return text
				}
			}
			// Fallback: a literal string body carried directly under content
			// (not a blocks envelope, which groupMessageParts already handled).
			if raw, ok := message["content"].(string); ok && parseContentBlocks(raw) == nil {
				return strings.TrimSpace(raw)
			}
			return ""
		}
		return strings.TrimSpace(firstString(payload, "content", "Content"))
	}
	if text, ok := payload["text"].(map[string]any); ok {
		if content := firstString(text, "content", "Content"); content != "" {
			return strings.TrimSpace(content)
		}
	}
	if md, ok := payload["md"].(map[string]any); ok {
		if content := firstString(md, "content", "Content"); content != "" {
			return strings.TrimSpace(content)
		}
	}
	if content := firstString(payload, "content", "Content"); content != "" {
		return strings.TrimSpace(content)
	}
	return ""
}

// mediaPlaceholder* is what the agent reads when a media message's bytes could
// not be bound, and what it reads before the resolver runs at all. English,
// like every other user-facing string this adapter writes; the sibling DingTalk
// adapter uses the same "[Image]" shape.
const (
	mediaImagePlaceholder = "[Image]"
	mediaFilePlaceholder  = "[File]"
)

// mediaPlaceholderLines renders one line per attachment, naming the file when
// the platform told us its name. The name is part of the prompt: "[File]" tells
// the agent nothing about what was sent, while "[File: spec.pdf]" often tells it
// everything.
func mediaPlaceholderLines(media []mediaDescriptor) []string {
	lines := make([]string, 0, len(media))
	for _, d := range media {
		lines = append(lines, mediaPlaceholderLine(d))
	}
	return lines
}

func mediaPlaceholderLine(d mediaDescriptor) string {
	name := strings.TrimSpace(d.Filename)
	switch {
	case d.Kind == channel.MsgTypeImage:
		return mediaImagePlaceholder
	case d.Kind == channel.MsgTypeAudio:
		if name != "" {
			return "[Audio: " + name + "]"
		}
		return "[Audio]"
	case d.Kind == channel.MsgTypeVideo:
		if name != "" {
			return "[Video: " + name + "]"
		}
		return "[Video]"
	default:
		if name != "" {
			return "[File: " + name + "]"
		}
		return mediaFilePlaceholder
	}
}

// extractMedia collects every downloadable artifact on one message, in platform
// order. A private message names its body in a type-keyed map ("image",
// "file"); a group message carries an ordered body array of typed parts, so a
// mixed text-and-image message yields one descriptor per part. Descriptors that
// carry no reference the robot could resolve are dropped here rather than
// persisted.
func extractMedia(payload map[string]any) []mediaDescriptor {
	if message, ok := payload["message"].(map[string]any); ok {
		if parts, ok := message["body"].([]any); ok {
			var out []mediaDescriptor
			for _, item := range parts {
				part, ok := item.(map[string]any)
				if !ok {
					continue
				}
				kind := mediaKindForType(firstString(part, "type", "Type"))
				if kind == channel.MsgTypeUnknown {
					continue
				}
				if d := mediaDescriptorFromMap(part, kind); d.fetchable() {
					out = append(out, d)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	var out []mediaDescriptor
	for _, key := range []string{"image", "file", "voice", "audio", "video"} {
		m, ok := payload[key].(map[string]any)
		if !ok {
			continue
		}
		kind := mediaKindForKey(key)
		if d := mediaDescriptorFromMap(m, kind); d.fetchable() {
			out = append(out, d)
			continue
		}
		// Some payloads carry only the body's metadata and put the reference
		// beside it at the top level; fall back to the message envelope itself
		// before giving up on the attachment.
		if d := mediaDescriptorFromMap(payload, kind); d.fetchable() {
			out = append(out, d)
		}
	}
	return out
}

// mediaDescriptorFromMap reads one artifact's reference and metadata. The key
// spellings are deliberately wide: the SDK classifies a message by MsgType but
// does not pin the body shape, and both the WebSocket and webhook transports
// carry the same protocol-open payload with the provider's own casing.
func mediaDescriptorFromMap(m map[string]any, kind channel.MsgType) mediaDescriptor {
	return mediaDescriptor{
		Kind:      kind,
		FID:       firstString(m, "fid", "Fid", "FID", "file_id", "fileId", "fileID"),
		ObjectKey: firstString(m, "object_key", "objectKey", "image_key", "imageKey", "imageKeyId", "key"),
		Ref:       firstString(m, "content", "Content"),
		Filename:  firstString(m, "filename", "fileName", "FileName", "name", "Name"),
		MimeType:  firstString(m, "mime_type", "mimeType", "MimeType", "content_type", "contentType", "ContentType"),
		SizeBytes: firstInt64(m, "size", "FileSize", "fileSize", "file_size"),
	}
}

// mediaKindForType maps a group body part type onto the closed media set. Parts
// that are text (TEXT / MD / RICHTEXT / LINK) return MsgTypeUnknown and are left
// to extractText.
func mediaKindForType(raw string) channel.MsgType {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "IMAGE":
		return channel.MsgTypeImage
	case "FILE":
		return channel.MsgTypeFile
	case "VOICE", "AUDIO":
		return channel.MsgTypeAudio
	case "VIDEO":
		return channel.MsgTypeVideo
	default:
		return channel.MsgTypeUnknown
	}
}

// mediaKindForKey maps a private-message body key onto the closed media set.
func mediaKindForKey(key string) channel.MsgType {
	switch strings.ToLower(key) {
	case "image":
		return channel.MsgTypeImage
	case "voice", "audio":
		return channel.MsgTypeAudio
	case "video":
		return channel.MsgTypeVideo
	default:
		return channel.MsgTypeFile
	}
}

// normalizeMsgType maps the platform message type onto the closed channel set.
func normalizeMsgType(messageType string) channel.MsgType {
	switch strings.ToLower(strings.TrimSpace(messageType)) {
	case "text", "md", "richtext", "markdown", "":
		return channel.MsgTypeText
	case "image":
		return channel.MsgTypeImage
	case "file":
		return channel.MsgTypeFile
	case "voice", "audio":
		return channel.MsgTypeAudio
	case "video":
		return channel.MsgTypeVideo
	default:
		return channel.MsgTypeUnknown
	}
}

// formatChatID encodes the conversation kind into the binding key.
func formatChatID(chatType channel.ChatType, rawID string) string {
	if chatType == channel.ChatTypeGroup {
		return chatIDPrefixGroup + rawID
	}
	return chatIDPrefixP2P + rawID
}

// splitChatID decodes a binding key back into its conversation kind and raw
// platform id. An unprefixed id is treated as a direct message for backward
// compatibility with rows written before prefixes existed.
func splitChatID(chatID string) (channel.ChatType, string) {
	if rest := strings.TrimPrefix(chatID, chatIDPrefixGroup); rest != chatID {
		return channel.ChatTypeGroup, rest
	}
	if rest := strings.TrimPrefix(chatID, chatIDPrefixP2P); rest != chatID {
		return channel.ChatTypeP2P, rest
	}
	return channel.ChatTypeP2P, chatID
}

// sendTarget is the decoded outbound destination recovered from a binding key
// (and optionally its persisted config).
type sendTarget struct {
	ChatType channel.ChatType
	ChatID   string
}

// targetFromChatID decodes a binding key into a send target.
func targetFromChatID(chatID string) sendTarget {
	kind, raw := splitChatID(chatID)
	return sendTarget{ChatType: kind, ChatID: raw}
}

// firstString returns the first non-empty string value among keys.
func firstString(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := payload[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
			if n, ok := v.(json.Number); ok {
				return n.String()
			}
		}
	}
	return ""
}

// firstScalar walks a nested path of string keys and returns the first
// non-empty scalar. It is used for the group message envelope, where the id
// fields live under message.header.
func firstMap(payload map[string]any, path ...string) map[string]any {
	current := payload
	for i, key := range path {
		next, ok := current[key].(map[string]any)
		if !ok {
			if i == len(path)-1 {
				return nil
			}
			return nil
		}
		current = next
	}
	return current
}

// firstStringSlice returns the first key whose value is a string array (or a
// single string), accepting both []any (the SDK's decoder setting) and
// []string.
func firstStringSlice(payload map[string]any, keys ...string) []string {
	for _, key := range keys {
		v, ok := payload[key]
		if !ok {
			continue
		}
		switch items := v.(type) {
		case []any:
			out := make([]string, 0, len(items))
			for _, item := range items {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, s)
				}
			}
			if len(out) > 0 {
				return out
			}
		case []string:
			if len(items) > 0 {
				return items
			}
		case string:
			if strings.TrimSpace(items) != "" {
				return []string{items}
			}
		}
	}
	return nil
}

// firstInt64Slice is firstStringSlice for numeric arrays.
func firstInt64Slice(payload map[string]any, keys ...string) []int64 {
	for _, key := range keys {
		v, ok := payload[key]
		if !ok {
			continue
		}
		switch items := v.(type) {
		case []any:
			out := make([]int64, 0, len(items))
			for _, item := range items {
				switch n := item.(type) {
				case json.Number:
					if i, err := n.Int64(); err == nil {
						out = append(out, i)
					}
				case float64:
					out = append(out, int64(n))
				case string:
					if i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil {
						out = append(out, i)
					}
				}
			}
			if len(out) > 0 {
				return out
			}
		case []int64:
			if len(items) > 0 {
				return items
			}
		}
	}
	return nil
}

// appendUniqueStrings appends values that are not already present.
func appendUniqueStrings(dst []string, values ...string) []string {
	seen := make(map[string]bool, len(dst)+len(values))
	for _, v := range dst {
		seen[v] = true
	}
	for _, v := range values {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		dst = append(dst, v)
	}
	return dst
}

// appendUniqueInt64 is appendUniqueStrings for numeric ids.
func appendUniqueInt64(dst []int64, values ...int64) []int64 {
	seen := make(map[int64]bool, len(dst)+len(values))
	for _, v := range dst {
		seen[v] = true
	}
	for _, v := range values {
		if v == 0 || seen[v] {
			continue
		}
		seen[v] = true
		dst = append(dst, v)
	}
	return dst
}

// firstInt64 returns the first numeric value among keys, accepting both
// json.Number (the SDK's decoder setting) and float64.
func firstInt64(payload map[string]any, keys ...string) int64 {
	for _, key := range keys {
		v, ok := payload[key]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case json.Number:
			if i, err := n.Int64(); err == nil {
				return i
			}
		case float64:
			return int64(n)
		case string:
			if i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil {
				return i
			}
		}
	}
	return 0
}

// firstNonEmpty returns the first non-empty candidate.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// groupIDInt64 parses a group id for the SDK's SendToGroup, which requires a
// positive int64.
func groupIDInt64(raw string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0, err
	}
	if id <= 0 {
		return 0, strconv.ErrSyntax
	}
	return id, nil
}
