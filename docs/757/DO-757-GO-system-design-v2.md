# DO-757 系统设计说明 v2：自托管 License 模式

- 版本：v2（v1 为直输 plan/seats 入口，已被 license 化替换）
- 作者：GO（开发）
- 上游卡：DO-757（DO-755 方案 B 的 license 化改造）
- 拍板依据：dolfly 在问题卡上的四项确认（AES-256-GCM / 字段草案 v1 全字段 / plan 对齐官方 / 到期自动降级 Free）

## 1. 概述

DO-755 落地了直输 plan/seats 的自托管 license 后端，DO-757 v1 补了前端直输入口。dolfly 拍板将模型改为 **license 化**：账单 tab 不再直输套餐/席位，改为管理员粘贴一枚签名 license，服务端用部署时配置的 `MULTICA_LICENSE_TOKEN` 解密出参数落库。同时对齐官方 plan 口径并实现到期自动降级。

## 2. License 载体与加解密

- 格式：`MULTICA-LIC1.<base64url(nonce || ciphertext)>.<base64url(tag)>`
- 算法：AES-256-GCM，key = SHA-256(`MULTICA_LICENSE_TOKEN`)；nonce 12 字节随机，tag 16 字节；`MULTICA-LIC1` 作为 GCM 附加认证数据（AAD），防止跨格式复用。
- 解密即验签：GCM auth tag 校验失败一律返回 `invalid license`（不区分「不是 license」与「被篡改」）。

字段（草案 v1 全字段，JSON，短键名压缩 base64 体积）：

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| v | int | ✓ | 格式版本，当前 1 |
| lic_id | string | ✓ | 许可证编号（审计） |
| plan | enum | ✓ | free / pro / business / scale |
| seats | int | ✓ | 已购席位；付费 plan ≥1，free/scale = 0 |
| ws | uuid | ✗ | 绑定 workspace；空 = 通用 |
| issued_at | RFC3339 | ✓ | 签发时间 |
| expires_at | RFC3339 | ✗ | 到期时间（可选） |
| note | string | ✗ | 备注 |

## 3. 服务端流程

### 3.1 应用（`PUT /api/cloud-subscriptions/license`）

owner/admin（服务端中间件二次校验）提交 `{"license": "<string>"}`：

1. 未配置 `MULTICA_LICENSE_TOKEN` → 400 `license_mode_not_configured`（fail-closed）。
2. 解密 + 结构校验（版本、lic_id、issued_at）失败 → 400 `invalid license`。
3. `ws` 非空且 ≠ 目标 workspace → 400 `license is bound to another workspace`。
4. `expires_at` 已过 → 400 `license expired`。
5. plan/seats 校验（未知 plan / 付费 0 席 / 负数席）→ 400，文案沿用 DO-755。
6. 落库：plan、purchased_seats（free/scale 强制 0）、license_id、license_expires_at、license_note；清空 trial/cancel 字段（license 是唯一事实源）。每次写 `subscription_version + 1`。

### 3.2 到期自动降级（读时）

entitlement/seat-capacity/summary 每次读本地行即时计算，无需后台任务。`effectiveSubscription` 在 `expires_at` 已过时返回 Free/0，但**不改行**（行保留作审计与续期依据）；summary 的 `entitlement.status` 置 `expired`，并新增 `license` 字段（id/expires_at/note）供管理员查看。

## 4. Plan 对齐官方

| 维度 | 对齐值 | 实现 |
|---|---|---|
| Pro 存储 | 每人 10 GiB（seats × 10 GiB） | `PerSeatStorage` |
| Pro 统计 | 90 天 | `proDashboardHistoryDays` |
| Business 存储 | 每人 100 GiB（seats × 100 GiB） | `PerSeatStorage` |
| Business 访客 | ≤ 50 | `businessGuestLimit` |
| Business/Scale 统计 | 365 天 | `paidDashboardHistoryDays` |
| Scale 成员 | 不数人头 | `SeatGoverned=false`，成员/存储均 unlimited |
| 计量类（自动化/应用调用） | 保持 unlimited | 无计量后端 |

付费功能锁定：free 锁全部 7 项；pro 锁 Business 级 5 项（private_projects / guests / agent_invocation_members / team_app_accounts / secret_scanning），`runtime_member_sharing` 与 `skill_access_members` 上游归属未明确，保持付费全解锁（不回退功能）；business/scale 全解锁。

## 5. 前端

- 账单 tab 入口门控不变（`daemonSetupTarget === "self_host"` + owner/admin）。
- 表单由 plan 下拉 + seats 输入改为 **license 粘贴框 + Apply**；成功清空输入并刷新 summary，错误用 `clientErrorMessage` 展示后端 400 文案（缺失回退本地化文案）。
- 展示已应用 license 的 id / 到期 / 备注（来自 summary.license）；entitlement.status 新增 `expired` 文案。

## 6. 文件清单

- 新增 `server/internal/selfhostlicense/`（license 编解码）+ 测试。
- 新增 `server/migrations/900003_workspace_subscription_license.{up,down}.sql`（license_id / license_expires_at / license_note）。
- `server/pkg/db/queries/workspace_subscription.sql` + sqlc 生成代码。
- `server/internal/selfhostbilling/`：plans.go（对齐）、service.go（ApplyLicense + effectiveSubscription）、entitlement.go（per-seat 存储 + scale 非席位 + 功能锁）、seatcapacity.go、summary.go（expired + license 字段）。
- `server/internal/handler/self_host_billing.go`：license 输入 + 错误映射；`cmd/server/router.go` 接入 `MULTICA_LICENSE_TOKEN`。
- 前端 `packages/core/{types,api}`、`packages/views/settings/components/billing-tab.tsx`、9 个 locale、`.env.example`、`docker-compose.selfhost.yml`。

## 7. 测试

- `selfhostlicense/license_test.go`：编解码往返、篡改/错 key/缺字段拒绝。
- `selfhostbilling/*_test.go`：plan 对齐、per-seat 存储、scale 非席位、pro 功能锁、ApplyLicense（未配置/invalid/过期/错 ws/付费 0 席/scale 置 0）、到期降级 summary、license wire shape。
- `handler/self_host_billing_test.go`：license 生命周期、校验矩阵、member 403、entitlement 跟随记录（per-seat 存储）。
- 前端 `billing-tab.license.test.tsx`、`schema.test.ts`、harness mock。

## 8. 风险与未覆盖

- License 签发工具（CLI/脚本）不在本卡范围：`selfhostlicense.Issue` 已导出并被测试覆盖，dolfly 可据此自建签发脚本或后续单开 CLI 卡。
- 到期自动降级为「读时判 Free」，无后台任务；已生效 license 到期后 summary 显示 expired、enforcement 按 Free，续期（应用新 license）即恢复。
- 生产现库 scale/10000 为 dolfly 本人直输操作，license 化上线后以 license 为准重新开通。
- PO 回归（真浏览器实测含截图）归 `rd_verify`。
