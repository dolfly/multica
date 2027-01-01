# DO-908 系统设计：Symphony 两条纪律落地

- 版本：v1
- 作者：GO（研发小队）
- 状态：随 PR 提交，自测通过后进 `rd_test`
- 来源：DO-802（Symphony 调研）→ 落地两条纪律

## 1. 概述

从 Symphony 的 SPEC 里只抄两条纪律，不 fork 其 Elixir 实现、不当长期依赖：

1. **派发前 preflight 校验**（SPEC §5 配置校验：派发前校验）——缺字段/前置未满足直接拒派，不留到 run 里炸。
2. **§9.5 三不动量**（Workspace Management 路径安全）——三条不变量落实为可查询、可断言的约束。

落点均为 Multica 现有编排层，不新增依赖、不引入外部框架。

## 2. 纪律一：派发前 preflight 校验

### 2.1 落点

- `server/internal/dispatch/reason.go`：新增稳定 reason code `preflight_failed`。
- `server/internal/service/preflight.go`（新增）：`PreflightDispatch(in IssueTriggerInput) (field string, code dispatch.ReasonCode)`——纯结构校验，无 I/O、无状态，确定性可测。
- `server/internal/service/issue_trigger.go`：`WillEnqueueRun` 入口首行调用 preflight，失败即拒派。
- `server/internal/handler/issue_trigger.go`：`logDeclinedIssueRun` 把缺失字段名写进受限服务端日志。

### 2.2 校验项

| 校验 | 缺失字段名（日志用） |
| --- | --- |
| workspace 绑定缺失 | `issue.workspace_id` |
| issue 主键缺失 | `issue.id` |
| 目标只写了一半（agent/squad 类型但无 id） | `issue.assignee_id` |
| 目标只写了一半（有 id 但无类型） | `issue.assignee_type` |

无目标（assignee 全空）或成员（member）指派的，**不算派发**，preflight 不拦，保持原有「不启 run」的短路。

### 2.3 契约

- 失败返回稳定 code `preflight_failed`，字段名只进服务端日志（见 `handler/admission.go` 的既有约定：精确原因上日志、不上 wire）。
- 语义类 admission（权限、runtime 就绪、parking）仍留在 `WillEnqueueRun`，本 gate 只负责「请求结构是否足以产出 run」。

## 3. 纪律二：§9.5 三不动量

落在 `server/internal/daemon/execenv/workspace_invariants.go`（新增），均为纯函数、可查询、可断言，并已接入 `Prepare` 作为 fail-closed 兜底。

| 不变量 | 函数 | 语义 |
| --- | --- | --- |
| ① cwd | `ValidateCwdWithinWorkspace(workspace, cwd)` | agent 启动前校验 cwd 在其 workspace 路径下，越界拒启 |
| ② root | `ValidatePathWithinRoot(root, path)` | workspace 路径绝对化 + 前缀校验 + 拒绝 `..`/符号链接逃逸 |
| ③ key | `SanitizeWorkspaceKey(key)` / `IsValidWorkspaceKey(key)` | 仅 `[A-Za-z0-9._-]`，其余换 `_`，被改动则追加 ≥64 位熵稳定 hash 后缀，幂等 |

### 3.1 不变量 ③ 细节

- 字母表 `[A-Za-z0-9._-]`，大小写保留；越界字符替换为 `_`。
- 被改动时追加 `-` + SHA-256(原始 key) 前 8 字节的 16 位 hex（64 位熵），使两个清洗后相同的原始 key 仍保持区分。
- 幂等：清洗后的 key 再清洗不变；同一输入同一输出。

> 说明：现有 `readablePathSegment` 已用「可读前缀 + taskKey 后缀」保证路径安全，charset 为 `[a-z0-9-]`、后缀 48 位。本函数是 §9.5 语义的独立、可查询实现，二者不互相替代、不改动既有冻结路径布局。

### 3.2 落地（defense in depth）

`Prepare` 在 `envRoot`/`workDir` 定稿后、agent 启动前，对**托管 env-root 流程**（`LocalWorkDir == "" && LocalWorktree == nil`）执行两条不变量：

- `ValidatePathWithinRoot(WorkspacesRoot, envRoot)` —— 不变量②；
- `ValidateCwdWithinWorkspace(envRoot, workDir)` —— 不变量①。

不变量③（key 清洗）在既有路径生成里已由 `readablePathSegment` + `taskKey` + `validateTaskRootRecord` 保障；新增的 `SanitizeWorkspaceKey` 作为可查询、可断言的独立实现，供后续以 §9.5 语义派生 key 时使用，本次不改变现有冻结路径。

`local_directory` / `local-worktree` 任务运行在用户自有路径上，由既有 `validateLocalPath` 限定，不套用托管不变量。

## 4. 验收对照

| 验收 | 实现 |
| --- | --- |
| 缺字段派发被 preflight 拦 + 给字段名 | `PreflightDispatch` 返回 `preflight_failed` + 字段名；`TestPreflightDispatchRefusesMissingField` 逐字段断言 |
| 三不动量各一断言 + 人为破坏可测 | `workspace_invariants_test.go`：三条各覆盖通过断言与 `..`/符号链接/脏 key/cwd 越界破坏用例 |

## 5. 测试

- `server/internal/service/preflight_test.go`：7 用例（含完整派发通过、四类缺字段、无目标/成员非派发）。
- `server/internal/daemon/execenv/workspace_invariants_test.go`：三条不变量，各含正例断言 + 破坏例。
- 环境说明：`execenv` 全量单测中 7 个 `TestPrepareLocalWorktree*` 用例因本机 git 2.34.1 < 2.40 的 `git merge-tree` 签名变化而失败，属环境前置缺口，与本改动无关；service/handler 全量单测需测试库（本机无 Postgres）。
