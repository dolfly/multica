package infoflow

// Independent acceptance tests written by TO (test role) for DO-303. They
// complement the developer's own tests with a cross-validation matrix focused
// on the confirmed trigger gate: group = @ this installation's robot /
// assigned / directive; private = always addressed; everything else dropped.

import (
	"context"
	"testing"

	"github.com/multica-ai/multica/server/internal/integrations/channel/engine"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// toInstall builds an installation whose robot identity is known: agent id 42,
// uuap user id "me-user".
func toInstall(t *testing.T) engine.ResolvedInstallation {
	t.Helper()
	return engine.ResolvedInstallation{Platform: db.ChannelInstallation{
		Config: mustJSON(t, installConfig{AppID: "appkey-A", Robot: &robotIdentity{AgentID: 42, UserIDs: []string{"me-user"}}}),
	}}
}

// A group message that names this robot in ANY addressing namespace is
// addressed, even when the same AT node also names somebody else in another
// namespace. The confirmed gate is "@机器人 AT 命中本安装": naming me via my
// uuap id while naming another agent by agent id is still naming me.
func TestTO_GroupAddressing_MixedNamespaceNamingMeIsAddressed(t *testing.T) {
	inst := toInstall(t)
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "me in atusers, other agent in atagentids",
			raw:  `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"mx-1","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[99],"atusers":["me-user"]},{"type":"TEXT","content":"@botA @botB 都在吗"}]}}`,
		},
		{
			name: "me in atagentids, other user in atusers",
			raw:  `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"mx-2","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[42],"atusers":["u-human"]},{"type":"TEXT","content":"@bot @张三 看下"}]}}`,
		},
		{
			name: "me and another agent both in atagentids",
			raw:  `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"mx-3","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[99,42]},{"type":"TEXT","content":"@botA @botB 开会"}]}}`,
		},
		{
			name: "me named across separate AT nodes",
			raw:  `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"mx-4","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[99]},{"type":"AT","atusers":["me-user"]},{"type":"TEXT","content":"两位都在"}]}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, verdict, ok := inboundFromEventDetailed("appkey-A", eventFromPayload(t, tt.raw))
			if !ok {
				t.Fatal("expected the message to decode")
			}
			if !verdict.Addressed {
				t.Fatalf("adapter verdict = not_addressed (%s), want addressed: the AT node names somebody", verdict.Reason)
			}
			addressed, reason := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), inst, msg)
			if !addressed {
				t.Errorf("GroupAddressedToBot() = drop (%s), want addressed: this robot is named in the message", reason)
			}
		})
	}
}

// The mirror image: when every identity-known namespace names only others, the
// message is chatter for somebody else and must be dropped before identity,
// session or run.
func TestTO_GroupAddressing_NamingOnlyOthersIsDropped(t *testing.T) {
	inst := toInstall(t)
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "other agent only",
			raw:  `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"no-1","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[99]},{"type":"TEXT","content":"@botB 部署"}]}}`,
		},
		{
			name: "human user only",
			raw:  `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"no-2","fromuserid":"m1"},"body":[{"type":"AT","atusers":["u-human"]},{"type":"TEXT","content":"@张三 看一下"}]}}`,
		},
		{
			name: "other agent and human user",
			raw:  `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"no-3","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[99],"atusers":["u-human"]},{"type":"TEXT","content":"@botB @张三"}]}}`,
		},
		{
			name: "command targeting another agent",
			raw:  `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"no-4","fromuserid":"m1"},"body":[{"type":"CMD","commandname":"deploy","targetAgentId":99},{"type":"TEXT","content":"deploy"}]}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, _, ok := inboundFromEventDetailed("appkey-A", eventFromPayload(t, tt.raw))
			if !ok {
				t.Fatal("expected the message to decode")
			}
			addressed, reason := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), inst, msg)
			if addressed {
				t.Errorf("GroupAddressedToBot() = addressed (%s), want drop: the message names only others", reason)
			}
		})
	}
}

// An AT node that carries no recognized addressee keys must not trigger: the
// transport is protocol-open, and an empty node is chatter, not a mention.
func TestTO_GroupAddressing_EmptyAtNodeIsNotAddressed(t *testing.T) {
	msg, verdict, ok := inboundFromEventDetailed("appkey-A", eventFromPayload(t, `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"e-1","fromuserid":"m1"},"body":[{"type":"AT"},{"type":"TEXT","content":"有人吗"}]}}`))
	if !ok {
		t.Fatal("expected the message to decode")
	}
	if verdict.Addressed {
		t.Errorf("adapter verdict = addressed (%s), want not_addressed for an empty AT node", verdict.Reason)
	}
	addressed, _ := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), toInstall(t), msg)
	if addressed {
		t.Error("engine verdict = addressed, want drop for an empty AT node")
	}
}

// A directive lookalike ("/newspaper") is chatter; only the exact directives
// gate the engine, and the token must end at a separator.
func TestTO_GroupAddressing_DirectiveLookalikeIsNotAddressed(t *testing.T) {
	for _, text := range []string{"/newspaper 订阅", "/issuelist", "/helpme"} {
		_, verdict, ok := inboundFromEventDetailed("appkey-A", eventFromPayload(t,
			`{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"lk","fromuserid":"m1"},"body":[{"type":"TEXT","content":"`+text+`"}]}}`))
		if !ok {
			t.Fatalf("%q: expected the message to decode", text)
		}
		if verdict.Addressed {
			t.Errorf("%q: adapter verdict = addressed (%s), want not_addressed", text, verdict.Reason)
		}
	}
}

// Unknown robot identity (an installation row written before the identity
// probe existed) must stay permissive: a named message is never dropped on a
// guess.
func TestTO_GroupAddressing_UnknownIdentityStaysPermissive(t *testing.T) {
	inst := engine.ResolvedInstallation{Platform: db.ChannelInstallation{
		Config: mustJSON(t, installConfig{AppID: "appkey-A"}),
	}}
	msg, verdict, ok := inboundFromEventDetailed("appkey-A", eventFromPayload(t, `{"groupid":123,"eventtype":"ALL_MESSAGE_FORWARD","message":{"header":{"msgtype":"text","messageid":"u-1","fromuserid":"m1"},"body":[{"type":"AT","atagentids":[99]},{"type":"TEXT","content":"@botB 部署"}]}}`))
	if !ok {
		t.Fatal("expected the message to decode")
	}
	if !verdict.Addressed {
		t.Fatal("adapter must pass a named AT node through")
	}
	addressed, reason := groupAddressingResolver{}.GroupAddressedToBot(context.Background(), inst, msg)
	if !addressed {
		t.Errorf("unknown identity must stay permissive, got drop (%s)", reason)
	}
}
