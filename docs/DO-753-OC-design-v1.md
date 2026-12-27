# DO-753 集成 OpenConnector 系统设计（v1）

> 关联卡：[DO-753](https://github.com/dolfly/multica) —— multica 集成 OpenConnector（自建 connector 网关，替代 Composio 依赖，DO-750 路径 A）
> 分支：`agent/go/6f5838644efd`（fork `dev`）
> 交付物：本文档 + 代码实现 + 单元测试，随同一 PR 提交。

## 1. 目标与结论

在 `dolfly/multica` fork 的 `dev` 分支新增 **OpenConnector 集成通道**：新 client + Connected Apps 网关指向自建 OpenConnector 实例，与现有 Composio 通道**并列**、**可独立回退**。本轮只做「新增并列通道 + 端到端跑通」；「移除 Composio SaaS 依赖」不在本轮范围。

## 2. 集成形态决策

- **新增并列通道，不改 Composio**。OpenConnector 是单租户、自建、HTTP 网关；Composio 是 SaaS 多项目。两者概念模型不同（providers/actions/connections ↔ toolkits/tools/connected_accounts），无法通过 `COMPOSIO_BASE_URL` 指过去，必须代码级集成。
- **网关路由规则（确定性）**：一个 app slug 的 backend 按以下顺序解析：
  1. Remote MCP app（内置 remote 列表）→ 独立 MCP server；
  2. CLI app（飞书 / Lark）→ CLI；
  3. **OpenConnector app**（`OPENCONNECTOR_*` 已配 且 slug 是 OpenConnector provider）→ OpenConnector 通道；
  4. 其余 → Composio（默认兜底）。
- **可独立回退**：`OPENCONNECTOR_BASE_URL` / `OPENCONNECTOR_API_KEY` 未设 → OpenConnector 关闭，一切落到 Composio；`COMPOSIO_*` 未设 → Composio 关闭（本轮网关 `New` 仍要求 Composio 非空，见 §6 已知限制）。

## 3. 端点 / 流程映射清单

OpenConnector 运行时 API 统一 envelope：`{"success":true,"message":"OK","data":…,"meta":{}}`（失败：`success:false` + `errorCode` + HTTP 状态）。鉴权为 `Authorization: Bearer <token>`，其中 **runtime token**（`oct_…`）用于 `/v1/providers`、`/v1/actions…`、`/v1/health`；**admin token** 用于 `/v1/connections…`、`/v1/connection-requests…`、`/api/connections…`。

| multica 期望行为 | OpenConnector API | 说明 | 核实 |
| --- | --- | --- | --- |
| 入口：列出可连接 app（`apps_list` / Settings UI） | `GET /v1/providers` | `service`↔toolkit slug；`displayName`/`categories` 用于展示；`authTypes` 含 `oauth2` 判定 OAuth 连接 | 实测通过（MYNAS:8330，1700+ providers） |
| 入口：判断某 slug 是否为 OpenConnector app | `GET /v1/providers`（缓存 5min） | `IsProvider` 走缓存目录 | 单测 |
| 连接：开始 OAuth（connect link） | `POST /v1/connections/{service}/connect` body `{returnUri,…}` → `{authorizationUrl, connectionRequestId, …}` | 浏览器重定向到 `authorizationUrl`；`returnUri` 携带 multica 签名 state | 单测 |
| 连接：OAuth 回调 | `returnUri` 追加 `status`/`service`；multica 回调后 `GET /v1/connection-requests/{id}` 轮询 → `status=connected` + `appId` | OpenConnector 不回传 `connectionRequestId`/`appId`，故连接态由服务端以 state 为 key 暂存 `connectionRequestId`（见 §6） | 单测 |
| 连接：列连接 | `GET /v1/connections` → `[{id, service, status,…}]` | `id`↔connected_account_id | 单测 |
| 连接：断开 | `DELETE /api/connections/{service}` body `{revoke:true}` | 按 service 断开（MVP 单连接模型）；404 幂等 | 单测 |
| 执行：列出 app 的 tools | `GET /v1/actions?service={service}` → `[{id, name, description, inputSchema, operationType,…}]` | action `id`（`<service>.<name>`）↔ tool slug | 单测 |
| 执行：取单个 tool schema | `GET /v1/actions/{actionId}` | `inputSchema`↔input_parameters | 单测 |
| 执行：跑一个 action（`apps_run_tool`） | `POST /v1/actions/{actionId}` body `{input}` + header `x-oo-connector-app-id: <connectionId>` | `data` 即工具结果；`meta.executionId` 审计 | 单测 |

> 对照 `/openapi.json` 的契约测试：`/openapi.json` 属 admin 范围（runtime token 不可读），且由仓库 `src/server/api/openapi.ts` 运行时生成。本实现以**实例实测响应形状** + `runtime-api.ts` 序列化器为契约基准，`pkg/openconnector` 的客户端测试用 `httptest` 固化这些形状（见 §5）。

## 4. 配置键方案（并列开关）

| 键 | 作用 | 必填 |
| --- | --- | --- |
| `OPENCONNECTOR_BASE_URL` | OpenConnector 实例根地址（如 `http://192.168.144.126:8330`） | 是（开关） |
| `OPENCONNECTOR_API_KEY` | runtime token（`oct_…`），用于 providers/actions/execute | 是 |
| `OPENCONNECTOR_ADMIN_TOKEN` | admin token（`OOMOL_CONNECT_ADMIN_TOKEN`），用于 connect/list/disconnect | 仅连接流需要 |

- 与 `COMPOSIO_*` **并列**：各自按需启停，互不干扰。
- connect-state 签名 secret 与 callback base 复用现有 `composioStateSecret()` / `composioCallbackBaseURL()` 派生（部署级 secret，两个通道的 callback 路径不同、state 载荷不同，共用无冲突）。
- callback 路径固定为 `/api/integrations/openconnector/callback`，与 router 路由常量一致。

## 5. 实现结构

- `server/pkg/openconnector`：自包含 SDK（仅依赖 resty），封装 `/v1/*` + `/api/connections`，envelope 解析、`APIError`、bearer 双 token（runtime/admin）。测试：`client_test.go`（httptest 契约 + 错误路径 + 幂等）。
- `server/internal/integrations/openconnector`：业务 service —— 签名 state 连接握手、connectionRequest 轮询、`ListApps`/`ListTools`/`GetTool`/`ExecuteTool`/`ListConnections`/`Disconnect`/`ResolveAccount`、provider 缓存。测试：`service_test.go`（fake SDK）、`state_test.go`。
- `server/internal/connectedapps`：网关第四路接入 —— `resolveAccount` / `toolSearch` / `toolGet` / `toolRun` / `knownToolkit` 增加 OpenConnector 分支；`appForTool` 兼容 `<service>.<name>` 点分 action id；`account` 增加 `openconnector` 标记（`touch` 空操作）。测试：`openconnector_test.go`。
- `server/internal/handler` + `server/cmd/server/router.go`：`h.OpenConnector` 字段、`/api/integrations/openconnector/*`（connect/init、providers、connections、DELETE）与公开 callback 路由、配置键构造。
- 前端（`packages/core` + `packages/views`）：`OpenConnectorProvider`/`OpenConnectorConnection` 类型 + `api.listOpenConnectorProviders`/`listOpenConnectorConnections`/`openConnectorConnectInit`/`deleteOpenConnectorConnection`；`@multica/core/openconnector` 查询钩子；`useOpenConnectorAvailable` 可用性门控；`OpenConnectorPanel`（连接列表 + 断开、provider 目录按 `category` 分组 + 分类筛选 + 搜索 + 截断上限 300），挂在 Settings → Apps 页 `in_use` tab。**api_key 型 provider 不提供直连按钮**（`connect_method: "key"`），改提示「到 OpenConnector 控制台连接」；仅 OAuth 型 provider 提供一键 connect。connect 失败经 `useAppConnectReturn` 消费 `openconnector_connect_failed` 回调码弹 toast。测试：`openconnector-panel.test.tsx`。

## 6. 已知限制与后续

1. **admin token 依赖**：OpenConnector 的 `/v1/connections…`、`/v1/connection-requests…`、`/api/connections…` 属 admin 范围，`oct_` runtime token 无法调用（实测 401 `A valid administrator bearer token is required`）。连接/断开需额外配置 `OPENCONNECTOR_ADMIN_TOKEN`（rd_deploy 时 KO 按 L3 向 dolfly 申请）。本轮卡里提供的临时 `oct_` token 只够 providers/actions/execute，**连接流端到端需补齐 admin token**。
2. **connect 请求暂存为进程内内存 map**（state→connectionRequestId，TTL 5min）：OpenConnector 不回传 `connectionRequestId`，单实例部署够用；多实例需换共享存储（后续）。
3. **无本地 DB 镜像**：OpenConnector 单租户且连接读取走 `GET /v1/connections` 实时，本轮不建镜像表（Composio 镜像表是为多项目/慢 API 而设）。读变热可后续补。
4. **单租户语义**：OpenConnector 连接归 admin 主账号，不按 multica 用户隔离；网关按 provider slug 解析账户（等价 team 账户）。
5. **网关 `New` 仍要求 Composio 非空**：本轮 OpenConnector 作为并列通道在 Composio 存在时随网关一起 boot；「Composio 全关、仅 OpenConnector」需后续放宽 `New`（本轮不做，避免大改现有测试与 handler 拓扑）。
6. **token 处理**：卡里提供的临时 `oct_` token 仅用于本地/测试环境自测，未写入代码/commit/PR 描述/任何落盘文件；开发完成后请 dolfly 删除。
7. **api_key 型 provider 不在 multica 内直连**：OpenConnector 的 `/v1/connections/{service}/connect` 对 api_key 型 provider 返回 `400 unsupported_auth_type`（"This provider does not support OAuth"），无法经 OAuth 握手连接。前端按 `connect_method` 区分：api_key 型不展示 connect 按钮、提示到控制台连接（连上后 multica 实时读到），OAuth 型才发起 connect/init。connect/init 的客户端拒绝（如 `unsupported_auth_type`）由 handler 映射为 400 并带原文提示，不再吞成 502。
