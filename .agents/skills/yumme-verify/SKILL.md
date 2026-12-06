---
name: yumme-verify
description: Yumme 测试与全链路验证规范。在运行前后端单测、真实存储集成测试、产品冒烟、Playwright E2E、对象存储契约测试、部署至 tencent-sh 实机联调、核验 CLI 与远程 /mcp、排查发版前回归或重置本地测试环境时使用。
---

# Yumme 测试与全链路验证规范

开始验证前，先按改动影响选择对应层级，不要跳过前置门禁，也不要只跑部分用例却对外汇报为全量通过。

## 分层触发矩阵

| 改动类型 | 最低必跑层级 |
| --- | --- |
| 文档、注释与配置示例 | 若未改代码可只核对链接与命令；改了 CI / 构建脚本需跑 L1 |
| Go 领域层、BFF、CLI、MCP 或前端代码 | L1 + 相关 L2/L4 专项 |
| 数据库迁移、对象存储、Redis、OAuth、Auth 或跨模块重构 | L1 + L2 + L3 + L4 |
| 发版前收口或实机问题修复 | L1–L4 全绿后执行 L5 |

## L1 · 快速门禁（每次代码修改必跑）

```bash
make web-build && make test && go vet ./...
```

涵盖：`web/` 的 `tsc -b && vite build`、内嵌产物同步到 `internal/controlplane/webui/dist/`、`scripts/check-binary-deps.sh`（防止控制面/CLI/worker 依赖越界）、`scripts/check-web-controls.sh`（`make check-web-controls`，拦截裸原生表单控件与隐藏滚动条导航裁切）、Go 全包 `-race -count=1`、Vitest 前端单测与 `go vet ./...`。

> CI 对等门禁：涉及代码或构建改动时，提交前本地必须同时跑通 `make web-build && go vet ./... && make test && make integration-test`，与 `.github/workflows/ci.yml` 保持一致。

## L2 · 真实存储集成与对象存储契约

先拉起本机依赖（PostgreSQL、Redis、RustFS，`rustfs-init` 自动建桶 `yumme-source` 与 `yumme-test`）：

```bash
docker compose up -d
make integration-test
```

专项验证对象存储契约或连接池超时隔离：

```bash
go test ./internal/domains/source/... ./internal/infra/store/... -race -count=1
TEST_OBJECT_STORE_ENDPOINT="http://localhost:9000" \
TEST_OBJECT_STORE_BUCKET="yumme-test" \
TEST_OBJECT_STORE_ACCESS_KEY="yumme-demo" \
TEST_OBJECT_STORE_SECRET_KEY="yumme-demo-secret" \
go test ./internal/infra/objectstore/... -count=1
```

## L3 · 产品冒烟

```bash
make smoke
```

调用 [smoke-product.sh](../../../scripts/smoke-product.sh)，在临时库 `yumme_smoke` 上串行验证：Goose 迁移 -> `admin init` -> 启动控制面 -> `/healthz` -> CSRF Cookie 登录 -> 创建工作空间 -> `/.well-known/oauth-authorization-server` 元数据；退出时自动清库与停服。

## L4 · 本机浏览器 Playwright E2E（6 组 spec）

Playwright 配置（[playwright.config.ts](../../../web/playwright.config.ts)）只连接外部已启动的真实 `yumme-server`，不自动起服务：

1. 构建最新内嵌前端的控制面二进制：`make build-server`
2. 清理本机 Redis 的登录 / `/oauth/authorize` 频控键（避免 20 次/15 分钟窗口误触发）
3. 重建专用 E2E 库与管理员：
   ```bash
   scripts/reset-e2e.sh e2eadmin e2e-admin-password
   ```
4. 在后台启动临时控制面（使用 `--allow-local-http`，数据库指向 `yumme_e2e`，使用临时随机密钥与本机 Redis / `http://127.0.0.1:9000` RustFS `yumme-test` 桶），轮询管理端口 `/healthz` 返回 `{"status":"ok"}`。
5. 执行全部 6 组 Playwright E2E（`web/e2e/*.spec.ts`，含 `oauth-flow.spec.ts`）；响应式验证必须调用 `web/e2e/layout-checks.ts` 的 `expectCleanResponsiveLayout`，在 `375 / 768 / 1024 / 1440` 四档检查页面无溢出且每个可见 `<nav>` 容器及全部导航项无内部裁切：
   ```bash
   YUMME_E2E_BASE_URL="http://127.0.0.1:<port>" pnpm --dir web exec playwright test --reporter=list
   ```
6. **清理**：停止临时 `yumme-server` 进程，删除临时输出（如 `web/test-results/`），不留后台进程与测试截图（并还原 `git checkout -- web/test-results/.last-run.json`）。

## L4.5 · 产品闭环与交互态走查清单

跑过自动化测试后，交付前还须逐项复核以下三类“自动化只围绕已有代码写用例时容易漏掉”的问题：

1. **角色 × 资源闭环核对**：对照页面覆盖的每个管理对象（用户、空间、成员、应用、执行节点、输出仓库、OAuth 客户端等），按「创建 / 查看 / 编辑（含角色与状态调整）/ 启停 / 删除或撤销 / 审计」检查是否缺核心管理入口，不能只验证“页面能打开、已有按钮不报错”。
2. **交互展开态与窄屏切换走查**：在真实无头浏览器（或本机预览）中不仅看默认静态首屏，还要展开表单弹窗、下拉框（`Select`）、开关（`Switch`）、校验错误态与跨断点（`375 / 768 / 1024 / 1440`）移动/桌面导航切换，确认无裸原生控件、无文案重叠、无末尾导航项静默截断，且无控制台报错与 React DOM 嵌套警告。
3. **CI 对等复核**：确认所有新改动的静态门禁、单测、真实存储集成测试与 E2E 都在**最后一次编辑之后**全量执行并通过。

## L5 · 实机（`tencent-sh`）增量部署与全链路联调

仅在本地 L1–L4 通过后执行。**严禁在任何终端输出、日志、代码或文档中回显密码、主密钥、Session/CSRF 密钥或 PAT 明文。**

1. **静态交叉编译 `linux/amd64` 三二进制**（通过 `internal/lib/buildinfo` `-ldflags` 注入 `Version`/`Commit`/`BuildTime`）：
   - `CGO_ENABLED=0 GOOS=linux GOARCH=amd64` 构建 `yumme-server`（须先 `make web-build`）、`yumme-worker`、`yumme`。
2. **远程更新与服务健康检查**：
   - 上传前先备份 `/opt/yumme/bin/*`；若涉及开发期破坏式 schema 清理，须先 SQL 核实目标旧表/旧列无有效数据，再停服清理并换新二进制，随后重启 `yumme-control.service` 与 `yumme-worker.service`；
   - 核验三二进制 `version` 输出、`systemctl is-active`、`http://127.0.0.1:8082/healthz` 返回 `{"status":"ok"}`、`execution_nodes` 在线心跳及 `build_ready`/`runtime_ready`/`ingress_ready`/`metrics_ready` 就绪状态，以及已有应用 Pod `Running`。
3. **严格 TLS 全链路联调（必须指定 CA 证书或可信公网证书，严禁使用 `-k`）**：
   - **入口与 CSP**：`GET /` 返回 `200`，HTML 包含 `/assets/` 引用，响应头含严格 CSP（`script-src 'self'`、`frame-ancestors 'none'`）。
   - **Cookie + CSRF 会话 RPC**：登录后调用并校验 `IdentityService/GetSession`、`WorkspaceService/ListWorkspaces`、`ApplicationService/ListApplications`（含 `summary` BFF 运行摘要）、`DeploymentService/GetRuntimeStatus` / `GetRuntimeLogs` / `GetRuntimeMetrics` / `ListDeployments` / `PreviewDeployment`（回滚预检需携带当前 `latestConfigRevision` 与 `expected`，**只读预检不提交回滚**）、`RuntimeConfigService/CompareRuntimeConfigs`、`BuildService/ListBuilds` / `ReadBuildLogs`、`SourceService/ListSourceSnapshots`、`InventoryService/ListNodes` 与 `AuditService/ListAuditEvents`。
   - **CLI（`yumme`）**：通过 `CreateAccessToken` 签发 1 小时临时 PAT（仅保存在内存变量并用后撤销），在隔离 `--config-dir` 与 `SSL_CERT_FILE` 下验证 `version`、`auth token --token-stdin`、`workspace list`、`app list`、`status`、`logs`、`metrics`。
   - **远程 `/mcp` 与 OAuth 元数据**：
     - `GET /.well-known/oauth-protected-resource/mcp`（`200`，`scopes_supported` 含 `access` 与 `offline_access`）与 `GET /.well-known/oauth-authorization-server`（`200`）；
     - 未携带凭证 `POST /mcp` 返回 `401` 且响应头含 `WWW-Authenticate`（指向 `resource_metadata`）；
     - 携带 Bearer PAT 的 `POST /mcp` 验证 `initialize`、`notifications/initialized`、`tools/list`（全量工具注册，应用列表工具名为 `app_list`），以及 `tools/call` 调用 `workspace_list`、`app_list`、`runtime_status`、`runtime_metrics`（参数均使用 camelCase，如 `workspaceId`、`applicationId`）。
4. **撤销与收尾检查**：
   - 在 `finally` / `trap` 中调用 `IdentityService/RevokeAccessToken` 撤销临时 PAT，核验已撤销 PAT 访问 `/mcp` 立即返回 `401`，删除 `/tmp` 临时目录与 cookie jar；
   - 检查 `journalctl -u yumme-control.service -n 20` 与 `yumme-worker.service` 日志确认无异常错误循环。

## 常见坑与汇报口径

- **自签 CA 站点与无头浏览器**：若验收集群仍使用自签 CA，内置无头浏览器沙箱可能直接断开连接；接口与协议仍坚持使用 `--cacert` / `SSL_CERT_FILE` 严格校验证书链，浏览器 UI 走查需在可信公网证书域名或同版内嵌构建的本机浏览器完成，并在结论中如实写明限制。
- **汇报口径**：只记录本次最后一次编辑之后实际运行且直接观测到的命令、通过用例数与具体现象；未运行的项目明确标出待验证。

## 关联文档

- [技术验证清单](../../../docs/technical.md#8-测试与实机验收)
- [运维验收记录](../../../docs/operations.md#7-验证状态与限制)
