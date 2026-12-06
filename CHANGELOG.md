# 更新日志

本文件记录 Yumme 平台面向发版的用户可见变更与升级注意事项。

## [Unreleased]

### 新增
- **现代云控制台界面与交互改版**：重构全局 52px 吸顶顶栏、交互式面包屑切换器与 `⌘K` 快速跳转面板；统一全局管理、工作空间管理与个人账户的左侧分组导航；将应用「部署与运行」拆分为「运行观测（控制 + 实时日志 + 监控曲线）」「发布记录」「运行配置」三个视图；支持拖拽上传源码快照、分页浏览源码快照列表及文件清单弹窗、下拉直选快照构建与聚焦弹窗一键部署。
- **控制面只读 BFF 聚合与源码快照列表接口**：新增 `SourceService.ListSourceSnapshots` 分页接口与 `ApplicationRuntimeSummary` 只读运行摘要（严格按单应用 `capabilities` 裁剪），补充审计列表 `actor_username` 解析。
- **统一四端权限与实例级远程 MCP 入口**：Web 控制台、API、CLI 与远程 `/mcp` 实时共用同一账户角色权限，支持 PAT 与 OAuth（`access` / `offline_access`），提供 `source_upload_files` 等全套交付工具。
- **生产分发与版本注入**：新增 `internal/lib/buildinfo` 与控制面 / worker / CLI 统一 `version`（`--version`）信息注入；新增 `deploy/server.Dockerfile`、`deploy/worker.Dockerfile`、`deploy/systemd/*.example`、`deploy/kubernetes/control-plane.example.yaml` 及 GitHub Actions CI/Release 工作流。

### 改进
- **对象存储慢 I/O 与数据库连接池隔离**：PostgreSQL 默认最大连接池由 10 提升至 25（支持 `YUMME_DB_MAX_OPEN_CONNS` 调优）；为事务内对象存储 `Open` / `Delete` 增加 `10s` 短超时与并发信号量保护，降低对象存储异常对全站请求的拖慢风险。
- **前端构建分包优化**：通过 Vite 8 / Rolldown 拆出独立 `vendor-*` 分包，入口 chunk 缩减至百 KB 级，并消除 Recharts 内联 `<style>` 以保持严格 CSP。

### 修复
- 修复运行配置中「服务与访问入口」与「健康检查」字段分组倒挂以及清空健康探针路径无法保存的问题。
- 修复个人账户页嵌套双 `<main>`、路由 64 位数字 ID 查询参数被 JSON 加引号、以及 `/oauth/consent` 浏览器表单 multipart 提交与反代信任网段频控等一批实机验收缺陷。

### 运维与已知边界
- 当前数据库基线（`migrations/031_init.sql`）适用于新空库初始化；发版冻结前的跨版本迁移策略及剩余待验收项见 [docs/operations.md](docs/operations.md#7-验证状态与限制)。
- 首期定位可信开发者与团队，单 k3s 集群单副本部署，暂不含 Git 自动部署、多副本滚动、多集群迁移与 `master-key` 在线轮换。
