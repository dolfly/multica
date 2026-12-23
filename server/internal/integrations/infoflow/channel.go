package infoflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/dolfly/infoflow"
	"github.com/dolfly/infoflow/bot/events"
	"github.com/dolfly/infoflow/bot/websocket"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
	"github.com/multica-ai/multica/server/internal/util/secretbox"
)

// ChannelDeps carries the process-wide dependencies the factory needs. It is
// built once in router.go and captured by every per-installation channel the
// factory creates.
type ChannelDeps struct {
	Box    *secretbox.Box
	Logger *slog.Logger

	// RobotIdentityBackfill, when non-nil, persists a freshly probed robot
	// identity onto an installation whose stored config lacks one. This
	// self-heals rows installed before the identity parser understood the live
	// nested-detail envelope — their group gate would otherwise stay permissive
	// and wake every bot in the group on any @-mention. Best-effort: a nil
	// value disables the backfill, and a probe / write failure only logs.
	RobotIdentityBackfill func(ctx context.Context, installationID pgtype.UUID, robotJSON []byte) error

	// GroupHistorySize and GroupHistoryWindow tune the recent-context buffer an
	// @-addressed group turn inlines into its run context. Zero selects the
	// production defaults (20 messages / 15 minutes).
	GroupHistorySize   int
	GroupHistoryWindow time.Duration
}

// infoflowChannel is ONE installation's InfoFlow WebSocket session. Every
// installation carries its own robot — its own AppKey plus encrypted AppSecret
// in the installation config — so it gets its own connection, exactly like the
// per-installation DingTalk and Slack adapters. The engine.Supervisor builds one
// infoflowChannel per active installation (via the registered Factory) and owns
// the lease / reconnect lifecycle; Connect blocks until the run context is
// cancelled.
//
// Inbound events are translated by inbound.go, parameterized by THIS
// installation's AppKey so the engine router can resolve the installation (the
// InfoFlow event carries no robot identity). Outbound replies flow through the
// EventChatDone subscriber (outbound.go) and the OutboundReplier; Send satisfies
// the Channel contract for a direct reply.
type infoflowChannel struct {
	appKey  string
	creds   credentials
	handler channel.InboundHandler
	logger  *slog.Logger

	// connectSession wires the SDK and performs the Phase-1/Phase-2 connect.
	// It is a seam: the zero value uses connectInfoFlowSession (the real SDK);
	// tests inject a fake so Connect can be exercised without reaching the
	// InfoFlow gateway.
	connectSession func(ctx context.Context, c *infoflowChannel) (infoflowSession, error)

	// history records every forwarded group message so an @-addressed turn can
	// inline the surrounding conversation as context. It is bounded by count
	// and recency; see group_history.go.
	history *groupHistoryBuffer

	mu      sync.Mutex
	session infoflowSession
}

// infoflowSession is the slice of the SDK's *websocket.Session the channel
// needs after a successful connect: a teardown hook. It exists so Connect can
// be tested without reaching the real InfoFlow gateway.
type infoflowSession interface {
	Disconnect(ctx context.Context) error
}

// RegisterInfoFlow registers the InfoFlow factory with the channel registry.
func RegisterInfoFlow(reg *channel.Registry, deps ChannelDeps) {
	reg.Register(TypeInfoFlow, func(cfg channel.Config) (channel.Channel, error) {
		if deps.Box == nil {
			return nil, errors.New("infoflow: encryption box is required")
		}
		creds, err := decodeCredentials(cfg.Raw, deps.Box.Open)
		if err != nil {
			return nil, err
		}
		logger := deps.Logger
		if logger == nil {
			logger = slog.Default()
		}
		backfillRobotIdentity(context.Background(), deps.RobotIdentityBackfill, cfg, creds, logger, probeRobotIdentity)
		return &infoflowChannel{
			appKey:  creds.AppKey,
			creds:   creds,
			handler: cfg.Handler,
			logger:  logger,
			history: newGroupHistoryBuffer(deps.GroupHistorySize, deps.GroupHistoryWindow, nil),
		}, nil
	})
}

// backfillRobotIdentity self-heals an installation whose config was persisted
// without a robot identity (the pre-fix parser never saw the live nested-detail
// envelope). It probes the platform once and persists the result; every failure
// mode is swallowed so a build never fails over an optional backfill. probe is
// a seam for tests (the factory passes probeRobotIdentity).
func backfillRobotIdentity(ctx context.Context, persist func(context.Context, pgtype.UUID, []byte) error, cfg channel.Config, creds credentials, logger *slog.Logger, probe func(context.Context, string, string, string) *robotIdentity) {
	if persist == nil || !cfg.ID.Valid || probe == nil {
		return
	}
	stored := robotIdentityFromConfig(cfg.Raw)
	if stored.AgentID != 0 && stored.ImID != 0 {
		return // already complete (user ids are optional on some robots)
	}
	probed := probe(ctx, creds.AppKey, creds.AppSecret, "")
	if probed == nil {
		return
	}
	raw, err := json.Marshal(probed)
	if err != nil {
		return
	}
	persistCtx, cancel := context.WithTimeout(ctx, robotIdentityPersistTimeout)
	defer cancel()
	if err := persist(persistCtx, cfg.ID, raw); err != nil {
		logger.Warn("infoflow: robot identity backfill failed", "app_id", creds.AppKey, "error", err)
	}
}

// robotIdentityPersistTimeout bounds the best-effort DB write that stores a
// freshly probed identity back onto the installation row.
const robotIdentityPersistTimeout = 5 * time.Second

func (c *infoflowChannel) Type() channel.Type { return TypeInfoFlow }

func (c *infoflowChannel) Capabilities() channel.Capability {
	// Text, attachments and rich cards: an image goes out as a real image
	// message, anything else as a Markdown link to the uploaded object (see
	// outbound_media.go for why a file card is not available), and an answer that
	// wants to stream goes out on the platform's own dynamic card (card.go).
	//
	// CapAttachment covers both directions: the same bit tells the composer the
	// channel accepts files and tells the engine inbound attachments are worth
	// resolving.
	return channel.CapText | channel.CapAttachment | channel.CapRichCard
}

// Disconnect tears down the SDK session Connect established, if any. It is
// safe to call before a successful Connect and more than once: a channel with
// no live session returns nil.
func (c *infoflowChannel) Disconnect(ctx context.Context) error {
	c.mu.Lock()
	session := c.session
	c.session = nil
	c.mu.Unlock()
	if session == nil {
		return nil
	}
	return session.Disconnect(ctx)
}

// Connect opens this installation's InfoFlow WebSocket session (authenticated
// with its own AppKey/AppSecret) and blocks until ctx is cancelled. The SDK owns
// the socket and its reconnect loop; the engine.Supervisor owns the
// per-installation lease, so an error here just triggers a supervised redial.
//
// The SDK's session.Connect returns as soon as the Phase-2 handshake succeeds,
// NOT when the link ends. Returning immediately after it would make the
// Supervisor read a healthy connection as a short-lived one and redial in a
// tight loop while leaking the live session — the failure that cycled every
// InfoFlow installation at 35–150 ms. Connect therefore blocks on ctx once the
// session is up, and Disconnect is what actually tears it down.
func (c *infoflowChannel) Connect(ctx context.Context) error {
	if c.handler == nil {
		return errors.New("infoflow: inbound handler not configured")
	}
	if c.creds.AppSecret == "" {
		return errors.New("infoflow: app secret not configured")
	}
	connect := c.connectSession
	if connect == nil {
		connect = connectInfoFlowSession
	}
	session, err := connect(ctx, c)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.session = session
	c.mu.Unlock()
	<-ctx.Done()
	return nil
}

// connectInfoFlowSession builds the InfoFlow SDK client, registers the inbound
// event handlers, and performs the Phase-1/Phase-2 connect. It returns the
// connected session on success; the caller owns the teardown.
func connectInfoFlowSession(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
	client, err := infoflow.NewClient(infoflow.Config{AppKey: c.creds.AppKey, AppSecret: c.creds.AppSecret})
	if err != nil {
		return nil, fmt.Errorf("infoflow: build client: %w", err)
	}
	handle := func(ctx context.Context, ev events.Event) error {
		return c.onEvent(ctx, ev)
	}
	// Register both namespaces; the dispatcher routes by ChatType.
	if err := client.Bot.Events.On("private.*", handle); err != nil {
		return nil, fmt.Errorf("infoflow: register private events: %w", err)
	}
	if err := client.Bot.Events.On("group.*", handle); err != nil {
		return nil, fmt.Errorf("infoflow: register group events: %w", err)
	}
	session, err := client.Bot.WebSocket.NewSession(websocket.SessionOptions{})
	if err != nil {
		return nil, fmt.Errorf("infoflow: build session: %w", err)
	}
	if err := session.Connect(ctx); err != nil {
		return nil, err
	}
	return session, nil
}

// onEvent normalizes one SDK event and hands it to the engine. Non-message
// lifecycle frames and unroutable events are dropped quietly.
//
// Every group message gets one structured trigger line (channel, message_id,
// bot_id, chat_id, decision, reason) BEFORE the engine runs, so the group-noise
// the platform forwards to this robot is countable from the log alone; the
// engine's own drop line is the authoritative final decision.
func (c *infoflowChannel) onEvent(ctx context.Context, ev events.Event) error {
	in, verdict, ok := inboundFromEventDetailed(c.appKey, ev)
	if !ok {
		return nil
	}
	if in.Source.ChatType == channel.ChatTypeGroup {
		c.logger.Info("infoflow inbound trigger decision",
			"channel", string(TypeInfoFlow),
			"message_id", in.MessageID,
			"bot_id", c.appKey,
			"chat_id", in.Source.ChatID,
			"decision", triggerDecisionLabel(verdict.Addressed),
			"reason", verdict.Reason,
		)
		// Record every forwarded group message (addressed or not) so an
		// @-addressed turn can inline the surrounding conversation. Recording
		// is NOT the trigger decision: the engine's gate still drops chatter.
		if c.history != nil {
			c.history.record(in.Source.ChatID, in.MessageID, in.Source.SenderID, in.Text)
		}
	}
	if in.Source.ChatType == channel.ChatTypeGroup && verdict.Addressed && c.history != nil {
		c.history.inlineRecentContext(&in)
	}
	if err := c.handler(ctx, in); err != nil {
		return fmt.Errorf("infoflow: handle inbound: %w", err)
	}
	return nil
}

// triggerDecisionLabel renders the adapter's verdict for the trigger log.
func triggerDecisionLabel(addressed bool) string {
	if addressed {
		return "trigger"
	}
	return "drop"
}

// Send posts a direct reply into out.ChatID with this installation's robot. It
// satisfies the Channel contract; the primary reply paths (EventChatDone
// subscriber and OutboundReplier) build their own sender with a full target.
func (c *infoflowChannel) Send(ctx context.Context, out channel.OutboundMessage) (channel.SendResult, error) {
	client, err := newSDKClient(c.creds)
	if err != nil {
		return channel.SendResult{}, err
	}
	return sendText(ctx, client, targetFromChatID(out.ChatID), out.Text)
}

// newSDKClient builds an InfoFlow SDK client from decrypted credentials.
func newSDKClient(creds credentials) (*infoflow.Client, error) {
	return infoflow.NewClient(infoflow.Config{AppKey: creds.AppKey, AppSecret: creds.AppSecret})
}

// sendText delivers one text message through a client, choosing the user or
// group endpoint from the target kind.
func sendText(ctx context.Context, client *infoflow.Client, target sendTarget, text string) (channel.SendResult, error) {
	if text == "" {
		return channel.SendResult{}, errors.New("infoflow: empty message")
	}
	switch target.ChatType {
	case channel.ChatTypeGroup:
		groupID, err := groupIDInt64(target.ChatID)
		if err != nil {
			return channel.SendResult{}, fmt.Errorf("infoflow: invalid group id %q: %w", target.ChatID, err)
		}
		res, err := client.Bot.IM.Message.SendToGroup(ctx, groupID, text)
		if err != nil {
			return channel.SendResult{}, err
		}
		return channel.SendResult{MessageID: strconv.FormatInt(res.MessageID, 10)}, nil
	default:
		res, err := client.Bot.IM.Message.SendToUser(ctx, target.ChatID, text)
		if err != nil {
			return channel.SendResult{}, err
		}
		return channel.SendResult{MessageID: strconv.FormatInt(res.MessageKey, 10)}, nil
	}
}
