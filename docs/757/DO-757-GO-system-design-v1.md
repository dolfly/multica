# DO-757 系统设计说明：自托管账单套餐与席位管理入口

- 版本：v1
- 作者：GO（开发）
- 上游卡：DO-757（DO-755 方案 B 的前端补齐）
- 关联：DO-755（self-hosted license 后端，已合入 `dev`）

## 1. 概述

DO-755 已落地自托管 license 模式：本地 plan/席位存储 + `PUT /api/cloud-subscriptions/license`（owner/admin、human-only）管理，Stripe 端点 403 `self_hosted_no_stripe`。但账单 tab 的升级入口由 summary 的 `available_actions` 驱动，自托管下后端全量置 false，导致产品内没有任何套餐/席位调整入口。

DO-757 在 Settings → 账单与套餐 tab 为 workspace owner / admin 增加「套餐与席位管理」区块，可改 plan（free/pro/business/scale）与已购席位数，保存后调 `PUT /license` 并用响应刷新 summary。

## 2. 设计决策

### 2.1 自托管模式判定（前端信号）

后端 self-hosted license 模式成立条件为 `SelfHostedSubscriptions != nil && !CloudClient.Enabled()`（即未配置 `MULTICA_CLOUD_URL` 且 `billing_workspace_subscriptions` 开启）。前端复用既有配置信号 `daemonSetupTarget`：

- 官方云 → `cloud`；自托管部署 → `self_host`（`server/internal/handler/config.go`）。
- 入口渲染条件：`daemonSetupTarget === "self_host"` 且当前成员角色为 `owner`/`admin`。

这样官方云（Stripe 流程）行为完全不变——无论 `available_actions` 为何值都不会出现该入口，避免与 Stripe Checkout 冲突。写操作的角色仍由服务端 `RequireWorkspaceRole(owner/admin)` 二次校验，前端门控只是展示层。

> 边界：自托管部署若另行配置 `MULTICA_CLOUD_URL`（私有云代理），`daemonSetupTarget` 仍为 `self_host`，但 `PUT /license` 会 404。此组合不是本 fork 的受支持部署形态，超出本卡范围，见 §6。

### 2.2 UI 组成

复用既有 `SettingsSection` + `Select`（Base UI）+ `Input` + `Alert` 组件，无 JO 视觉设计：

- plan 下拉：`free`/`pro`/`business`/`scale`，文案复用 `planLabel` 的 i18n。
- seats 数字输入：付费套餐要求 ≥1；`free` 时禁用并强制置 0（对齐后端 `SetPlan` 语义）。
- 保存按钮：客户端做轻量校验（非法/负数/付费 0 席）禁用；服务端 400 兜底展示。
- 成功后展示成功提示；失败展示错误 alert。

### 2.3 表单初始化与刷新

- 表单随 summary 加载初始化一次（按 `workspaceId:subscriptionVersion` 去重），避免 `refetchOnWindowFocus` 的后台刷新覆盖用户未保存的编辑。
- 保存成功后 mutation 的 `onSuccess` 用响应中的新 summary `setQueryData` 立即替换缓存并 `invalidateQueries` 整个订阅作用域 + `invalidatePlanReads`，plan 卡、席位用量、限额随之刷新。

### 2.4 错误处理

后端 400 通过 `writeError` 返回 `{"error": msg}`（无稳定 code），msg 为面向用户的可读英文句子：

- `plan must be free, pro, business, or scale`
- `a paid plan requires at least one purchased seat`
- `seats cannot be negative`

前端用 `clientErrorMessage(err)`（仅 4xx 返回服务端 message，5xx/传输失败返回 undefined）直接展示，缺失时回退到本地化通用文案。三种错误在 UI 层已通过下拉约束 + 客户端校验基本前置拦截，后端文案作为兜底。

## 3. 数据流

```
owner/admin (self_host)
  └─ Settings → 账单与套餐 tab
       └─ 选择 plan + seats → 保存
            └─ PUT /api/cloud-subscriptions/license {plan, seats}
                 └─ 200 → 新 WorkspaceSubscriptionSummary
                      └─ setQueryData(summary) + invalidate(订阅作用域)
                 └─ 400 → clientErrorMessage 展示
```

## 4. 改动文件清单

- `packages/core/types/billing.ts`：新增 `SelfHostedWorkspacePlan`、`SetSelfHostedWorkspaceSubscriptionRequest`。
- `packages/core/types/index.ts`：导出新类型。
- `packages/core/api/client.ts`：新增 `setSelfHostedWorkspaceSubscription`（`PUT /license`，按 `WorkspaceSubscriptionSummarySchema` 解析）。
- `packages/core/billing/workspace-subscription-mutations.ts`：新增 `useSetSelfHostedWorkspaceSubscription`。
- `packages/views/settings/components/billing-tab.tsx`：新增 self-hosted 门控 + 表单区块 + 提交/错误处理。
- `packages/views/locales/*/billing.json`：新增 `workspace.license` 键（9 个 locale）。

## 5. 测试

- `packages/views/settings/components/billing-tab.license.test.tsx`：渲染门控（owner/member/cloud）、初始化、保存流程、错误路径、付费 0 席禁用、free 置 0。
- `packages/core/api/schema.test.ts`：`setSelfHostedWorkspaceSubscription` 请求体与 summary 解析回读。
- `packages/views/test/billing-tab-harness.tsx`：为 `useSetSelfHostedWorkspaceSubscription` 补 mock，并默认 `daemonSetupTarget: unknown`（不影响既有测试）。

## 6. 风险与未覆盖

- 私有云代理（自托管 + `MULTICA_CLOUD_URL`）组合未覆盖：入口会显示但 `PUT /license` 404。非受支持形态，如需要可单开卡。
- 后端错误为英文原文（无稳定 code），未做逐语 i18n；如后续要求多语言可给 `writeError` 补 code。
- PO 回归（真浏览器实测 + 截图）归 `rd_verify`，不属本步。
