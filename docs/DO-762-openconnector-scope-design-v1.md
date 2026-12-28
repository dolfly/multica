# DO-762 OpenConnector 连接统一到 team/personal 作用域 + agent_apps 指派（设计 v1）

> 关联卡：DO-762 —— 让 OpenConnector 连接进入与 Composio 相同的 **team / personal 作用域 + `agent_apps` 指派** 模型，具备等价 API / 数据模型、assign/revoke 行为与「谁在用」可见性。
> 分支：`agent/go/do762-scope-agent`（fork `dev`）
> 交付物：本文档 + 代码实现 + 单元测试，随同一 PR 提交。

## 1. 目标与结论

DO-753 引入 OpenConnector 通道时，连接是**单租户、共享**的：`pkg/openconnector` 直接实时读 `GET /v1/connections`，Multica 侧无本地镜像，因此没有 workspace 归属、没有 owner、不能进 `agent_apps`。本卡把 OpenConnector 连接拉平到 Composio 的团队/个人账户模型：

- 连接有 **team / personal 作用域** 与 **owner（personal 时）**，落到本地 DB 镜像表。
- 连接可经 `agent_apps` 指派给 agent，指派/吊销行为与 Composio 一致。
- 「谁在用 / 谁连的」在 Apps 总览与网关解析两处都有同等可见性。
- 上游 OpenConnector 凭据仍是共享单租户（一个 service 一个 credential），**不在本卡改上游**；Multica 的 scope/owner 只是本地归属标注。

## 2. 数据模型：本地镜像表

新增 `openconnector_connection`（migration `900004`–`900007`），镜像 Composio 团队/个人账户拆法：

| 列 | 类型 | 说明 |
| --- | --- | --- |
| `id` | uuid pk | 镜像行 id（`connected_account_id` 的等价物，也作为 API 的 connection id） |
| `workspace_id` | uuid | 归属工作区 |
| `owner_user_id` | uuid nullable | personal 作用域的 owner；team 时为 NULL |
| `service` | text | OpenConnector provider slug（↔ toolkit slug） |
| `connection_id` | text | 上游 OpenConnector 连接 id（reconnect 会变） |
| `display_name` | text | 展示名（可空，前端回退到 service） |
| `status` | text | `active` / `expired` / `revoked` |
| `connected_by` | uuid | 实际发起连接的人（team 连接用于「谁连的」） |
| `connected_at` / `last_used_at` / `created_at` / `updated_at` | timestamptz | 时间戳 |

**唯一性（无外键，应用层约束）**：

- team：`(workspace_id, service)` where `owner_user_id IS NULL`（`900005`）
- personal：`(workspace_id, owner_user_id, service)` where `owner_user_id IS NOT NULL`（`900006`）
- 列表索引：`(workspace_id, status, service)`（`900007`）

语义对齐 Composio：`workspace_composio_connection`（team，`workspace_id` 唯一键）与 `user_composio_connection`（personal，`user_id` 唯一键）。不同点是 OpenConnector 一个 workspace 里**同一 service 可同时存在一条 team 与多条 personal 镜像**（对应多人各自 OAuth 到同一 provider），这在 Composio SaaS 里天然多项目，这里靠 `(workspace_id, owner_user_id, service)` 三元组表达。

## 3. 作用域与归属如何进入镜像

连接动作有三种入口，统一收敛到 `connectedapps.Service.RecordOpenConnectorConnection`：

1. **OAuth 连接（`/connect/init`）**：请求体带 `scope`（`team`/`personal`）+ `workspace_id`，经 `openConnectorConnectAttribution` 校验（team 要求 admin、personal 要求成员）后，把 `Attribution{Scope, WorkspaceID, OwnerUserID, ActorID}` 封进**签名 state**（`openconnector` 包 `stateClaims`）。公开 OAuth 回调无 session，靠 state 解出归属后写镜像。
2. **API key 连接（`/connect/api-key`）**：同请求体校验，成功后直接用 `owner`/`actor` 写镜像。
3. **密钥直连 / 面板**：不产生新行；仅当管理员在 OpenConnector 面板移除共享凭据时，`RevokeOpenConnectorService` 把该 service 全部镜像行置 `revoked`。

`Attribution` 字段贯穿 `BeginConnect` 与 `CallbackResult`，是「无 session 回调仍能定位归属」的承载体。

## 4. 连接 ↔ 作用域 ↔ agent_app 映射

- **assign**：与 Composio 完全同一张 `agent_apps` 表，`toolkit_slug = OpenConnector provider slug`，`account_scope` ∈ {`team`,`personal`}。指派、列示、取消指派走既有 `agent_apps` 接口，**零新 API**。
- **解析（resolveAccount）**：`resolveOpenConnectorAccount` 按 scope 走 `activeOpenConnectorTeamAccounts` / `activeOpenConnectorPersonalAccounts`（仅 `status = active`），与 Composio `resolveAccount` 的 team/personal 分支一一对应。
- **谁在用**：Apps 总览把 OC 镜像行并入 team/personal 列表（`connectionFromOpenConnector`），前端 `app-accounts-card` 复用 DO-761 的统一展示；「谁连的」用 `connected_by`（team）/ owner（personal）表达。
- **policy digest**：`openconnectorConnectionRevision` 取镜像行 `updated_at`（而非 `connection_id`），因为行 id 在 upsert 时稳定、但 `connection_id` 会在 reconnect 时变——用 `updated_at` 才能让恢复会话/本地 MCP 代理在「同一行换了上游连接」时探测到变化。

## 5. 吊销与越权拒绝

- **断开（个人）**：`DisconnectOpenConnectorForUser` 按镜像 id + owner 校验后只 revoke 该行（上游共享凭据不动）。个人断开经 `DELETE /api/integrations/composio/connections/{id}` 复用（Composio 404 后逐级 fallback 到 remote / lark / OC）。
- **断开（团队）**：`DisconnectOpenConnector` 按 workspace + id revoke 单行；面板级移除整个 service 走 `RevokeOpenConnectorService`（`DELETE /api/integrations/openconnector/connections/{service}`）。
- **越权拒绝**：`resolveAccount` 在 personal 作用域下无触发成员（`triggeredBy` 为空）时返回 `ErrAccountMissing`，绝不 fallthrough 到别人的账户；handler 层 team 连接由 `requireWorkspaceMember` + `roleAllowed(owner/admin)` 挡在连接入口。

## 6. 迁移与兼容

- 迁移编号落在 fork 保留段 `900000+`（当前最高 `900003_workspace_subscription_license`），`.up.sql`/`.down.sql` 成对、索引 `CONCURRENTLY`、无外键。
- **无存量回填**：升级前已存在的上游 OpenConnector 连接没有镜像行，旧面板/旧回调路径仍可读上游实时连接但**不进 agent_apps 与网关解析**。这是有意为之——scope/owner 只能由用户在重新连接时显式声明，避免给共享凭据臆造归属。管理员在 Apps 页重新连接后即生成镜像行。

## 7. 单元测试覆盖

- 作用域归属：`TestResolveOpenConnectorTeamScope` / `TestResolveOpenConnectorPersonalScope`（`openconnector_scope_test.go`）。
- 越权拒绝：`TestResolveOpenConnectorPersonalDeniedWithoutTrigger`、`TestResolveOpenConnectorTeamMissing`。
- agent 指派：`TestBuildTaskOverlayOpenConnectorScope`（`agent_apps` github@team 命中镜像 → connected；notion@team 无镜像 → missing）。
- 镜像写入 scope 分支：`TestRecordOpenConnectorConnectionScope`（team/personal upsert 走不同 query）。
- 归属贯穿签名 state：`service_test.go` 的 `Attribution` 断言。

## 8. 剩余风险与后续

- 上游 OpenConnector 仍为单租户：多人 personal OAuth 到同一 service 时，上游仍只保留一份 credential（后连者覆盖先连者），本地镜像能表达多人归属但上游 token 只有一份——需上游支持多连接或明确「personal 连接即覆盖」口径。
- `expired` 状态目前只由镜像写入/吊销产生，尚无定时同步上游过期态的 job；可后续按 `last_used_at` + 上游健康检查补。
