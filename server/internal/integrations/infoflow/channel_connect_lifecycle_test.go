package infoflow

// rd_test (DO-712) — independent lifecycle tests authored by TO.
// Angle: the engine.Supervisor contract, not the happy path. These tests
// simulate the supervisor's exact call sequence (Connect blocks → runCancel →
// Disconnect → backoff → Connect again) to prove the fix removes the
// short-lived-clean-exit + leaked-session loop seen in production, and that
// the channel honors the Channel contract's "MUST tolerate repeated Connect
// calls" clause.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

// countingSession records how many times Disconnect ran so a double teardown
// is visible (fakeSession only records a boolean).
type countingSession struct {
	mu          sync.Mutex
	disconnects int
}

func (s *countingSession) Disconnect(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disconnects++
	return nil
}

func (s *countingSession) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.disconnects
}

// runOneSupervisedCycle mimics engine.Supervisor.supervise: Connect on a
// cancellable run context, wait until it is up, cancel, then Disconnect — the
// exact sequence supervisor.go performs per dial attempt.
func runOneSupervisedCycle(t *testing.T, ch *infoflowChannel, hold time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ch.Connect(ctx) }()

	// The core regression guard: Connect must NOT return on its own while the
	// run context is alive — a return here is what the supervisor logged as
	// "connection exited cleanly, uptime=35-150ms" before redialing.
	select {
	case err := <-done:
		t.Fatalf("Connect returned %v with the run context still live (short-lived session loop)", err)
	case <-time.After(hold):
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Connect returned %v on cancellation, want nil (clean shutdown)", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Connect did not return after run-context cancellation")
	}

	if err := ch.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
}

// TestInfoFlowSupervisedRedialCycleTearsDownEverySession proves the production
// bug is gone: each supervised dial cycle ends with its SDK session torn down,
// so N cycles cannot leak N live sessions and exhaust the per-AppKey endpoint
// quota (the "connect failed (endpoint)" failure).
func TestInfoFlowSupervisedRedialCycleTearsDownEverySession(t *testing.T) {
	sessions := []*countingSession{{}, {}, {}}
	next := 0
	ch := &infoflowChannel{
		handler: noopHandler(),
		creds:   credentials{AppKey: "app", AppSecret: "secret"},
		history: newGroupHistoryBuffer(0, 0, nil),
		logger:  discardLogger(),
		connectSession: func(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
			s := sessions[next]
			next++
			return s, nil
		},
	}

	for i := 0; i < len(sessions); i++ {
		runOneSupervisedCycle(t, ch, 30*time.Millisecond)
	}
	for i, s := range sessions {
		if got := s.count(); got != 1 {
			t.Errorf("cycle %d: Disconnect ran %d times, want exactly 1 (leak = the production bug)", i, got)
		}
	}
}

// TestInfoFlowDoubleDisconnectTearsDownOnce pins the Channel contract clause
// "safe to call more than once": the second Disconnect must be a no-op, not a
// second teardown of an already-closed session.
func TestInfoFlowDoubleDisconnectTearsDownOnce(t *testing.T) {
	sess := &countingSession{}
	ch := &infoflowChannel{
		handler: noopHandler(),
		creds:   credentials{AppKey: "app", AppSecret: "secret"},
		history: newGroupHistoryBuffer(0, 0, nil),
		logger:  discardLogger(),
		connectSession: func(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
			return sess, nil
		},
	}

	runOneSupervisedCycle(t, ch, 20*time.Millisecond)

	if err := ch.Disconnect(context.Background()); err != nil {
		t.Fatalf("second Disconnect: %v", err)
	}
	if got := sess.count(); got != 1 {
		t.Fatalf("Disconnect ran %d times, want 1 (second call must be a no-op)", got)
	}
}

// TestInfoFlowSessionSurvivesUntilDisconnect pins the teardown handoff the
// supervisor relies on: when Connect returns because the run context was
// cancelled, the SDK session is NOT closed implicitly — it stays live until
// the supervisor's Disconnect. Closing it implicitly on cancel would race the
// supervisor's Disconnect; never closing it was the original leak.
func TestInfoFlowSessionSurvivesUntilDisconnect(t *testing.T) {
	sess := &countingSession{}
	ch := &infoflowChannel{
		handler: noopHandler(),
		creds:   credentials{AppKey: "app", AppSecret: "secret"},
		history: newGroupHistoryBuffer(0, 0, nil),
		logger:  discardLogger(),
		connectSession: func(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
			return sess, nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ch.Connect(ctx) }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Connect: %v", err)
	}

	if got := sess.count(); got != 0 {
		t.Fatalf("session torn down %d times before Disconnect, want 0", got)
	}
	if err := ch.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if got := sess.count(); got != 1 {
		t.Fatalf("session torn down %d times after Disconnect, want 1", got)
	}
}

// TestInfoFlowConnectHonoursCancellationDuringDial guards the supervisor's
// escape hatch: lease loss cancels the run context mid-handshake, and Connect
// must return promptly with the connector's error instead of hanging the
// supervise loop (supervisor.go: "cancelRun forces the channel's ctx done
// immediately, so Connect returns in bounded time").
func TestInfoFlowConnectHonoursCancellationDuringDial(t *testing.T) {
	ch := &infoflowChannel{
		handler: noopHandler(),
		creds:   credentials{AppKey: "app", AppSecret: "secret"},
		history: newGroupHistoryBuffer(0, 0, nil),
		logger:  discardLogger(),
		connectSession: func(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
			<-ctx.Done() // dial blocked until the supervisor cancels
			return nil, ctx.Err()
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ch.Connect(ctx) }()
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Connect returned nil after a cancelled dial, want the context error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Connect hung after mid-dial cancellation")
	}

	// A dial that never produced a session must leave Disconnect a no-op.
	if err := ch.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect after failed dial: %v", err)
	}
}

// TestInfoFlowPrivateMessageBypassesGroupHistory proves the buffer is
// group-scoped: a 1:1 message is neither recorded nor enriched, so private
// chats can never leak into a group's <recent_context> (or vice versa).
func TestInfoFlowPrivateMessageBypassesGroupHistory(t *testing.T) {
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

	priv := eventFromPayload(t, `{"MsgType":"text","MsgId":"p1","FromUserId":"user-9","text":{"content":"secret 1:1 talk"}}`)
	if err := ch.onEvent(context.Background(), priv); err != nil {
		t.Fatalf("onEvent(private): %v", err)
	}
	if got.Text != "secret 1:1 talk" {
		t.Fatalf("private text mutated: %q", got.Text)
	}

	// A group @-trigger afterwards must not inline anything from the p2p chat,
	// and the p2p chat must have left no buffer entries at all.
	trigger := eventFromPayload(t, `{"groupid":123,"eventtype":"MESSAGE_RECEIVE","message":{"header":{"msgtype":"text","messageid":"g1","fromuserid":"m1"},"body":[{"type":"AT","atall":true},{"type":"TEXT","content":"@bot hi"}]}}`)
	if err := ch.onEvent(context.Background(), trigger); err != nil {
		t.Fatalf("onEvent(trigger): %v", err)
	}
	if got.Text != "@bot hi" {
		t.Fatalf("group trigger unexpectedly enriched from an empty buffer: %q", got.Text)
	}
	if entries := ch.history.recent("u:user-9", ""); len(entries) != 0 {
		t.Fatalf("private chat left %d buffer entries, want 0", len(entries))
	}
}
