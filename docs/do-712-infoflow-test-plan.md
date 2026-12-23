# DO-712 rd_test 测试计划与用例（TO 独立验证）

范围：PR [#361](https://github.com/dolfly/multica/pull/361)（`do-712-infoflow-ws-and-history` → `dev`），
`server/internal/integrations/infoflow` 两处改动——① WS 会话短命循环修复；② 群内 @ 触发回溯历史上下文。

验证方式：只读独立实取（SDK 源码、引擎 Supervisor 源码、本地 `go test -race`），不采信开发自述。
本文档与开发实现分开提交（测试侧 PR），符合「测试环境不动开发代码」。

## 验收标准 → 验证映射

| # | 验收标准 | rd_test 验证手段 | 结论 |
| --- | --- | --- | --- |
| 1 | 不再出现 `connect failed (endpoint)` 短命循环，uptime ≥ 1min | 代码层：SDK v0.2.2 `session.go` Connect 语义（Phase-2 即返回）+ Supervisor 契约（Connect 返回即记 uptime 并重拨）交叉印证根因；修复后 Connect 阻塞至 ctx 取消由单测钉死。**生产日志侧**属部署后回归（rd_verify） | 代码层通过 |
| 2 | @ 机器人 → 入站且 run 上下文含回溯历史 | 适配层：`onEvent` 端到端用例（dev + TO）证明 @ 消息 `Text` 内联 `<recent_context>`；audit/run 侧属部署后回归 | 代码层通过 |
| 3 | 未 @ 普通群消息不建 run | 适配层：`TestOnEventIdleGroupMessageRecordedButDeliveredUnchanged` 证明 `AddressedToBot=false` 且文本原样交付引擎门禁；引擎门禁（DO-303）本 PR 未触碰 | 通过 |
| 4 | 回溯有界（20 条 / 15 分钟，去重、正序、可配置） | 默认值常量 + 生产接线 `router.go` 零值走默认；上限/窗口/去重/边界由用例钉死 | 通过 |
| 5 | 代码改动走 PR（mergeable + merge commit） | PR #361 MERGEABLE/CLEAN；仓库惯例 dolfly merge commit 合入。**注意：仓库 CI 不对 dev 目标的 PR 触发（见下）** | 有条件 |

## 开发侧用例（PR #361 自带，11 个测试函数）

Connect 阻塞/错误/守卫、Disconnect no-op、缓冲大小/窗口/去重/触发排除、富化只动 `Text`、`onEvent` 端到端内联。

## TO 独立补充用例（12 个，本 PR 新增）

角度刻意错开开发：开发测「单元行为」，TO 测「Supervisor 生命周期契约 + 并发 + 边界语义」。

### `channel_connect_lifecycle_test.go`（5）

| 用例 | 钉住的契约 |
| --- | --- |
| `TestInfoFlowSupervisedRedialCycleTearsDownEverySession` | 模拟 Supervisor 3 个完整拨号周期（Connect→cancel→Disconnect），每周期 session 恰好拆除 1 次——生产泄漏（Disconnect no-op）的回归守卫 |
| `TestInfoFlowDoubleDisconnectTearsDownOnce` | Channel 契约「safe to call more than once」 |
| `TestInfoFlowSessionSurvivesUntilDisconnect` | ctx 取消后 session 不隐式关闭，拆除唯一归属 Supervisor 的 Disconnect |
| `TestInfoFlowConnectHonoursCancellationDuringDial` | 租约丢失 mid-handshake 取消 → Connect 有界返回（supervisor.go 的 cancelRun 逃生口） |
| `TestInfoFlowPrivateMessageBypassesGroupHistory` | 私聊不进群缓冲，群/私上下文互不透漏 |

### `group_history_robustness_test.go`（7）

| 用例 | 钉住的契约 |
| --- | --- |
| `TestGroupHistoryBufferConcurrentStress` | 8 写 3 读并发下（SDK dispatch vs 引擎 handler）每群 ≤ cap 且无重复 id（`-race` 必跑） |
| `TestGroupHistoryBufferChatIsolation` | 热群超 cap 不挤压冷群 |
| `TestGroupHistoryWindowBoundary` | 窗口边界语义：恰好 cutoff 保留、早 1ns 丢弃 |
| `TestGroupHistoryTriggerRecordTrimsStaleBeforeInline` | 生产调用序（先 record 触发消息再 inline）使超窗静默群的陈旧消息不进入上下文 |
| `TestGroupHistoryRedeliveredTriggerNotDuplicated` | 平台重推同一 @ 消息：自身/次轮上下文均只出现一次 |
| `TestInlineRecentContextEmptyTriggerText` | 空 Text 防御路径：块即全文、无前导空行 |
| `TestOnEventIdleGroupMessageRecordedButDeliveredUnchanged` | 验收 #3 适配层半边：已记录但交付引擎的文本逐字节不变、`AddressedToBot=false` |

## 运行方式

```bash
cd server
go test -race -count=1 ./internal/integrations/infoflow/...
```

实测（2026-12-22，go1.27.3 linux/amd64）：全部通过；`go vet` / `gofmt` 干净；`go build ./...` 通过。

## 已知边界 / 遗留（不阻断）

1. **CI 盲区**：`.github/workflows/ci.yml` 的 `pull_request` 仅挂 `main`，目标为 `dev` 的 PR（如 #361）无任何 PR 检查；保障依赖本地 `-race` 全量 + 合并后 dev push 触发的 CI。建议后续把 `pull_request.branches` 加 `dev`（流程改进，不属本卡）。
2. **缓冲的窗口修剪惰性**：`recent()` 本身不按时间修剪，依赖「触发消息先 record」的生产调用序完成修剪（已有用例钉死该语义）；长期静默群的条目在下一条消息到达前驻留内存（每群 ≤20 条，有界）。
3. **`<recent_context>` 为纯文本内联**：群成员消息原样进入模型上下文，块标签不构成安全边界（与群聊内容本身同源，属提示词卫生建议）。
4. **生产验收**（uptime、audit `decision=trigger`、群内实测）只能在部署后回归，归 rd_verify（PO）。

## 回归风险评估

改动面集中在 infoflow 适配层（4 文件，+596/-8），未触碰引擎、DB schema、其它通道。
`Disconnect` 由 no-op 变为真实拆除：唯一行为变化，已被生命周期用例覆盖；
SDK 内部自动重连（无限次、120s 间隔）继续负责瞬断恢复，通道层不再感知瞬断。

---

# 第二轮（PO 退回后）：真实 @ 结构解析 + 机器人身份回填

范围：PR [#364](https://github.com/dolfly/multica/pull/364)（`do-712-infoflow-at-parse` → `dev`）。
PO rd_verify 实证两处独立缺陷：A. 适配器只认文档契约形状（`message.body` + `atuserids` + `content`），
认不出线上真实形状（`message.content.blocks[]` 的 `agentId`/`robotName`/`text` + `ext.mentions[]`）；
B. `parseRobotIdentity` 只剥一层 `data` 信封（真实为两层），身份探测永远 nil → 门禁永久宽松 → 群内双 bot 互相唤醒。

## 第一轮教训（流程改进已落地）

PO 指出：一轮 fixture 100% 按文档契约手写、从未覆盖真实 payload——缺陷因此通过 rd_test。
二轮 TO 独立用例**全部以 PO 逐字节抓取的生产 payload 为基准**（见 `inbound_production_capture_test.go` 顶部常量）。

## TO 二轮独立用例（8 函数 / 16 断言点，测试 PR 随本卡提交）

| 用例 | 钉住的契约 |
| --- | --- |
| `TestProductionCapture_AtJianzhuAddressed` | 逐字节真实捕获（@见著，content 对象形态）→ addressed、text 提取（去 @、TrimSpace）、CommandText 同步 |
| `TestProductionCapture_AtJianzhuContentAsString` | 同一捕获 content 以 JSON 字符串形态传输 → 同样可解析 |
| `TestProductionCapture_PlainTextMentionNeverTriggers` | 真实负例（手打 `@mika `，mentions 空）→ 永不触发 |
| `TestProductionCapture_TwoBotsOneMention` | 生产双 bot 场景：一条真实 @见著 经 resolver，见著(43120) `at_agent_match` 触发、DO(56936) `at_agent_miss` 丢弃——双触发修复的端到端证明 |
| `TestProductionCapture_AtDOSelectsDO` | 镜像：@DO 触发 DO、见著丢弃；robotName 不漏入 text |
| `TestProductionCapture_MentionsOnlyAddressing` | 无 AT 块、仅 `ext.mentions` → 仍判定 addressed（冗余权威源） |
| `TestGroupMessageParts_LegacyAndLiveUnion` | 同一消息同时带文档 body 与真实 blocks：文本按优先级取 body，addressing 取去重并集 |
| `TestParseRobotIdentity_DeepNestingAndTermination` | 三层信封、data 为 string/null/array、裸 body 等 8 形态全部有界终止 |
| `TestBackfillRobotIdentity_WriteReadRoundTrip` | 自愈合闭环：回填写入的 JSON == `robotIdentityFromConfig` 可读 == resolver 可用（写读格式不一致则门禁依旧宽松） |
| `TestProductionCapture_AgentIdStringTolerated` | agentId 字符串形态容错；垃圾 id 绝不猜测 |

运行：`cd server && go test -race -count=1 ./internal/integrations/infoflow/...`（go1.27.3 实测全绿）。

## 遗留（不阻断）

- `extractMedia` 仍只读 `message.body`，真实 `content.blocks` 里的图片/文件未扩展（GO 已声明，PO 修复规格未列，属既有行为）。
- 身份回填发生在 channel 工厂 build 时（best-effort，探针 3s/写库 5s 超时，失败仅 warn）；部署后两条存量安装在首次建链时自愈，rd_verify 可核对 `config.robot` 已写回 + @ 单 bot 单触发。
- `extractText` 兜底：`content` 为「无 blocks 键的 JSON 字符串」时整串落入 Text（理论形态，线上未见；建议级）。

---

# 第三轮（生产实抓 WS 帧）：robotid + targetAgentId

范围：PR [#366](https://github.com/dolfly/multica/pull/366)（`do-712-infoflow-live-ws-shape` → `dev`）。
根因（PO 生产 tcpdump 实抓坐实）：round-2 解析照「平台读接口」形状写，而生产 WS 事件帧是另一套——
AT 块在 `message.body[]`、@ 标识是 `robotid`（机器人 IM id）+`name`、定向事件 `MESSAGE_RECEIVE` 带顶层
`targetAgentId`；一条群消息平台发 `ALL_MESSAGE_FORWARD`（全员、无 target）与 `MESSAGE_RECEIVE`（被 @ 者）两副本，
FORWARD 先到约 250ms 且同 message_id 先占去重 → FORWARD 副本必须凭 `robotid` 判定「@ 的是不是我」。

## 修复核对（TO 逐行 diff 审查）

- AT 块读 `robotid`→`AtRobotIDs`；顶层 `targetAgentId`→`TargetAgentID`；resolver 增 `at_robot_match`/`at_robot_miss`；
  `robotIdentity` 增 `ImID`（详情 API `imId`），回填条件改为「缺 ImID 即重探测」——fix.4 存量安装自动补 IM id。
- 一处确认无虞：真实帧 `header.messageid` 是**数字**（开发模板 fixture 误作字符串）；SDK dispatcher
  用 `UseNumber()` 解码、`firstString` 有 `json.Number` 分支，数字 id 正确强制为字符串（本批测试钉死）。

## TO 三轮独立用例（5 函数 / 20 断言点，测试 PR 随本卡提交）

**按 PO 回归守卫：fixture 全部来自 PO 逐字节实抓的 7 帧**（仅裁剪适配器不读的 infoflowSign/opencode，PO 明确授权）。

| 用例 | 钉住的契约 |
| --- | --- |
| `TestWSFrames_ByteExactDecode` | 7 帧逐字节过 SDK dispatcher+适配器：数字 messageid 强制为字符串、chat `g:13851200`、sender、text 提取（AT 块不漏入） |
| `TestWSFrames_GateMatrix` | 7 帧 × 双安装全投递矩阵：@ 我 `at_robot_match`、@ 它 `at_robot_miss`；多 @ 的 FORWARD 副本双 bot 均触发（DO 根本收不到定向 RECEIVE 的场景） |
| `TestWSFrames_ForwardAloneDeliversRun` | 按实抓时序（FORWARD 先到）模拟：仅凭 FORWARD 副本即产出可下发 run，raw addressing 带目标 robotid |
| `TestWSFrames_PlainTextDerivationNotAddressed` | 从真实帧派生纯文本变体（去 AT 块）→ 不触发但仍解码（群聊上下文不丢） |
| `TestBackfill_MissingImIDReprobes` | fix.4 身份（仅 AgentID）必重探测补 ImID；完整身份跳过 |
| `TestRobotIdentity_ImIDRoundTrip` | 详情 API `imId` → 解析 → 回填写入 JSON → 读回 → resolver 判真实帧，写读判三方一致 |

运行：`cd server && go test -race -count=1 ./internal/integrations/infoflow/...`（go1.27.3 实测全绿）。

## 验收口径微调（GO 提醒，PO 已认同语义）

「该 message_id 无 drop 行」需修正：定向 RECEIVE 晚于 FORWARD 会被去重成 `drop_reason=duplicate`，另一 bot 的
FORWARD 落 `at_robot_miss`——这是「一条消息多副本+去重」的固有结果。判据应为：
**`decision=trigger > 0` + 新建 run 含 `<recent_context>` + 跨 bot 不误唤醒**。

## 遗留（不阻断）

- `header.at.atrobotids` 真实帧中恒为空数组，解析未读该字段；若平台未来填充，可作第三冗余源（建议级）。
- 身份未知（探针失败）时门禁保持宽松 fail-open（既有语义，回填后自愈）。
- `extractMedia` 仍只读 `message.body` 的媒体部件（真实帧未含媒体，既有行为）。
