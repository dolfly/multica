# InfoFlow group trigger gate and inbound idempotency (DO-303)

Symptom (dolfly, 2026-12-04): in a real InfoFlow group with a robot present, one
message produced several runs and several replies, and the robot behaved as if it
read every group message to "understand the context".

This document records the mechanism the fix enforces, where each guarantee lives,
what it costs at upgrade time, and how to reproduce the before/after.

## Root cause

`server/internal/integrations/infoflow/inbound.go` hard-coded the group
addressing verdict:

```go
AddressedToBot: true,   // "InfoFlow routes group messages only to the robot they address"
```

That assumption holds for a plain group delivery, but not for the all-messages
forward stream (`eventtype=ALL_MESSAGE_FORWARD`), which delivers **every** group
message to **every** robot subscribed to it. With the flag pinned to `true`, the
engine's group filter (`engine/router.go`, step 3) never fired, so idle group
chatter reached identity resolution, a chat session and the debounced run
trigger. The same message also reached each robot in the group separately, which
is the "several replies for one input" half of the report.

## Mechanism

The pipeline order is unchanged: installation route → two-phase dedup → group
addressing → identity + membership → invoke permission → session → append + mark
→ `/issue` → debounced run. Two gates do the work.

### 1. Trigger gate (payload level, adapter)

`inboundFromEventDetailed` extracts the group body's addressing nodes into
`rawEvent.Addressing` and derives the first-pass verdict:

| Body evidence | Verdict | Reason |
| --- | --- | --- |
| direct message | addressed | `private` |
| `AT` node with `atall` | addressed | `at_all` |
| `AT` node with `atusers` / `atuserids` | addressed | `at_user` |
| `AT` node with `atagentids` | addressed | `at_agent` |
| `CMD` node with `targetAgentId` | addressed | `command_target` |
| `CMD` node without a target | addressed | `command` |
| first non-blank line is `/help`, `/new`, `/clear`, `/issue` | addressed | `trigger_prefix` |
| none of the above | **dropped** | `not_addressed` |

Both the documented v37 spelling (`atusers`) and the older `atuserids` /
`atagentids` spellings are accepted, as is the legacy
`message.header.extra.at` form, because the transport is protocol-open and the
provider's own senders disagree on the key. A directive lookalike
(`/newspaper`) is chatter: the token must end at a separator.

A `false` verdict is not dropped in the adapter — it is persisted on the
`InboundMessage` and the engine drops it at step 3, before identity, a session,
media resolution or a run. That keeps one drop path, one audit row and one log
line for every reason.

Not a trigger (deliberately, per the confirmed gate): a quoted reply to a robot
message without an `@`, and a message that only forwards a robot message. The
gate is `@` / assigned / directive / private; widening it needs a signal the
adapter does not have (whether the quoted message id is one of this robot's
outbound messages), so it stays a follow-up rather than a guess.

### 2. Identity-aware refinement (installation level, engine hook)

An InfoFlow event never says which robot it was delivered to, so a named `AT` /
`CMD` node alone cannot tell "@ me" from "@ the other robot". The installation
row can: `channel_installation.config` gains an optional `robot` block
(`agent_id`, `user_ids`) learned once at install time from the robot detail API
(`client.Bot.Robot.GetInfo`, best effort, 3s budget, never fails the install).

`engine.GroupAddressing` is an optional `ResolverSet` capability. When a set
implements it, the router asks it for the final group verdict; when it does not,
the adapter's flag stands (Feishu, Slack, DingTalk, Telegram, WeCom, Weixin are
untouched). The InfoFlow implementation narrows a named node to this
installation's robot:

| Evidence | Robot identity known | Verdict |
| --- | --- | --- |
| `atall` | either | addressed (`at_all`) — explicit broadcast |
| `atagentids` names this robot | yes | addressed (`at_agent_match`) |
| `atusers` names this robot | yes | addressed (`at_user_match`) |
| `CMD` targets this robot | yes | addressed (`command_target_match`) |
| **any** judged namespace names only others | yes | **dropped** (`at_agent_miss` / `at_user_miss` / `command_target_miss`) |
| named, identity unknown (row predates the probe) | no | addressed (`addressed_without_identity`) |
| no addressing node | either | adapter verdict (`adapter_verdict`) |

Every namespace the installation can judge is evaluated, and one hit settles
it: a message that names me in *any* namespace is addressed to me, even when the
same node names somebody else in another one (`@botA @botB`, where I am botB by
uuap id and botA is another agent by agent id). A message is dropped only when
**every** namespace this installation can judge names somebody else — the
"only names others → drop" and "identity unknown → permissive" directions are
tested explicitly.

Unknown identity is deliberately permissive: a missing `robot` block must never
turn into a dropped message that was meant for us.

### 3. Idempotency (unchanged, now covered by tests)

`channel_inbound_message_dedup` is a two-phase, owner-fenced claim keyed on
`(installation_id, message_id)`; the claim is marked processed inside the
`chat_message` transaction, so the durable turn and the mark commit together.
Redeliveries of the same message therefore lose the claim and are dropped as
`duplicate` before identity, session or media. The 60-second stale reclaim only
re-opens an *in-flight* claim, and the loser of that race fails its in-tx mark
(`ErrClaimLost`) rather than writing a second turn.

Multi-robot duplication is not a dedup problem — each installation has its own
key — it is the trigger gate above.

### 4. Context is bounded

The InfoFlow adapter never reads group history: `extractText` renders only the
current message's body, and there is no equivalent of the Feishu recent-context
enricher on this path. A task's input batch is the session's own unowned
`chat_message` rows for the current context revision, and a group session only
ever contains messages that passed the trigger gate. Bounding the trigger
therefore bounds the context: idle chatter is never stored, so it can never be
replayed into a prompt.

### 5. Observability

Two structured lines per group message, plus the durable audit row:

```
# adapter (infoflow/channel.go): bot_id is the AppKey
infoflow inbound trigger decision  channel=infoflow message_id=g-1 bot_id=appkey-A chat_id=g:123 decision=trigger reason=at_agent_match

# engine (channel/engine/router.go): authoritative final decision
channel router: inbound dropped     channel_type=infoflow message_id=g-1 event_id=g-1 installation_id=… chat_id=g:123 decision=drop reason=not_addressed_in_group addressing_reason=at_agent_miss
```

Counting from the log (noise vs. triggers):

```bash
grep -c 'infoflow inbound trigger decision.*decision=trigger' server.log
grep -c 'infoflow inbound trigger decision.*decision=drop'    server.log
```

Counting from the database (authoritative, per installation):

```sql
SELECT drop_reason, count(*) FROM channel_inbound_audit
WHERE channel_type = 'infoflow' AND received_at > now() - interval '1 hour'
GROUP BY 1 ORDER BY 2 DESC;

-- duplicate deliveries of one message (expect N-1 rows for N deliveries)
SELECT channel_message_id, count(*) FROM channel_inbound_audit
WHERE channel_type = 'infoflow' AND drop_reason = 'duplicate'
GROUP BY 1 HAVING count(*) > 1;
```

## Upgrade and rollback

- No new table, no new column, no migration. `channel_installation.config` is an
  opaque JSON blob; the `robot` key is optional and ignored by older binaries.
- Existing installations have no `robot` block, so their gate stays permissive
  (any `AT` node counts) until the bot is saved again — re-saving the
  installation in the UI re-runs the probe and backfills the identity. Until
  then the fix still removes idle-chatter ingestion, which is the reported
  symptom.
- Rollback is a single revert of this change; the persisted `robot` block is
  inert without the code that reads it.
- Private messages and the Feishu / DingTalk / Slack / Telegram / WeCom / Weixin
  adapters are unaffected: the engine hook is optional and no other set
  implements it.

## Reproducing (before / after)

The gate is pure payload work, so the reproduction is a table test rather than a
live tenant:

```bash
cd server
go test ./internal/integrations/infoflow/ -v -run 'TestInboundFromEvent_GroupAddressing|TestGroupAddressingResolver'
go test ./internal/integrations/channel/engine/  -v -run 'TestRouter_GroupAddressing|TestRouter_SameMessageDeliveredNTimesProducesOneRun'
```

Expected: every addressed shape yields `addressed=true` with its reason; idle
chatter yields `not_addressed`; the two-robot case yields `at_agent_match` for
the addressed installation and `at_agent_miss` for the other; five deliveries of
one message yield one run trigger and four `duplicate` drops.

Before the change, `AddressedToBot` was `true` for every group message, so the
engine's group filter never ran and each delivery of a forwarded message reached
the run trigger.

## Test coverage

| Area | Test |
| --- | --- |
| Payload trigger gate, all shapes | `infoflow.TestInboundFromEvent_GroupAddressing` |
| Directive prefix vs. lookalike | `infoflow.TestHasExplicitTriggerPrefix` |
| No addressing node | `infoflow.TestExtractGroupAddressing_IgnoresNonAddressingParts` |
| Direct message always addressed | `infoflow.TestInboundFromEvent_PrivateAlwaysAddressed` |
| No group history in context | `infoflow.TestInboundFromEvent_GroupContextIsOnlyThisMessage` |
| Identity-aware narrowing | `infoflow.TestGroupAddressingResolver` |
| Unknown identity stays permissive | `infoflow.TestGroupAddressingResolver` (last two cases) |
| Two robots, one group | `infoflow.TestGroupAddressingResolver_TwoRobotsInOneGroup` |
| Identity probe parsing / failure | `infoflow.TestParseRobotIdentity`, `infoflow.TestProbeRobotIdentity_*` |
| Engine hook overrides adapter | `engine.TestRouter_GroupAddressingHookOverridesAdapterVerdict` |
| Engine hook can ingest | `engine.TestRouter_GroupAddressingHookCanIngestWhatAdapterDropped` |
| No hook keeps adapter verdict | `engine.TestRouter_NoAddressingHook_TrustsAdapterVerdict` |
| N deliveries → 1 run | `engine.TestRouter_SameMessageDeliveredNTimesProducesOneRun` |