package engine

// Independent acceptance tests written by TO (test role) for DO-303: one
// inbound message must produce at most one run, however many times the
// transport redelivers it and however many robots in the group receive it.

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/integrations/channel"
	"github.com/multica-ai/multica/server/internal/util"
)

// toDedup is a stateful (installation_id, message_id) claim, mirroring the
// durable channel_inbound_message_dedup row: the first delivery of a message
// for one installation claims, every redelivery is ErrDuplicate.
type toDedup struct {
	mu      sync.Mutex
	claimed map[string]bool
	claims  int
	marks   int
}

func (f *toDedup) Claim(_ context.Context, instID pgtype.UUID, messageID string) (pgtype.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claims++
	if f.claimed == nil {
		f.claimed = map[string]bool{}
	}
	key := util.UUIDToString(instID) + "/" + messageID
	if f.claimed[key] {
		return pgtype.UUID{}, ErrDuplicate
	}
	f.claimed[key] = true
	return uid(55), nil
}

func (f *toDedup) Mark(context.Context, pgtype.UUID, string, pgtype.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marks++
	return nil
}

func (f *toDedup) Release(context.Context, pgtype.UUID, string, pgtype.UUID) error {
	return nil
}

// One message redelivered N times produces exactly one run and one durable
// turn; redeliveries are dropped as duplicates before identity, session or
// media. Deterministic: the first delivery's detached media resolution is
// synchronized on the fake's started channel before counting.
func TestTO_Router_RedeliveredMessageProducesExactlyOneRun(t *testing.T) {
	const deliveries = 5
	h := newHarness(t)
	dedup := &toDedup{}
	h.media.started = make(chan struct{})
	h.router.Register(channel.TypeFeishu, ResolverSet{
		Installation: h.inst,
		Identity:     h.ident,
		Dedup:        dedup,
		Session:      h.binder,
		Audit:        h.audit,
		Replier:      h.replier,
		Typing:       h.typing,
		Media:        h.media,
		OriginType:   "lark_chat",
	})

	msg := p2pMessage(t)
	for i := 0; i < deliveries; i++ {
		if err := h.router.Handle(context.Background(), msg); err != nil {
			t.Fatalf("delivery %d: unexpected error: %v", i, err)
		}
	}

	// The first (claimed) delivery resolves media on a detached goroutine;
	// wait for it so the media count is not racy. Redeliveries never reach
	// the media step, so no further calls can arrive after this one.
	select {
	case <-h.media.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first delivery never reached media resolution")
	}

	if dedup.claims != deliveries {
		t.Errorf("claims = %d, want %d (one per delivery)", dedup.claims, deliveries)
	}
	if h.tasks.calls() != 1 {
		t.Errorf("run triggers = %d, want 1", h.tasks.calls())
	}
	if h.binder.appendCalls() != 1 {
		t.Errorf("appended turns = %d, want 1", h.binder.appendCalls())
	}
	dups := 0
	for _, r := range h.audit.drops {
		if r == DropReasonDuplicate {
			dups++
		}
	}
	if dups != deliveries-1 {
		t.Errorf("duplicate drops = %d, want %d", dups, deliveries-1)
	}
	if got := h.media.calls(); got != 1 {
		t.Errorf("media resolutions = %d, want 1 (only the claimed delivery resolves)", got)
	}
}

// toInstaller routes by the app_id carried in the message's raw envelope, the
// way one InfoFlow group message is delivered once per robot installation.
type toInstaller struct {
	byAppID map[string]ResolvedInstallation
}

func (f *toInstaller) ResolveInstallation(_ context.Context, msg channel.InboundMessage) (ResolvedInstallation, error) {
	var env struct {
		AppID string `json:"app_id"`
	}
	_ = json.Unmarshal(msg.Raw, &env)
	inst, ok := f.byAppID[env.AppID]
	if !ok {
		return ResolvedInstallation{}, ErrInstallationNotFound
	}
	return inst, nil
}

// toAddressing answers the group verdict per installation: the robot the AT
// node named is addressed; every other robot in the group drops.
type toAddressing struct {
	addressed map[string]bool
	calls     int
	mu        sync.Mutex
}

func (f *toAddressing) GroupAddressedToBot(_ context.Context, inst ResolvedInstallation, _ channel.InboundMessage) (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.addressed[util.UUIDToString(inst.ID)] {
		return true, "at_agent_match"
	}
	return false, "at_agent_miss"
}

// Two robot installations in one group each receive the same platform message
// (InfoFlow's all-messages forward stream). Across installations exactly one
// run may exist: the named robot runs, the other drops before identity,
// session or media. Dedup does not help here — each installation has its own
// (installation_id, message_id) key — the trigger gate does.
func TestTO_Router_TwoRobotsOneGroupProduceOneRunTotal(t *testing.T) {
	h := newHarness(t)
	instA := activeResolved(t)
	instB := activeResolved(t)
	instB.ID = uuidFromString(t, "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	installer := &toInstaller{byAppID: map[string]ResolvedInstallation{
		"appkey-A": instA,
		"appkey-B": instB,
	}}
	addressing := &toAddressing{addressed: map[string]bool{
		util.UUIDToString(instA.ID): true,
	}}
	dedup := &toDedup{}
	h.media.noMedia = true
	h.router.Register(channel.TypeFeishu, ResolverSet{
		Installation: installer,
		Identity:     h.ident,
		Dedup:        dedup,
		Session:      h.binder,
		Audit:        h.audit,
		Replier:      h.replier,
		Typing:       h.typing,
		Media:        h.media,
		Addressing:   addressing,
		OriginType:   "lark_chat",
	})

	deliver := func(appID string) {
		msg := p2pMessage(t)
		msg.Source.ChatType = channel.ChatTypeGroup
		msg.Source.ChatID = "g:123"
		msg.MessageID = "g-1"
		msg.AddressedToBot = true // adapter passed: the AT node names an agent
		msg.Raw = []byte(`{"app_id":"` + appID + `"}`)
		if err := h.router.Handle(context.Background(), msg); err != nil {
			t.Fatalf("%s: unexpected error: %v", appID, err)
		}
	}
	deliver("appkey-A") // the robot the AT node named
	deliver("appkey-B") // the other robot in the group

	if h.tasks.calls() != 1 {
		t.Errorf("run triggers across two installations = %d, want 1", h.tasks.calls())
	}
	if h.binder.appendCalls() != 1 {
		t.Errorf("appended turns = %d, want 1 (only the addressed robot stores a turn)", h.binder.appendCalls())
	}
	notAddressed, duplicates := 0, 0
	for _, r := range h.audit.drops {
		switch r {
		case DropReasonNotAddressedInGroup:
			notAddressed++
		case DropReasonDuplicate:
			duplicates++
		}
	}
	if notAddressed != 1 {
		t.Errorf("not_addressed_in_group drops = %d, want 1 (the other robot)", notAddressed)
	}
	if duplicates != 0 {
		t.Errorf("duplicate drops = %d, want 0 (per-installation dedup keys differ)", duplicates)
	}
	if addressing.calls != 2 {
		t.Errorf("GroupAddressedToBot calls = %d, want 2 (one per delivery)", addressing.calls)
	}
}
