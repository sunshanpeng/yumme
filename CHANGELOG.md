# 更新日志

本文件记录 Yumme 平台面向发版的用户可见变更与升级注意事项。

## [Unreleased]

### 新增
- **现代云控制台界面与交互改版**：重构全局 52px 吸顶顶栏、交互式面包屑切换器与 `⌘K` 快速跳转面板；统一全局管理、工作空间管理与个人账户的左侧分组导航；将应用「部署与运行」拆分为「运行观测（控制 + 实时日志 + 监控曲线）」「发布记录」「运行配置」三个视图；支持拖拽上传源码快照、分页浏览源码快照列表及文件清单弹窗、下拉直选快照构建与聚焦弹窗一键部署。
- **控制面只读 BFF 聚合与源码快照列表接口**：新增 `SourceService.ListSourceSnapshots` 分页接口与 `ApplicationRuntimeSummary` 只读运行摘要（严格按单应用 `capabilities` 裁剪），补充审计列表 `actor_username` 解析。
- **统一四端权限与实例级远程 MCP 入口**：Web 控制台、API、CLI 与远程 `/mcp` 实时共用同一账户角色权限，支持 PAT 与 OAuth（`access` / `offline_access`），提供 `source_upload_files` 等全套交付工具。
- **生产分发与版本注入**：新增 `internal/lib/buildinfo` 与控制面 / worker / CLI 统一 `version`（`--version`）信息注入；新增 `deploy/server.Dockerfile`、`deploy/worker.Dockerfile`（内置 `buildctl` 与校验版 Railpack v0.43.0）、`deploy/systemd/*.example`、`deploy/kubernetes/control-plane.example.yaml` 及 GitHub Actions CI/Release（含 GHCR 容器镜像发布）工作流。
- **集群级单 `yumme-worker`、自动 HTTPS 与全容器化一键部署（最低 2C4G）**：一个 k3s 集群仅需运行一个集群级 `yumme-worker`（解绑 `NodeName`/PVC 固定节点交由 `kube-scheduler`、自动抓取全集群就绪节点 Kubelet `/metrics/resource`、上报集群机器 CPU/内存规格、支持容器内 In-Cluster 凭据、`--ingress-cert-resolver` 自动 ACME HTTPS 与 `--state-secret` 将 mTLS 证书持久化至 K8s Secret 实现 0 PVC 真无状态）；新增 `yumme-server admin bootstrap-cluster` 全自动闭环引导、`deploy/all-in-one/` 全容器化清单（支持 `2c4g`/`standard` 档位、默认内置可关闭且直存 RustFS S3 的无状态轻量 `registry:2` 与无状态 rootless BuildKit，全平台仅 PG 与 RustFS 带 PVC），以及区分国内/国外网络、支持 Traefik Let's Encrypt 自动 HTTPS 且对 AI Agent 友好的 `scripts/install.sh` 与 `scripts/join.sh`。

### 改进
- **对象存储慢 I/O 与数据库连接池隔离**：PostgreSQL 默认最大连接池由 10 提升至 25（支持 `YUMME_DB_MAX_OPEN_CONNS` 调优）；为事务内对象存储 `Open` / `Delete` 增加 `10s` 短超时与并发信号量保护，降低对象存储异常对全站请求的拖慢风险。
- **前端构建分包优化**：通过 Vite 8 / Rolldown 拆出独立 `vendor-*` 分包，入口 chunk 缩减至百 KB 级，并消除 Recharts 内联 `<style>` 以保持严格 CSP。

### 修复
- 修复运行配置中「服务与访问入口」与「健康检查」字段分组倒挂以及清空健康探针路径无法保存的问题。
- 修复个人账户页嵌套双 `<main>`、路由 64 位数字 ID 查询参数被 JSON 加引号、以及 `/oauth/consent` 浏览器表单 multipart 提交与反代信任网段频控等一批实机验收缺陷。

### 运维与已知边界
- 当前数据库基线（`migrations/031_init.sql`）适用于新空库初始化；发版冻结前的跨版本迁移策略及剩余待验收项见 [docs/operations.md](docs/operations.md#7-验证状态与限制)。
- 首期定位可信开发者与团队，单 k3s 集群单副本部署，暂不含 Git 自动部署、多副本滚动、多集群迁移与 `master-key` 在线轮换。
