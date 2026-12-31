# DO-859 自建发布链接修复 系统设计（v1）

> 关联卡：DO-859 —— 自建发布版本中链接不可达 / 错误，做一次修订
> 仓库：`dolfly/multica`（fork，PR 提到 `dev`）
> 部署域：`multica.cofire.cn`
> 交付物：本文档 + 代码实现 + 单元测试，随同一 PR（#391）提交。

## 1. 目标与范围

自建部署（`multica.cofire.cn`）的三类「链接不可达 / 指向官方」问题，全部改为配置驱动，不留硬编码：

1. **docs 内链指向官方**：全站 docs 正文/骨架里的 `multica.ai` / `github.com/multica-ai/multica` / `api.multica.ai` 内链在自建部署下应指向 fork 端点。
2. **/download 国内不可达**：GitHub Releases 在国内不可达，需要国内 S3 镜像源 + 回退。
3. **桌面自升级国内不可达**：electron-updater 的 GitHub feed 不可达时回退国内镜像。
4. **CLI 安装/升级链指向官方**：安装脚本、一行安装命令 UI、桌面 CLI bootstrap 下载、运行时 CLI 升级检查均硬编码官方上游（TO 阻断项），改为配置驱动指向 fork。

**范围外**（本卡不做）：`telemetry.multica.ai`（云遥测端点，非导航链接）、兄弟仓库（`multica-themes` / `multica-cli` / `multica-theme-sample`）、第三方外链。

## 2. 核心决策

| 决策 | 内容 |
| --- | --- |
| docs 品牌链接 | 构建期/导出期双阶段重写，目标由 `DOCS_SITE_ORIGIN` / `DOCS_API_ORIGIN` / `DOCS_GITHUB_REPO` 派生 |
| /download 源 | GitHub Releases 为主源，`DOMESTIC_DOWNLOAD_BASE_URL` 配置国内镜像后重写资产 URL，GitHub 不可达回退镜像 `latest.json` |
| 国内镜像契约 | 桶 `multica`，S3 域名 `s3.cofire.cn`，对象前缀 `download/*`（`multica.s3.cofire.cn/download/*` 匿名可下载），manifest 文件名 `latest.json` |
| 桌面回退 | 网络类 updater 错误才回退（`classifyUpdaterError === "network"`），锁存 `usingDomesticFeed` 防镜像坏时自循环 |
| mac 桌面包 | CI 补 mac 矩阵项，`vars.APPLE_SIGNING_ENABLED == 'true'` 才打包；Apple 凭据走平台注入，未启用时 fork 仍只发 Linux + Windows |

## 3. docs 品牌链接重写（①）

三条防线：

- **编译期**：`apps/docs/lib/remark-rewrite-brand-urls.ts` 作为 `source.config.ts` 的首个 remark 插件，遍历 mdast（link 的 `url`、code 的 `value`、html 的 `attributes`、text 节点）重写已知上游 URL。
- **导出期**：`apps/docs/lib/markdown-export.ts` 的 `renderPageMarkdown()` 在 `renderPlaceholder()` 后调用 `rewriteBrandUrls()`，覆盖 `llms.txt` / `.md` / code 导出路径。
- **组件期**：导航（`app/layout.config.tsx`）与 `CommunityLinks` 改读 `GITHUB_ORIGIN` / `SITE_ORIGIN`，不写死上游 URL。

### 3.1 模块隔离

`apps/docs/lib/brand-urls.ts` 与 `origin.ts` 只用相对导入，**不用 `@/` 别名**——它们同时被 Next 构建（`site.ts`）与 fumadocs-mdx（`.source/` 生成期）加载，`@/` 别名在 MDX 生成期不可用。

### 3.2 重写规则（`buildRewrites()`）

| 模式 | 目标 |
| --- | --- |
| `https?://www\.multica\.ai` | `SITE_ORIGIN` |
| `https?://multica\.ai` | `SITE_ORIGIN` |
| `https?://github\.com/multica-ai/multica(?![-a-zA-Z0-9])` | `GITHUB_ORIGIN`（负向前瞻避开兄弟仓库） |
| `https?://raw\.githubusercontent\.com/multica-ai/multica(?![-a-zA-Z0-9])` | `RAW_GITHUB_ORIGIN` |
| `https?://raw\.githubusercontent\.com/([\w.-]+/[\w.-]+)/main/scripts/install\.(sh\|ps1)\b` | `https://raw.githubusercontent.com/$1/dev/scripts/install.$2`（安装脚本在 `dev`，`blob/main` 文件链接不动） |
| `\bhttps?://api\.multica\.ai\b` | `API_ORIGIN` |

`GITHUB_ORIGIN = https://github.com/${GITHUB_REPO}`（`GITHUB_REPO` 默认 `dolfly/multica`）。自建且未显式设 `DOCS_API_ORIGIN` 时，`API_ORIGIN` 从 `DOCS_SITE_ORIGIN` 派生，否则 `https://api.multica.ai`。

## 4. CLI 安装/升级链（TO 阻断项）

安装脚本与产品内的一行安装命令、桌面 bootstrap 下载、运行时升级检查原先全部硬编码 `multica-ai/multica`，且通过 `/releases/latest`（仅稳定版重定向）与 `main` 分支 raw 脚本解析发布。收敛到单一仓库源 `install-source.ts`，默认 `dolfly/multica`、分支 `dev`、发布列表 API：

- `packages/views/common/install-source.ts`：`resolveInstallRepo()`（`NEXT_PUBLIC_MULTICA_REPO` 覆盖，`owner/repo` 白名单）+ `resolveInstallBranch()`（`NEXT_PUBLIC_MULTICA_REPO_BRANCH` 覆盖，默认 `dev`，拒绝 `..`）+ `rawInstallScriptUrl()` + `buildCliInstallCommands()`（含 Homebrew 一行命令，tap owner 从仓库 owner 派生）。
- `scripts/install.sh` / `install.ps1`：raw 脚本改由 `MULTICA_REPO_BRANCH`（默认 `dev`）派生；最新发布 tag 改为读发布列表 API（`/releases?per_page=5` 取最新非 draft），因为 fork 只发 `vX.Y.Z-fix.N` 预发布、`/releases/latest` 会 404/回退到列表；Homebrew tap 默认开启（`MULTICA_BREW_PACKAGE` 默认 `${owner}/tap/multica`）。
- `cli-install-command.tsx` / `cli-page.tsx`：改读 `buildCliInstallCommands()`，`cli-page` 恢复 Homebrew 入口。
- `apps/desktop/src/main/cli-bootstrap.ts`：`resolveLatestReleaseTag()` 读发布列表 API 取 tag，`githubDownloadBase(tag)` 用 tag 拼下载 URL（不再用 `/releases/latest/download`），`MULTICA_REPO` 运行时覆盖（仅主进程 `process.env`）。
- `packages/views/runtimes/components/update-section.tsx`：`githubReleasesUrl()` 读 `?per_page=5` 列表并取最新非 draft，升级横幅反映 fork 自身 CLI 版本（含 `-fix.N` 预发布）。

## 5. /download 国内镜像（③-下载）

`apps/web/features/landing/utils/github-release.ts` 的 `fetchLatestRelease()`（Next 服务端组件，`revalidate: 300`，超时 3000ms）：

1. 读 GitHub Releases（`GITHUB_RELEASES_REPO`，默认 fork `dolfly/multica`）。
2. 有完整桌面资产 → 若配置 `DOMESTIC_DOWNLOAD_BASE_URL`，`rewriteAssetsToDomestic()` 把每个 `browser_download_url` 按文件名重写到镜像前缀。
3. GitHub 不可达 / 无完整资产 → `fetchDomesticRelease()` 读镜像 `latest.json`（超时 3000ms，失败返回 null 优雅降级）。

`domestic-release.ts` 的 `latest.json` 契约：

```json
{ "version": "v1.2.3-fix.1", "publishedAt": "...", "assets": [{ "name": "...", "size": 123 }] }
```

## 6. 桌面自升级回退（③-桌面）

`apps/desktop/src/main/update-fallback.ts`：

- `resolveDomesticUpdateFeedUrl()`：默认 `https://multica.s3.cofire.cn/download/`，`VITE_UPDATE_FALLBACK_URL` 覆盖（非法/非 http(s) 禁用）。
- `shouldFallbackToDomestic(err)`：`classifyUpdaterError(err) === "network"` 才回退。

`updater.ts` 的 `checkForUpdatesOnce()`：首次 `autoUpdater.checkForUpdates()` 失败且命中回退条件 → `setFeedURL({ provider: "generic", url: fallback })` 重试一次；`usingDomesticFeed` 锁存防镜像坏时回退到自身。`main-app.ts` 注入 `domesticUpdateFeedUrl`。

## 7. CI / release（② + ③-同步）

`.github/workflows/release.yml`：

- **`desktop` 矩阵** 增 `macos-14`，`Package Desktop installers (mac)` 步骤 `if: matrix.target == 'mac' && vars.APPLE_SIGNING_ENABLED == 'true'`，注入 `CSC_LINK` / `CSC_KEY_PASSWORD` / `APPLE_ID` / `APPLE_APP_SPECIFIC_PASSWORD` / `APPLE_TEAM_ID` + `CSC_IDENTITY_AUTO_DISCOVERY: true`。未启用时 mac 为 no-op。
- **`sync-domestic-downloads`**（`needs: [verify, release, desktop]`，`if: vars.DOMESTIC_DOWNLOAD_S3_BUCKET != ''`）：`gh release download` 全量资产 → `gh release view --json` 生成 `latest.json` → `aws s3 sync` 到 `s3://${bucket}/download/`（`--endpoint-url ${DOMESTIC_DOWNLOAD_S3_ENDPOINT || https://s3.cofire.cn}`）。
- **Homebrew 发布**：`.goreleaser.yml` 的 `brews.repository.owner/name/homepage` 改读 `HOMEBREW_TAP_OWNER` / `HOMEBREW_TAP_REPO`（由 release job env 注入，默认 owner 跟随 `github.repository_owner`、repo 默认 `homebrew-tap`）；`release` job 的 `--skip=homebrew` 改为仅当 `secrets.HOMEBREW_TAP_GITHUB_TOKEN == ''` 时跳过——有 token 即推 tap（上游与 fork 一致）。

## 8. 配置面（新增）

| 键 | 位置 | 作用 | 默认 |
| --- | --- | --- | --- |
| `DOCS_SITE_ORIGIN` / `DOCS_API_ORIGIN` / `DOCS_GITHUB_REPO` | docs 构建 | 品牌链接重写目标 | `dolfly/multica`（repo） |
| `MULTICA_REPO` | install 脚本 / 桌面主进程运行时 | 安装/升级链仓库 | `dolfly/multica` |
| `NEXT_PUBLIC_MULTICA_REPO` | web 构建 | 一行安装命令仓库 | `dolfly/multica` |
| `MULTICA_REPO_BRANCH` / `NEXT_PUBLIC_MULTICA_REPO_BRANCH` | install 脚本 / web 构建 | 脚本所在分支（fork 改动在 `dev`） | `dev` |
| `MULTICA_BREW_PACKAGE` | install 脚本 | Homebrew tap 公式（`owner/tap/formula`） | `${owner}/tap/multica` |
| `vars.HOMEBREW_TAP_OWNER` / `_REPO` + `secrets.HOMEBREW_TAP_GITHUB_TOKEN` | release CI | brew tap 发布目标与推送 token | owner 跟随 `repository_owner`、repo `homebrew-tap` |
| `DOMESTIC_DOWNLOAD_BASE_URL` | web 运行时 | /download 国内镜像前缀 | 空（直连 GitHub） |
| `VITE_UPDATE_FALLBACK_URL` | desktop 构建 | 自升级回退 feed | `https://multica.s3.cofire.cn/download/` |
| `vars.APPLE_SIGNING_ENABLED` + Apple secrets | release CI | mac 签名/公证打包 | 关 |
| `vars.DOMESTIC_DOWNLOAD_S3_BUCKET` / `_ENDPOINT` + S3 secrets | release CI | 国内 S3 资产同步 | 关 |

外部凭据（Apple 签名公证、S3 写）走平台注入，不落卡/代码/日志，不阻塞代码与 CI 配置。

## 9. 测试策略

- `install-source.test.ts`：默认仓库/分支、合法/非法 `NEXT_PUBLIC_MULTICA_REPO` / `NEXT_PUBLIC_MULTICA_REPO_BRANCH` 覆盖、raw URL（`dev` 分支）、一行命令与 Homebrew 命令生成。
- `update-section.test.tsx` / `connect-remote-dialog.test.tsx`：升级横幅与「添加电脑」复制命令改读共享仓库源后回归（不再断言硬编码官方 URL）。
- `brand-urls.test.ts`：默认值 + 各重写模式（含负向前瞻不误伤兄弟仓库、不误伤遥测域名）。
- `remark-rewrite-brand-urls.test.ts`：link 目标 / 围栏 code / 行内 code / 纯文本四类节点重写。
- `domestic-release.test.ts`：URL 解析、资产重写、manifest 拉取（超时/失败/畸形负载降级）。
- `update-fallback.test.ts`：feed 解析、网络类错误判定。
- 既有 `github-release.test.ts` / `markdown-export.test.ts` / `updater.test.ts` 回归。

## 10. 验证结论

- docs：`vitest` 16 files / 1477 passed；`typecheck` passed；`mdx`（含 env 覆盖）passed；`build`（STANDALONE + env 覆盖）passed；产物残留扫描无 `multica.ai`（非遥测）/ 主仓库 / `api.multica.ai`。
- web：`features/landing` 20 files / 107 passed；`typecheck` passed。
- desktop：`vitest` 121 files / 1401 passed；`typecheck` passed。
- views（CLI 链）：`install-source` + `cli-install-command` + `connect-remote-dialog` + `update-section` 4 files / 76 passed（发布列表数组解析 + `dev` 分支）；`typecheck` passed；eslint 通过；`bash -n scripts/install.sh` passed；`release.yml` / `.goreleaser.yml` YAML 语法校验通过。
- `release.yml` YAML 语法校验通过；`docker-compose.selfhost.yml` / `values.yaml` YAML 校验通过。
