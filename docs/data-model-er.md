# Yumme 数据模型 ER 图

本页使用 Mermaid 展示 PostgreSQL 执行 [空库基线](../migrations/01_init.sql)（版本 `1`）后的 **30 张业务表**及应用层关联。所有表使用自增 `BIGINT` 主键，数据库外键数为 0。字段、约束和索引见 [逐表数据字典](data-model.md)。

## 主链路

主链路选取从工作空间到源码、构建及发布的主要关联，完整关系在下方分图。

```mermaid
erDiagram
    workspaces ||..o{ applications : "workspace_id"
    applications ||..o{ source_snapshots : "application_id"
    source_snapshots ||..o{ builds : "source_snapshot_id"
    builds ||..o| build_attempts : "build_id"
    builds |o..o{ application_releases : "build_id"
    applications ||..o{ runtime_config_revisions : "application_id"
    runtime_config_revisions |o..o{ application_releases : "runtime_config_revision"
    application_releases ||..o{ deployment_operations : "release_id"
    applications ||..o| application_runtime_states : "application_id"
    deployment_operations |o..o| application_runtime_states : "active_operation_id"
```

## 阅读约定

- 每条线表示逻辑关联，标签使用子表的字段名。复合关联会省略能从上下文看出的 `workspace_id`。完整关联字段见数据字典。
- 双竖线表示恰好一个，圆圈加竖线表示零或一个，圆圈加三叉表示零或多个。图中基数参考关联字段的可空性和子表唯一性约束，具体业务校验由应用层完成。`PK` 和 `UK` 分别标出主键和单列唯一键。
- 各分图以子表归属的领域为准。跨领域引用的父表会重复出现，通常只显示用于定位和关联的字段。
- 每张表的 `created_by` / `updated_by` 审计列及 `audit_events.actor_id` 之外的通用审计引用均指向 `users.id`，图中不逐一绘制。

## 1. 身份与认证

表定义见[「身份与认证」](data-model.md#1-身份与认证9-张)。

```mermaid
erDiagram
    users ||..o{ access_tokens : "user_id"
    users |o..o{ one_time_tokens : "target_id"
    users ||..o{ idempotency_keys : "actor_id"
    workspaces |o..o{ idempotency_keys : "workspace_id"
    users ||..o{ oauth_grants : "user_id"
    oauth_clients ||..o{ oauth_grants : "client_id"
    oauth_grants ||..o{ oauth_sessions : "grant_id"
    oidc_providers |o..o{ oidc_identity_bindings : "provider_id"
    users ||..o{ oidc_identity_bindings : "user_id"

    users {
        bigint id PK
        text username UK
        text email UK
    }
    access_tokens {
        bigint id PK
        bigint user_id
        text token_hash UK
    }
    one_time_tokens {
        bigint id PK
        text purpose
        bigint target_id
        text token_hash UK
    }
    idempotency_keys {
        bigint id PK
        bigint workspace_id
        bigint actor_id
        text action
        text key
        bigint result_id
    }
    oauth_clients {
        bigint id PK
        text client_id UK
    }
    oauth_grants {
        bigint id PK
        bigint user_id
        bigint client_id
        text resource
    }
    oauth_sessions {
        bigint id PK
        text kind
        text signature UK
        bigint grant_id
    }
    oidc_providers {
        bigint id PK
        text name UK
        text issuer UK
    }
    oidc_identity_bindings {
        bigint id PK
        bigint provider_id
        text issuer
        text subject
        bigint user_id
    }
```

说明：`idempotency_keys.workspace_id` 取 `0` 表示实例级操作；`one_time_tokens.target_id` 按 `purpose` 指向 `users.id`（`USER_ACTIVATE` / `PASSWORD_RESET`）或 `execution_nodes.id`（`WORKER_REGISTER`，见「执行节点与镜像仓库」分图）。构建、部署等写操作的幂等受理结果由 `result_id` 按 `action` 解释。

## 2. 审计与实例设置

表定义见[「审计与实例设置」](data-model.md#2-审计与实例设置2-张)。

```mermaid
erDiagram
    users |o..o{ audit_events : "actor_id"
    workspaces |o..o{ audit_events : "workspace_id"
    applications |o..o{ audit_events : "application_id"

    audit_events {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint actor_id
        text action
        text object_type
        text object_id
    }
    instance_settings {
        bigint id PK
        text group_key UK
        bigint revision
    }
```

说明：`audit_events.actor_id` 为 `NULL` 表示系统后台任务或 worker 自主动作；`instance_settings` 不被其他表引用，仅由全局管理员经领域服务读写。

## 3. 工作空间与应用

表定义见[「工作空间与应用」](data-model.md#3-工作空间与应用5-张)。

```mermaid
erDiagram
    users ||..o{ workspace_members : "user_id"
    workspaces ||..o{ workspace_members : "workspace_id"
    workspaces ||..o{ applications : "workspace_id"
    users ||..o{ application_members : "user_id"
    applications ||..o{ application_members : "application_id"
    applications ||..o| application_cleanup_jobs : "application_id"

    workspaces {
        bigint id PK
        text slug UK
    }
    workspace_members {
        bigint id PK
        bigint workspace_id
        bigint user_id
    }
    applications {
        bigint id PK
        bigint workspace_id
        text name
        text address_suffix
    }
    application_members {
        bigint id PK
        bigint application_id
        bigint user_id
    }
    application_cleanup_jobs {
        bigint id PK
        bigint application_id UK
        bigint node_id
        text state
    }
```

说明：`applications` 在同空间内按 `(workspace_id, name)` 的部分唯一索引保留名称（`DELETED` 行让出名称）；`application_cleanup_jobs.node_id` 指向 `execution_nodes.id`（见「执行节点与镜像仓库」分图）。

## 4. 执行节点与镜像仓库

表定义见[「执行节点与镜像仓库」](data-model.md#4-执行节点与镜像仓库3-张)。

```mermaid
erDiagram
    execution_nodes ||..o{ worker_certificates : "node_id"
    execution_nodes |o..o{ one_time_tokens : "target_id"
    execution_nodes ||..o{ application_cleanup_jobs : "node_id"
    execution_nodes |o..o{ builds : "node_id"
    execution_nodes |o..o{ build_attempts : "node_id"
    execution_nodes |o..o{ application_runtime_states : "node_id"
    registries ||..o{ builds : "registry_id"
    registries |o..o{ application_releases : "registry_id"

    execution_nodes {
        bigint id PK
        text worker_id UK
        text cluster_node_uid
        text status
        boolean build_ready
        boolean runtime_ready
        boolean ingress_ready
        boolean metrics_ready
    }
    registries {
        bigint id PK
        text url
        text encrypted_password
    }
    worker_certificates {
        bigint id PK
        text serial UK
        bigint node_id
        text certificate_sha256 UK
    }
```

说明：worker 经 mTLS 认证后自探测并直接上报 `execution_nodes` 的能力位（原线下资格审批表已移除）；`one_time_tokens(purpose = 'WORKER_REGISTER').target_id` 指向 `execution_nodes.id`。`registries` 只被构建与发布按 `registry_id` 引用，自身不外联。

## 5. 源码、Git 与构建

表定义见[「源码、Git 与构建」](data-model.md#5-源码git-与构建6-张)。

```mermaid
erDiagram
    applications ||..o{ source_snapshots : "application_id"
    applications ||..o| application_git_sources : "application_id"
    applications ||..o{ build_config_revisions : "application_id"
    applications ||..o{ application_build_secrets : "application_id"
    applications ||..o{ builds : "application_id"
    users ||..o{ builds : "actor_id"
    source_snapshots |o..o{ builds : "source_snapshot_id"
    builds ||..o| build_attempts : "build_id"
    builds |o..o{ builds : "retry_of"

    source_snapshots {
        bigint id PK
        bigint application_id
        text storage_key UK
        text state
        text sha256
    }
    application_git_sources {
        bigint id PK
        bigint application_id UK
        text webhook_token UK
        text encrypted_webhook_secret
    }
    build_config_revisions {
        bigint id PK
        bigint application_id
        bigint revision
        jsonb spec
    }
    application_build_secrets {
        bigint id PK
        bigint application_id
        text name
        text encrypted_value
    }
    builds {
        bigint id PK
        bigint application_id
        bigint token_id
        text source_type
        bigint source_snapshot_id
        bigint config_revision
        bigint node_id
        bigint registry_id
        text artifact_digest
        text artifact_state
    }
    build_attempts {
        bigint id PK
        bigint build_id UK
        text job_name UK
        bigint node_id
        boolean occupied
        bigint event_seq
        text last_event_hash
    }
```

说明：`builds.source_snapshot_id` 仅 `source_type = 'SNAPSHOT'` 时非空，`GIT` 来源冻结 `git_repo_url` / `git_branch` / `git_commit_sha`；`config_revision` 按 `(application_id, revision)` 指向 `build_config_revisions`。构建日志与事件明细存 VictoriaLogs，`build_attempts.event_seq` + `last_event_hash` 只作重发去重锚点；`retry_of` 是同一表内的自引用（Mermaid 以同表两端表示）。

## 6. 运行配置、发布与运维

表定义见[「运行配置、发布与运维」](data-model.md#6-运行配置发布与运维5-张)。

```mermaid
erDiagram
    applications ||..o{ runtime_config_revisions : "application_id"
    applications ||..o{ application_releases : "application_id"
    builds |o..o{ application_releases : "build_id"
    application_releases ||..o{ deployment_operations : "release_id"
    deployment_operations |o..o{ deployment_operations : "recovery_of"
    applications ||..o{ application_domain_claims : "application_id"
    deployment_operations |o..o{ application_domain_claims : "last_probe_operation_id"
    applications ||..o| application_runtime_states : "application_id"
    application_releases |o..o{ application_runtime_states : "desired_release_id"
    application_releases |o..o{ application_runtime_states : "serving_release_id"
    deployment_operations |o..o| application_runtime_states : "active_operation_id"

    runtime_config_revisions {
        bigint id PK
        bigint application_id
        bigint revision
        boolean confirmed
        jsonb spec
    }
    application_releases {
        bigint id PK
        bigint application_id
        bigint build_id
        bigint runtime_config_revision
        text image_ref
        text source
    }
    application_domain_claims {
        bigint id PK
        text domain UK
        bigint application_id
        boolean is_default
        text tls_secret_name
        bigint last_probe_operation_id
        boolean last_probe_healthy
    }
    deployment_operations {
        bigint id PK
        bigint application_id
        bigint release_id
        bigint generation
        text action
        text state
        boolean active
        bigint recovery_of
        bigint event_seq
        text last_event_hash
    }
    application_runtime_states {
        bigint id PK
        bigint application_id UK
        bigint node_id
        text runtime_type
        text default_domain
        bigint generation
        bigint desired_release_id
        bigint serving_release_id
        bigint active_operation_id
        text observed_state
    }
```

说明：`application_releases` 二选一绑定构建产物（`build_id` + `repository` + `digest`）或直接镜像引用（`image_ref`）；`runtime_config_revision` 按 `(application_id, revision)` 指向 `runtime_config_revisions`。`deployment_operations` 的 `event_seq` + `last_event_hash` 去重 worker 观测事件重发，事件明细存 VictoriaLogs；运行时资源指标存 VictoriaMetrics，均不落库。

## 运行日志、指标与短时效状态的存放位置

以下数据不属于 PostgreSQL 30 张业务表：

- **VictoriaLogs**：构建日志、运行容器日志、worker 构建/运行事件流。数据库中的 `build_attempts` 与 `deployment_operations` 仅保留 `event_seq` / `last_event_hash` 去重锚点。
- **VictoriaMetrics**：运行 CPU / 内存指标。控制面经 `yumme-server` ↔ `yumme-worker` mTLS 隧道代理查询，数据不出客户集群；未配置外部地址时回退进程内内存存储（重启即失）。
- **Redis**：浏览器 OAuth/OIDC 跳转、同意与登录短时效状态（TTL 自动过期 + 原子消费）。
- **S3 兼容对象存储（默认 RustFS）**：源码归档字节；`source_snapshots.storage_key` 只存逻辑键与摘要。

## 与旧结构的迁移对照

开发期结构调整直接合入 [01_init.sql](../migrations/01_init.sql) 基线重建空库。相对旧多文件结构，本基线的表间关系变化：

- `application_placements` 并入 `application_runtime_states`（首次部署冻结的位置字段）；`deployment_probe_evidence` 并入 `application_domain_claims`（探测状态原地更新）；`build_artifacts` 并入 `builds`（`artifact_digest` / `artifact_state` / `artifact_verified_at` 三列）。
- `source_uploads` 并入 `source_snapshots` 状态机；`source_build_grants` 改为无状态 HMAC 签名令牌（`GET /transfer/source-grants/download`）；`application_build_secret_versions` 并入 `application_build_secrets`；`build_secret_references` 改为读 `builds.config_snapshot` 中冻结的密钥引用。
- `invitations` / `password_resets` / `worker_registration_tokens` 由 `one_time_tokens` 统一承担；`oauth_requests` / `oidc_login_requests` 迁 Redis；`oauth_client_assertions`、`instance_data_keys`、`workspace_allocations`、`workspace_allocation_nodes`、`node_qualifications`、`registry_credential_versions`、`build_log_chunks`、`build_events`、`runtime_observations`、`runtime_log_chunks`、`runtime_metric_samples`、`managed_databases`、`workers`、`commands` 均已移除或外迁（替代方式见[数据字典迁移对照](data-model.md#与旧结构的迁移对照)）。
