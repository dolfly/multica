package infoflow

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
	"github.com/multica-ai/multica/server/internal/integrations/channel/engine"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/dbid"
)

// infoflowSessionRouting builds the SESSION-ISOLATION key for a message. The
// binding key already encodes the conversation kind (u: for a direct chat, g:
// for a group), so each conversation gets its own chat_session. No thread
// nesting exists on InfoFlow, so the config is always empty.
func infoflowSessionRouting(msg channel.InboundMessage) (string, []byte) {
	return msg.Source.ChatID, nil
}

// decodeRawEvent decodes the adapter-private envelope persisted with the message.
func decodeRawEvent(msg channel.InboundMessage) (rawEvent, error) {
	var raw rawEvent
	if err := json.Unmarshal(msg.Raw, &raw); err != nil {
		return rawEvent{}, errors.New("infoflow: invalid inbound envelope")
	}
	if raw.AppID == "" {
		return rawEvent{}, errors.New("infoflow: inbound envelope missing app_id")
	}
	return raw, nil
}

// NewInfoFlowResolverSet builds the platform bundle the engine.Router runs the
// inbound pipeline through. replier delivers verdict-driven replies (binding
// prompt, status notices) and may be nil when the deployment has no app URL /
// binding service configured. media may be nil when the deployment has no
// object storage: without it an image stays a placeholder line rather than
// becoming an attachment, which is the degrade path the engine already handles.
func NewInfoFlowResolverSet(q *db.Queries, tx engine.TxStarter, replier engine.OutboundReplier, media engine.MediaResolver) engine.ResolverSet {
	session := engine.NewChatSession(q, tx, TypeInfoFlow, engine.SessionTitles{
		Group:    "InfoFlow group chat",
		Direct:   "InfoFlow chat",
		Fallback: "InfoFlow conversation",
	})
	return engine.ResolverSet{
		Installation: &installationResolver{q: q},
		Identity:     &identityResolver{q: q},
		Dedup:        &deduper{q: q},
		Session:      &sessionBinder{session: session},
		Media:        media,
		Audit:        &auditor{q: q},
		Replier:      replier,
		Addressing:   groupAddressingResolver{},
		OriginType:   "infoflow_chat",
	}
}

// ---- group addressing ----

// groupAddressingResolver narrows the adapter's payload-level trigger verdict
// with the installation's own robot identity.
//
// InfoFlow delivers every group message to every robot that subscribed to the
// all-messages forward stream, and the event never says which robot it reached.
// The message body does: an AT node names the addressed users / agents and a CMD
// node names the target agent. When the installation knows its own ids (learned
// at install time, see installConfig.Robot) a named node that does not include
// this robot is idle chatter for somebody else and must be dropped; when it does
// not, the gate stays permissive rather than risk dropping a message that was
// meant for us.
type groupAddressingResolver struct{}

func (groupAddressingResolver) GroupAddressedToBot(_ context.Context, inst engine.ResolvedInstallation, msg channel.InboundMessage) (bool, string) {
	raw, err := decodeRawEvent(msg)
	if err != nil {
		// The installation resolver already refused an undecodable envelope;
		// reaching here means the blob changed under us, so stay permissive.
		return msg.AddressedToBot, "invalid_envelope"
	}
	a := raw.Addressing
	if a == nil {
		// No AT / CMD node: the adapter's directive-prefix verdict stands.
		return msg.AddressedToBot, "adapter_verdict"
	}
	if a.AtAll {
		// Explicit broadcast to the whole group: every robot is addressed.
		return true, "at_all"
	}

	robot := robotIdentityFromPlatform(inst.Platform)
	// Judge EVERY namespace this installation can read, and let one hit settle
	// it: a message that names me in any namespace is addressed to me, even
	// when the same node names somebody else in another namespace ("@botA @botB"
	// where I am @botB by uuap id and @botA by agent id). Only when every
	// namespace I can judge names somebody else is the message chatter for
	// another robot.
	evaluated := 0
	firstMiss := ""
	if len(a.AtAgentIDs) > 0 && robot.AgentID != 0 {
		evaluated++
		if containsInt64(a.AtAgentIDs, robot.AgentID) {
			return true, "at_agent_match"
		}
		firstMiss = "at_agent_miss"
	}
	if len(a.AtUserIDs) > 0 && len(robot.UserIDs) > 0 {
		evaluated++
		if intersectsString(a.AtUserIDs, robot.UserIDs) {
			return true, "at_user_match"
		}
		if firstMiss == "" {
			firstMiss = "at_user_miss"
		}
	}
	if len(a.AtRobotIDs) > 0 && robot.ImID != 0 {
		evaluated++
		if containsInt64(a.AtRobotIDs, robot.ImID) {
			return true, "at_robot_match"
		}
		if firstMiss == "" {
			firstMiss = "at_robot_miss"
		}
	}
	if a.TargetAgentID != 0 && robot.AgentID != 0 {
		evaluated++
		if a.TargetAgentID == robot.AgentID {
			return true, "command_target_match"
		}
		if firstMiss == "" {
			firstMiss = "command_target_miss"
		}
	}
	if evaluated > 0 {
		// Every namespace this installation can judge names only others.
		return false, firstMiss
	}

	// Nothing this installation can judge. A command node is an explicit
	// instruction; a named node with unknown identity stays permissive (a row
	// written before the identity probe existed must never lose a message that
	// was meant for us); an empty node keeps the adapter's verdict.
	switch {
	case a.CommandName != "":
		return true, "command"
	case len(a.AtAgentIDs) > 0 || len(a.AtUserIDs) > 0 || len(a.AtRobotIDs) > 0 || a.TargetAgentID != 0:
		return true, "addressed_without_identity"
	default:
		return msg.AddressedToBot, "adapter_verdict"
	}
}

// robotIdentityFromPlatform reads the installation row the installation
// resolver attached to the message. A set that does not carry the concrete row
// leaves the identity unknown.
func robotIdentityFromPlatform(platform any) robotIdentity {
	inst, ok := platform.(db.ChannelInstallation)
	if !ok {
		return robotIdentity{}
	}
	return robotIdentityFromConfig(inst.Config)
}

func containsInt64(values []int64, want int64) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func intersectsString(left, right []string) bool {
	set := make(map[string]bool, len(right))
	for _, v := range right {
		set[v] = true
	}
	for _, v := range left {
		if set[v] {
			return true
		}
	}
	return false
}

// ---- installation routing ----

type installationResolver struct{ q *db.Queries }

func (r *installationResolver) ResolveInstallation(ctx context.Context, msg channel.InboundMessage) (engine.ResolvedInstallation, error) {
	raw, err := decodeRawEvent(msg)
	if err != nil {
		return engine.ResolvedInstallation{}, engine.ErrInstallationNotFound
	}
	inst, err := r.q.GetChannelInstallationByAppID(ctx, db.GetChannelInstallationByAppIDParams{
		ChannelType: string(TypeInfoFlow),
		AppID:       raw.AppID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return engine.ResolvedInstallation{}, engine.ErrInstallationNotFound
		}
		return engine.ResolvedInstallation{}, err
	}
	return engine.ResolvedInstallation{
		ID:              inst.ID,
		WorkspaceID:     inst.WorkspaceID,
		AgentID:         inst.AgentID,
		InstallerUserID: inst.InstallerUserID,
		Active:          inst.Status == "active",
		Platform:        inst,
	}, nil
}

// ---- identity ----

type identityResolver struct{ q *db.Queries }

func (r *identityResolver) ResolveSender(ctx context.Context, inst engine.ResolvedInstallation, msg channel.InboundMessage) (engine.ResolvedIdentity, error) {
	binding, err := r.q.GetChannelUserBindingByUserID(ctx, db.GetChannelUserBindingByUserIDParams{
		InstallationID: inst.ID,
		ChannelUserID:  msg.Source.SenderID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return engine.ResolvedIdentity{}, engine.ErrSenderUnbound
		}
		return engine.ResolvedIdentity{}, err
	}
	// Binding existence no longer proves membership (no FK); re-check.
	if _, err := r.q.GetMemberByUserAndWorkspace(ctx, db.GetMemberByUserAndWorkspaceParams{
		UserID:      binding.MulticaUserID,
		WorkspaceID: inst.WorkspaceID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return engine.ResolvedIdentity{}, engine.ErrSenderNotMember
		}
		return engine.ResolvedIdentity{}, err
	}
	return engine.ResolvedIdentity{UserID: binding.MulticaUserID}, nil
}

// ---- dedup ----

type deduper struct{ q *db.Queries }

func (r *deduper) Claim(ctx context.Context, installationID pgtype.UUID, messageID string) (pgtype.UUID, error) {
	claim, err := r.q.ClaimChannelInboundDedup(ctx, db.ClaimChannelInboundDedupParams{
		InstallationID: installationID,
		MessageID:      messageID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, engine.ErrDuplicate
		}
		return pgtype.UUID{}, err
	}
	return claim.ClaimToken, nil
}

func (r *deduper) Mark(ctx context.Context, installationID pgtype.UUID, messageID string, claimToken pgtype.UUID) error {
	_, err := r.q.MarkChannelInboundDedupProcessed(ctx, db.MarkChannelInboundDedupProcessedParams{
		InstallationID: installationID,
		MessageID:      messageID,
		ClaimToken:     claimToken,
	})
	return err
}

func (r *deduper) Release(ctx context.Context, installationID pgtype.UUID, messageID string, claimToken pgtype.UUID) error {
	_, err := r.q.ReleaseChannelInboundDedup(ctx, db.ReleaseChannelInboundDedupParams{
		InstallationID: installationID,
		MessageID:      messageID,
		ClaimToken:     claimToken,
	})
	return err
}

// ---- session bind / append ----

type chatSession interface {
	EnsureSession(ctx context.Context, in engine.EnsureSessionInput) (pgtype.UUID, error)
	StartSession(ctx context.Context, in engine.StartSessionInput) (engine.StartSessionResult, error)
	MarkPendingFresh(ctx context.Context, sessionID pgtype.UUID, messageID string) error
	AppendUserMessage(ctx context.Context, in engine.AppendInput) (engine.AppendResult, error)
	BindMediaRefs(ctx context.Context, in engine.BindMediaInput) error
}

type sessionBinder struct {
	session chatSession
}

func (r *sessionBinder) StartSession(ctx context.Context, p engine.StartSessionParams) (engine.StartSessionResult, error) {
	bindingKey, config := infoflowSessionRouting(p.Message)
	return r.session.StartSession(ctx, engine.StartSessionInput{
		EnsureSessionInput: engine.EnsureSessionInput{
			WorkspaceID: p.Installation.WorkspaceID, AgentID: p.Installation.AgentID,
			InstallationID: p.Installation.ID, Sender: p.Creator,
			BindingKey: bindingKey, BindingConfig: config, ChatType: p.Message.Source.ChatType,
		},
		Initiator: p.Sender,
		Body:      p.Message.Text, CommandText: p.Message.CommandText, MessageID: p.Message.MessageID, ThreadID: p.Message.Source.ThreadID,
		ClaimToken: p.ClaimToken, MediaPendingSeconds: p.MediaPendingSeconds,
		PersistMessage: p.PersistMessage, HistoryBoundaryPending: p.HistoryBoundaryPending,
		BeforeCommit: p.BeforeCommit,
	})
}

func (r *sessionBinder) EnsureSession(ctx context.Context, p engine.EnsureSessionParams) (pgtype.UUID, error) {
	bindingKey, config := infoflowSessionRouting(p.Message)
	return r.session.EnsureSession(ctx, engine.EnsureSessionInput{
		WorkspaceID:    p.Installation.WorkspaceID,
		AgentID:        p.Installation.AgentID,
		InstallationID: p.Installation.ID,
		Sender:         p.Sender,
		BindingKey:     bindingKey,
		BindingConfig:  config,
		ChatType:       p.Message.Source.ChatType,
	})
}

func (r *sessionBinder) MarkPendingFresh(ctx context.Context, sessionID pgtype.UUID, messageID string) error {
	return r.session.MarkPendingFresh(ctx, sessionID, messageID)
}

func (r *sessionBinder) AppendMessage(ctx context.Context, p engine.AppendParams) (engine.AppendResult, error) {
	commandText := p.Message.CommandText
	if commandText == "" {
		commandText = p.Message.Text
	}
	return r.session.AppendUserMessage(ctx, engine.AppendInput{
		SessionID:           p.SessionID,
		Sender:              p.Sender,
		InstallationID:      p.InstallationID,
		Body:                p.Message.Text,
		CommandText:         commandText,
		MessageID:           p.Message.MessageID,
		ThreadID:            p.Message.Source.ThreadID,
		ClaimToken:          p.ClaimToken,
		MediaPendingSeconds: p.MediaPendingSeconds,
		ForceFresh:          p.Message.ForceFresh,
	})
}

func (r *sessionBinder) BindMedia(ctx context.Context, p engine.BindMediaParams) (engine.BindMediaResult, error) {
	if richer, ok := r.session.(interface {
		BindMediaRefsWithResult(context.Context, engine.BindMediaInput) (engine.BindMediaResult, error)
	}); ok {
		return richer.BindMediaRefsWithResult(ctx, engine.BindMediaInput{
			MessageID:            p.MessageID,
			SessionID:            p.SessionID,
			WorkspaceID:          p.WorkspaceID,
			Sender:               p.Sender,
			IssueID:              p.IssueID,
			IssueDescriptionBase: p.IssueDescriptionBase,
			IssueCommandText:     p.IssueCommandText,
			Body:                 p.Body,
			MediaRefs:            p.MediaRefs,
		})
	}
	return engine.BindMediaResult{}, r.session.BindMediaRefs(ctx, engine.BindMediaInput{
		MessageID:            p.MessageID,
		SessionID:            p.SessionID,
		WorkspaceID:          p.WorkspaceID,
		Sender:               p.Sender,
		IssueID:              p.IssueID,
		IssueDescriptionBase: p.IssueDescriptionBase,
		IssueCommandText:     p.IssueCommandText,
		Body:                 p.Body,
		MediaRefs:            p.MediaRefs,
	})
}

// ---- audit ----

type auditor struct{ q *db.Queries }

func (r *auditor) RecordDrop(ctx context.Context, instID pgtype.UUID, msg channel.InboundMessage, reason engine.DropReason) error {
	return r.q.RecordChannelInboundDrop(ctx, db.RecordChannelInboundDropParams{
		ID:               dbid.NewV7(),
		ChannelType:      string(TypeInfoFlow),
		EventType:        "message",
		DropReason:       string(reason),
		InstallationID:   instID,
		ChannelChatID:    nullText(msg.Source.ChatID),
		ChannelEventID:   nullText(msg.EventID),
		ChannelMessageID: nullText(msg.MessageID),
	})
}

// nullText maps an empty string to SQL NULL.
func nullText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}
