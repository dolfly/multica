package infoflow

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
)

// fakeSession is a minimal infoflowSession for Connect/Disconnect tests.
type fakeSession struct {
	mu           sync.Mutex
	disconnected bool
}

func (f *fakeSession) Disconnect(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disconnected = true
	return nil
}

func (f *fakeSession) wasDisconnected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.disconnected
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func noopHandler() channel.InboundHandler {
	return func(context.Context, channel.InboundMessage) error { return nil }
}

// TestInfoFlowConnectBlocksUntilContextCancelled guards the core fix: once the
// SDK session connects, Connect must BLOCK until the supervisor cancels the run
// context — otherwise the supervisor reads a healthy link as a short-lived one
// and redials in a tight loop.
func TestInfoFlowConnectBlocksUntilContextCancelled(t *testing.T) {
	sess := &fakeSession{}
	ch := &infoflowChannel{
		handler: noopHandler(),
		creds:   credentials{AppKey: "app", AppSecret: "secret"},
		history: newGroupHistoryBuffer(0, 0, nil),
		connectSession: func(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
			return sess, nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ch.Connect(ctx) }()

	select {
	case err := <-done:
		t.Fatalf("Connect returned before cancellation: %v", err)
	case <-time.After(50 * time.Millisecond):
		// still connected — correct
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Connect returned error on cancellation, want nil: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Connect did not return after context cancellation")
	}

	if err := ch.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if !sess.wasDisconnected() {
		t.Fatal("Disconnect did not tear down the SDK session")
	}
}

func TestInfoFlowConnectReturnsConnectorError(t *testing.T) {
	wantErr := errors.New("endpoint down")
	ch := &infoflowChannel{
		handler: noopHandler(),
		creds:   credentials{AppKey: "app", AppSecret: "secret"},
		history: newGroupHistoryBuffer(0, 0, nil),
		connectSession: func(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
			return nil, wantErr
		},
	}
	if err := ch.Connect(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("Connect error = %v, want %v", err, wantErr)
	}
}

func TestInfoFlowDisconnectWithoutSessionIsNoop(t *testing.T) {
	ch := &infoflowChannel{history: newGroupHistoryBuffer(0, 0, nil)}
	if err := ch.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect without a session = %v, want nil", err)
	}
}

func TestInfoFlowConnectGuards(t *testing.T) {
	called := false
	ch := &infoflowChannel{
		handler: nil,
		creds:   credentials{AppKey: "app", AppSecret: "secret"},
		history: newGroupHistoryBuffer(0, 0, nil),
		connectSession: func(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
			called = true
			return nil, nil
		},
	}
	if err := ch.Connect(context.Background()); err == nil {
		t.Fatal("Connect with nil handler returned nil, want error")
	}
	if called {
		t.Fatal("Connect reached the connector despite a missing handler")
	}

	ch = &infoflowChannel{
		handler: noopHandler(),
		creds:   credentials{AppKey: "app"},
		history: newGroupHistoryBuffer(0, 0, nil),
		connectSession: func(ctx context.Context, c *infoflowChannel) (infoflowSession, error) {
			called = true
			return nil, nil
		},
	}
	if err := ch.Connect(context.Background()); err == nil {
		t.Fatal("Connect with empty app secret returned nil, want error")
	}
	if called {
		t.Fatal("Connect reached the connector despite an empty app secret")
	}
}
