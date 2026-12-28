# DO-761 统一应用目录与双通道路由 系统设计（v1）

> 关联卡：[DO-761](https://github.com/dolfly/multica) —— 统一 Composio 目录与 OpenConnector 面板（DO-753 子卡 B）
> 父卡：[DO-753](https://github.com/dolfly/multica) —— multica 集成 OpenConnector（自建 connector 网关）
> 分支：`agent/go/do761-unified-apps`（fork `dev`）
> 交付物：本文档 + 代码实现 + 单元测试，随同一 PR 提交。

## 1. 目标与范围

把两套「应用目录」收敛成一套：

- **Composio 目录**（`/api/apps/catalog` + `/api/apps`，前端 `apps-page` 的 `all` / `curated` / 分类视图）；
- **OpenConnector 面板**（`/api/integrations/openconnector/providers`，前端 `openconnector-panel` 的平铺 provider 目录）。

统一后：同一个目录同时承载两个通道的 app（卡片 + 分类导航 + curated + 连接前披露弹窗），并新增两类能力：

1. **per-app 双通道路由**：单侧支持的 app 路由到该侧；双侧都支持的 app 在 app 层提供通道选择。
2. **key 型 app 的 key 输入流**：key 型 provider 可在 Multica 内输入 key 直接连接，不再只能去 OpenConnector 控制台。

**范围外**（子卡 C / 后续）：OpenConnector 的 scope / agent / accounts 模型并入 Composio 的 team/personal 模型；`custom-credential`（多字段凭据）连接流；`ConnectWithAPIKey` 之外的更多 key 变体。

## 2. 通道模型与路由规则

一个 app slug 可属于 0–2 个「连接通道」（channel）：

- `composio`：SaaS 通道，Composio toolkit 目录；
- `openconnector`：自建通道，OpenConnector provider 目录（`OPENCONNECTOR_*` 已配时才存在）。

路由是**纯函数** `connectedapps.RouteChannels(slug, composioBySlug, openconnectorBySlug)`，输入为两侧「slug → connect_method」映射，输出有序通道列表（Composio 优先）。三条规则由此推导：

| 情形 | 结果 |
| --- | --- |
| 仅一侧支持 | 只路由到该侧（`channels` 单元素，前端不显示选择器） |
| 双侧都支持 | 返回两条通道，前端在 app 层提供「通道选择」 |
| 某侧总开关关闭 | 该侧映射为空 → 只丢掉「该侧独有」的 app，共享 app 仍在剩余通道上 |

`connect_method`（`oauth` / `key`）随通道一起返回：只有 `openconnector` 通道且 `connect_method === "key"` 时走 key 输入流。

> 与 DO-753 §2 的网关四路解析（remote → cli → openconnector → composio 兜底）一致：目录的 slug 去重顺序为 remote/CLI 优先（同名 slug 归 native app），Composio 次之，OpenConnector-only 最后。

## 3. 统一目录（后端）

`GET /api/apps/catalog`（`handler.ListAppCatalog`）在既有 remote + CLI + Composio toolkit 之上，追加 OpenConnector provider：

- 拉取 `h.OpenConnector.ListApps(ctx)`（provider 缓存，5min TTL），按 `NormalizeSlug` 建「slug → connect_method」映射；
- 每个 Composio toolkit 与每个 OC-only provider 都调用 `RouteChannels` 填 `channels`；
- OC-only provider 以 `provider: "openconnector"` 标记，`name`/`category`/`connect_method` 直接复用 provider 字段；
- OpenConnector 未配（`h.OpenConnector == nil`）或 `ListApps` 失败 → 该侧映射为空，**降级为纯 Composio 目录**（不 502 整页）；
- 保持原有排序（curated 优先，其余按使用量）。

`AppCatalogEntry` 新增 `channels: AppChannel[]`（`{channel, connect_method}`），前端 schema 同步。

## 4. 配置开关语义

Composio 是目录的**主通道**：`ListAppCatalog` 首先经过 `appsReady` 门（`h.Composio == nil` 或 `h.ConnectedApps == nil` 或 `composioMCPAppsEnabled` 关闭 → 整页 `403 apps_not_configured`）。因此「仅 OpenConnector、无 Composio」的部署**不会**优雅降级为 OC-only 目录，而是整体 403；是否放开该门留给后续卡评估（当前生产双通道均配置，无影响）。

| 开关 | 效果 |
| --- | --- |
| `COMPOSIO_*` 未设 | 目录整体 403（`appsReady` 门），不存在「只丢 Composio 独有 app、共享 app 走 OC」的降级 |
| `OPENCONNECTOR_*` 未设 | OpenConnector 侧映射为空 → 只丢 OC 独有 app，共享 app 仍在 Composio 通道 |

OpenConnector 关闭 → 目录降级为纯 Composio（不 502 整页）。开关**只影响「哪一侧的独有 app 可见」**，不影响共享 app 的通道选择（该语义仅 OpenConnector 方向生效）。

## 5. 连接流（前端复用 `ConnectAppDialog`）

`ConnectAppDialog` 新增 `channels` / `connectMethod` 入参，所有连接入口（目录卡片、app 详情页账户区）透传 `entry.channels`：

- `channels` 为空 → 单通道 `composio`，行为与现状一致；
- `channels.length > 1` → 渲染通道选择（`Hosted apps` / `Self-hosted gateway`），选择改变 `selected.channel`；
- `selected.channel === "openconnector"`：
  - `connect_method === "key"` → 渲染 API key 输入（password），提交走 `POST /api/integrations/openconnector/connect/api-key`；
  - 否则 → OAuth，走 `POST /api/integrations/openconnector/connect/init` + 浏览器重定向；
- `selected.channel === "composio"` → 现状 `api.connectApp`。

披露弹窗（agents 无确认执行 + 可见范围）对两条通道一致复用。

## 6. key 输入流端点映射

| multica 期望行为 | 端点 / 实现 | 说明 |
| --- | --- | --- |
| key 型 app 在 Multica 内输入 key 连接 | `POST /api/integrations/openconnector/connect/api-key`（body `{service, api_key, extra?}`） | handler `OpenConnectorConnectAPIKey` |
| 业务层连接 | `Service.ConnectAPIKey` → SDK `ConnectWithAPIKey`（`POST /v1/connections/{service}/connect/api-key`） | 复用 `server/pkg/openconnector/connections.go:185` 已封装实现 |
| 无效 key 错误处理 | 映射 `*sdk.APIError`（如 `credential_verification_failed`）→ 400 + 上游 message；`ErrProviderNotSupported` → 400；其余 → 502 | 前端 toast 显示上游原因 |

`extra` 为可选 `map[string]string`，承载 api-key 之外的补充字段（未来 custom-credential 的过渡位）。

## 7. 实现结构

后端：

- `server/internal/connectedapps/routing.go`：`RouteChannels` 纯函数 + `AppChannel` 类型；
- `server/internal/handler/connected_apps.go`：`ListAppCatalog` 合并 OC provider，`AppCatalogEntry.Channels`；
- `server/internal/handler/integrations_openconnector.go`：`OpenConnectorConnectAPIKey` + 请求体；
- `server/internal/integrations/openconnector/service.go`：`ConnectAPIKey` + `connectionToView`；
- `server/cmd/server/router.go`：`POST /connect/api-key` 路由。

前端：

- `packages/core/types/connected-apps.ts`：`AppChannelName` / `AppChannelEntry` / `channels`；
- `packages/core/api/schemas.ts`：`channels` schema；`packages/core/api/client.ts`：`openConnectorConnectInit(service, {returnTo, desktop})`、`openConnectorConnectAPIKey(service, apiKey, extra?)`；
- `packages/views/common/connect-app-dialog.tsx`：通道选择 + key 输入流；
- `packages/views/apps/components/apps-page.tsx` / `app-detail-page.tsx` / `app-accounts-card.tsx`：透传 `channels`；
- `packages/views/apps/components/openconnector-panel.tsx`：收敛为「连接列表 + 断开」，移除 provider 目录（目录已并入统一目录）。

## 8. 测试

后端（`go test`，无 DB）：

- `connectedapps/routing_test.go`：`RouteChannels` 单侧 / 双侧 / 双侧全关 / slug 归一化；
- `integrations/openconnector/service_test.go`：`ConnectAPIKey` 成功、空 service、`*sdk.APIError` 透传（`errors.As`）；
- 既有 `pkg/openconnector` SDK `ConnectWithAPIKey` 契约测试保持通过。

前端（vitest）：

- `connect-app-dialog.test.tsx`：key 型 OC app 输入 key 提交 `openConnectorConnectAPIKey`；双通道 app 选 `Self-hosted gateway` 走 `openConnectorConnectInit`；
- `openconnector-panel.test.tsx`：收敛后的连接列表 / 空态 / 断开；
- `locales/copy-hygiene` + `parity`：新增 i18n key 跨 locale 对齐。

handler 层 `ListAppCatalog` / 路由审计测试为 DB 集成测试（本地无 Postgres），随 CI 跑。

## 9. 已知限制

- OC app 的 personal 连接与 scope/agent 模型仍由子卡 C 处理；本卡目录侧按 team 语义连接。
- `custom-credential`（多字段凭据）暂以 `extra` 字段预留，未展开表单。
