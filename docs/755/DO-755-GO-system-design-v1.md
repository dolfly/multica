# DO-755 自托管订阅计费后端（本地 license）系统设计

- 卡号：DO-755
- 方案：B（本地 license / 管理员托管，无 Stripe，dolfly 已确认）
- 版本：v1
- 执行：GO（研发小队）

## 1. 背景与目标

`billing_workspace_subscriptions`（`FF_BILLING_WORKSPACE_SUBSCRIPTIONS`）门控整条
workspace 订阅计费链路，当前实现全部是 multica-cloud 的透传代理。自托管（无
`MULTICA_CLOUD_URL`）开启该 flag 后，订阅端点 fail-closed、entitlement 与
seatcapacity 均为 nil（无限额），等于一个不可用的计费入口。

本设计落地方案 B：在自托管部署下提供「本地 license / 管理员托管」后端——管理员通过
API 直接给 workspace 设 plan + 已购席位，本地 entitlement provider 与 seatcapacity
executor 从本地订阅事实推导额度执行。付款走线下 / 授权文件，Stripe 相关端点返回「不适用」。

## 2. 目标与非目标

**目标**

- 开启 flag 后，自托管 `/api/cloud-subscriptions/summary` 返回本地 plan / 席位 / 状态；
- 管理员可设 workspace plan + 已购席位，额度据此执行（成员上限、存储上限、guest 数、付费 feature 锁定逐条可复现）；
- 关闭 flag（默认）时行为与现状完全一致（fail-closed 保持），无回归；
- 改动只落 fork `dev`，不影响上游 main 同步。

**非目标（本版不做）**

- 不接 Stripe（Checkout / Portal / webhook / proration）——方案 A 另立；
- 不实现管理 UI（JO 不参与；后续需要再补）；
- 不执行 `autopilot_runs` / `app_tool_calls` / `api_requests` 三类计量型 gate（它们是 cloud
  私有的计量预算，无自托管对应物，保持 off = 无限额）；
- 不改变 flag 默认值（仍 `off`；生产实际开启属 L3，由 KO 部署前回帖申请 dolfly 放行）。

## 3. 组件与模块

### 3.1 数据模型（B1）

新增 `workspace_subscription` 表（fork 自有迁移 `server/migrations/900002_workspace_subscription.up.sql`，900000+ 保留区间）：

| 列 | 类型 | 说明 |
|---|---|---|
| workspace_id | UUID PK | 无外键（repo 规则 MUL-11569），删除时由应用删除计划显式清理 |
| plan | TEXT | `free/pro/business/scale` |
| purchased_seats | INT | 已购席位，>= 0 |
| subscription_version | INT | 单调递增，每次 Set 自增 |
| trial_started_at / trial_ends_at | TIMESTAMPTZ | 信息性 trial 窗口，成对存在 |
| cancel_at_period_end | BOOLEAN | 订阅标记取消 |
| created_at / updated_at | TIMESTAMPTZ | |

查询 `server/pkg/db/queries/workspace_subscription.sql`：`GetWorkspaceSubscription`、
`SetWorkspaceSubscription`（upsert + version 自增）、`DeleteWorkspaceSubscription`（接入
workspace 删除计划）。

### 3.2 本地 entitlement provider（B2）

新包 `server/internal/selfhostbilling`。`Service` 实现
`entitlement.Provider` / `FeatureProvider` / `Refresher` / `FreshRefresher` /
`PolicyRefresher` 全套接口。

- 无订阅行 ⇒ 视为 `free` 计划；
- `Gate`/`Feature` 每次现读订阅行（无缓存），`Refresh*` 与 `RefreshPolicy` 退化为普通读取 / no-op；
- 存储读失败按 `entitlement.Provider` 接口契约 fail-open（`off`，与 cloud 客户端一致）；
- 决策 `Reason` 为新增的 `local_license`，`SubscriptionVersion` 回传本地版本号供审计。

### 3.3 本地 seatcapacity executor（B3）

`Service` 实现 `seatcapacity.Executor`，以「人头 vs 已购席位」执行：

- 免费计划（或无订阅行）⇒ `Managed=false`（成员上限由 members gate 管）；
- 付费计划 ⇒ `Managed=true`，`ReserveInvitation` / `ClaimShareJoin` 按
  `members + pending_invitations + 1 <= purchased_seats` 判定，超限返回
  `capacity_full`（映射 409 `seat_capacity_full`）；`Consume` 恒放行（席位已由预约占用）；
- `RecoveryAvailable()` 恒 `false`：本地无跨服务 durable intent，恢复 worker 不启动；
- 计数失败返回 error（fail-closed，与 cloud 客户端一致）。

### 3.4 计费端点本地实现（B4）

- `GET /api/cloud-subscriptions/summary`：自托管 + flag on 时改由本地 `Summary` 应答，
  字段形状对齐前端 `WorkspaceSubscriptionSummary`（`packages/core/types/billing.ts`），
  `availableActions` 全 false，`seatCapacity` 仅付费计划返回；
- `PUT /api/cloud-subscriptions/license`（owner/admin）：管理员设 plan + seats（可选
  trial_ends_at / cancel_at_period_end），校验后落库并回刷新 summary；
- Stripe 相关端点（`/prices`、`/checkout-sessions`、`/seats/*`、`/plan-changes*`、
  `/portal-sessions`、`/trial`、`/autopilot-addon/*`）：自托管 + flag on 时返回 403
  `self_hosted_no_stripe`（替代泛化的 `cloud_runtime_not_configured`）。

## 4. 激活条件（wiring）

`server/cmd/server/router.go` 在 `MULTICA_CLOUD_URL == ""` 且
`billing_workspace_subscriptions` 全局开启（`FF_BILLING_WORKSPACE_SUBSCRIPTIONS`）时，
构造 `selfhostbilling.New(queries)` 并接入 `h.Entitlements` / `h.Features` /
`h.SeatCapacity` / storage quota。flag 是部署级开关（不是 per-workspace rollout），
关闭时两个 provider 均保持 nil，与现状完全一致。

## 5. Plan 目录（fork 自有默认值）

本仓不含 cloud 的商业 plan→limit 映射（README 明确「commercial inputs stay in Cloud」）。
自托管目录因此是 fork 自有默认值，集中在 `server/internal/selfhostbilling/plans.go`，
可按 fork 需要调整：

| 维度 | free | pro | business | scale |
|---|---|---|---|---|
| 成员上限 | 3（enforce） | 席位管 | 席位管 | 席位管 |
| guest 上限 | 0（enforce，且锁定 guests feature） | 不限 | 不限 | 不限 |
| 存储 | 1 GiB | 50 GiB | 500 GiB | 不限 |
| dashboard 历史 | 30 天 | 365 天 | 365 天 | 365 天 |
| 付费 feature | 全锁 | 全开 | 全开 | 全开 |

## 6. 一致性 / 并发

- 席位判定与 members gate 复用同一 `CountWorkspaceMemberSlots` 口径（member/guest 各自计数，
  互不占位），与 `member_limit.go` 保持一致；
- 席位写入走 `SetWorkspaceSubscription` 单行 upsert，version 自增，天然串行；
- 本地 provider 无缓存，plan 变更即时生效，无需 `RefreshPolicy` 协调。

## 7. 验收对应

- summary 不再 fail-closed ⇒ §3.4；
- 管理员可设 plan + 席位，成员/存储/guest/feature 逐条可复现 ⇒ §3.2–§3.5 及单测
  `server/internal/selfhostbilling/*_test.go`；
- flag off 无回归 ⇒ §4 激活条件 + 云/自托管两态分支；
- 只落 fork `dev` ⇒ 交付以 `dev` 为 base 的 PR，merge commit（双父、不 squash）。
