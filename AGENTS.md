# 项目约定

## 语言与仓库操作

- 新增或修改的文档、代码注释使用中文；提交信息使用中文并遵循仓库格式。
- 直接在当前分支工作；如需隔离开发，先与负责人确认，不自行创建 worktree。
- 修改保持最小范围，不顺手重构无关代码；实现前说明假设、权衡和验证目标。
- Yummy 当前处于开发期，默认允许破坏式修改。数据库结构、历史数据和接口契约无需兼容旧版本。负责人明确提出兼容要求时，再按指定范围处理。

## 产品与技术文档

- [产品文档](docs/product.md)和[技术文档](docs/technical.md)是项目的主文档。每次修改代码、接口、界面、配置、数据或部署时，在同一变更更新两份主文档的对应章节，核对文档与实现及测试一致。若改动只影响内部实现，在产品文档记录受影响的使用路径及验证，避免把内部调整描述成功能变化。
- 详细资料可以放在 `docs/` 的子文档中，从主文档链接，公共契约以主文档为准。明确区分当前行为、后续范围和待实机验证的项目。完成的临时实施方案在吸收有效内容后删除，移除或迁移时一并更新引用。

## 按任务加载技能

开始实现或评审前，根据实际涉及的事项读取对应的 `SKILL.md`。跨领域改动读取各相关技能。表中的路径也可供未自动发现项目技能的工具直接读取。

| 涉及事项 | 技能 |
| --- | --- |
| 后端 API、领域分层、BFF、进程架构或实例配置 | [yummy-backend](.agents/skills/yummy-backend/SKILL.md) |
| 表结构、迁移、GORM 模型、数据访问或 SQL 方言 | [db-modeling](.agents/skills/db-modeling/SKILL.md) |
| Web 页面、组件、交互、文案或原型 | [yummy-frontend](.agents/skills/yummy-frontend/SKILL.md) |
| 产品范围、空间与应用模型、应用创建、角色权限、管理入口或 Agent 能力 | [yummy-product](.agents/skills/yummy-product/SKILL.md) |
| 构建方式、部署与回滚、启停、资源命名、域名、集群隔离或资源清理 | [yummy-runtime](.agents/skills/yummy-runtime/SKILL.md) |
| 平台日志、指标、trace、审计标识或观测端点 | [yummy-observability](.agents/skills/yummy-observability/SKILL.md) |
