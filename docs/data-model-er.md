# Yumme 数据模型 ER 图

本页使用 Mermaid 展示 PostgreSQL 执行 [空库基线](../migrations/031_init.sql) 后的 56 张表及应用层关联。所有表使用自增 `BIGINT` 主键，数据库外键数为 0。字段及约束见 [逐表数据字典](data-model.md)。

## 主链路

主链路选取从工作空间到源码、构建及发布的主要关联，完整关系在下方分图。

```mermaid
erDiagram
    workspaces ||..o{ applications : "workspace_id"
    applications ||..o{ source_snapshots : "workspace_id, application_id"
    source_snapshots ||..o{ builds : "source_snapshot_id"
    builds ||..o| build_attempts : "build_id, node_id"
    build_attempts ||..o| build_artifacts : "build_id, attempt_id"
    build_artifacts ||..o{ application_releases : "artifact_id"
    applications ||..o{ runtime_config_revisions : "workspace_id, application_id"
    runtime_config_revisions ||..o{ application_releases : "runtime_config_revision"
    application_releases ||..o{ deployment_operations : "release_id"
```

## 阅读约定

- 每条线表示逻辑关联，标签使用子表的字段名。复合关联会省略能从上下文看出的 `workspace_id`、`application_id` 或 `instance_id`。完整关联字段见数据字典。
- 双竖线表示恰好一个，圆圈加竖线表示零或一个，圆圈加三叉表示零或多个。图中基数参考关联字段的可空性和子表唯一性约束，具体业务校验由应用层完成。`PK` 和 `UK` 分别标出主键和单列唯一键。
- 各分图以子表归属的领域为准。跨领域引用的父表会重复出现，通常只显示用于定位和关联的字段。表名后的括号用于区分同一张表在关系中的不同角色。
- `runtime_metric_samples.release_id` 由运行观测路径校验。历史 demo 中 `commands.worker_id` 对应兼容表 `workers.id`。

## 工作空间与成员

表定义见[「工作空间与成员」](data-model.md#工作空间与成员)。

```mermaid
erDiagram
    users ||..o{ workspace_members : "user_id"
    workspaces ||..o{ workspace_members : "workspace_id"
    workspaces ||..o{ applications : "workspace_id"
    applications ||..o{ application_members : "workspace_id, application_id"
    workspace_members ||..o{ application_members : "user_id"
    users |o..o{ invitations : "consumed_by"
    users |o..o{ invitations : "created_by"
    workspaces ||..o{ invitations : "workspace_id"

    users {
        bigint id PK
        text username UK
    }
    workspaces {
        bigint id PK
        text slug UK
    }
    workspace_members {
        bigint workspace_id
        bigint user_id
        bigint id PK
    }
    applications {
        bigint id PK
        bigint workspace_id
        text name
        text address_suffix
    }
    application_members {
        bigint workspace_id
        bigint application_id
        bigint user_id
        bigint id PK
    }
    invitations {
        bigint id PK
        bigint workspace_id
        bigint created_by
        bigint consumed_by
    }
```

## 访问凭据与审计

表定义见[「访问凭据与审计」](data-model.md#访问凭据与审计)。

```mermaid
erDiagram
    users ||..o{ access_tokens : "user_id"
    applications ||..o{ access_token_applications : "workspace_id, application_id"
    access_tokens ||..o{ access_token_applications : "token_id"
    users ||..o{ password_resets : "user_id"
    users ||..o{ idempotency_keys : "actor_id"
    workspaces ||..o{ idempotency_keys : "workspace_id"
    users ||..o{ audit_events : "actor_id"
    applications |o..o{ audit_events : "workspace_id, application_id"
    workspaces |o..o{ audit_events : "workspace_id"

    access_tokens {
        bigint id PK
        bigint user_id
    }
    access_token_applications {
        bigint token_id
        bigint workspace_id
        bigint application_id
        bigint id PK
    }
    password_resets {
        bigint id PK
        bigint user_id
    }
    idempotency_keys {
        bigint workspace_id
        bigint actor_id
        bigint id PK
    }
    audit_events {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint actor_id
    }
    applications {
        bigint id PK
        bigint workspace_id
    }
    users {
        bigint id PK
    }
    workspaces {
        bigint id PK
    }
```

## OAuth 与 OIDC

表定义见[「OAuth 与 OIDC」](data-model.md#oauth-与-oidc)。

```mermaid
erDiagram
    users |o..o{ oauth_requests : "user_id"
    oauth_clients ||..o{ oauth_grants : "client_id"
    users ||..o{ oauth_grants : "user_id"
    oauth_grants ||..o{ oauth_sessions : "request_id"
    users ||..o{ oidc_identity_bindings : "user_id"

    oauth_clients {
        bigint id PK
        text client_id UK
    }
    oauth_requests {
        bigint id PK
        bigint user_id
        text request_token UK
    }
    oauth_grants {
        bigint id PK
        bigint user_id
        bigint client_id
    }
    oauth_sessions {
        bigint request_id
        bigint id PK
    }
    oauth_client_assertions {
        text jti_hash UK
        bigint id PK
    }
    oidc_identity_bindings {
        bigint user_id
        bigint id PK
    }
    oidc_login_requests {
        bigint id PK
    }
    users {
        bigint id PK
    }
```

## 实例策略与资源分配

表定义见[「实例策略与资源分配」](data-model.md#实例策略与资源分配)。

```mermaid
erDiagram
    instance_settings ||..o{ execution_nodes : "instance_id"
    instance_settings ||..o{ registries : "instance_id"
    registries ||..o{ registry_credential_versions : "registry_id"
    execution_nodes ||..o{ instance_execution_policies : "build_node_id"
    instance_settings ||..o{ instance_execution_policies : "instance_id"
    registries ||..o{ instance_execution_policies : "registry_id"
    execution_nodes ||..o{ instance_execution_policies : "runtime_node_id"
    instance_settings ||..o{ workspace_allocations : "instance_id"
    workspaces ||..o| workspace_allocations : "workspace_id"
    execution_nodes ||..o{ workspace_allocation_nodes : "node_id"
    workspace_allocations ||..o{ workspace_allocation_nodes : "workspace_id, instance_id"

    instance_settings {
        boolean singleton UK
        bigint id PK
    }
    instance_data_keys {
        bigint id PK
        text purpose UK
    }
    execution_nodes {
        bigint id PK
        bigint instance_id
    }
    registries {
        bigint id PK
        bigint instance_id
    }
    registry_credential_versions {
        bigint registry_id
        bigint id PK
    }
    instance_execution_policies {
        bigint instance_id
        bigint build_node_id
        bigint runtime_node_id
        bigint registry_id
        bigint id PK
    }
    workspace_allocations {
        bigint workspace_id UK
        bigint instance_id
        bigint id PK
    }
    workspace_allocation_nodes {
        bigint workspace_id
        bigint instance_id
        bigint node_id
        bigint id PK
    }
    workspaces {
        bigint id PK
    }
```

## Worker 登记与资格

表定义见[「Worker 登记与资格」](data-model.md#worker-登记与资格)。

```mermaid
erDiagram
    users |o..o{ worker_registration_tokens : "created_by"
    execution_nodes ||..o{ worker_registration_tokens : "node_id"
    execution_nodes ||..o{ worker_certificates : "node_id, worker_id"
    worker_certificates |o..o{ worker_certificates : "rotated_from"
    execution_nodes ||..o{ worker_credential_events : "node_id, worker_id"
    worker_certificates ||..o{ worker_credential_events : "serial"
    users |o..o{ node_qualifications : "created_by"
    execution_nodes ||..o{ node_qualifications : "node_id, worker_id"

    worker_registration_tokens {
        bigint id PK
        bigint node_id
        bigint created_by
    }
    worker_certificates {
        bigint node_id
        text worker_id
        text rotated_from
        bigint id PK
    }
    worker_credential_events {
        bigint id PK
        bigint node_id
        text worker_id
        text serial
    }
    node_qualifications {
        bigint id PK
        bigint node_id
        text worker_id
        bigint created_by
    }
    execution_nodes {
        bigint id PK
        text worker_id UK
    }
    users {
        bigint id PK
    }
```

## 源码与下载授权

表定义见[「源码与下载授权」](data-model.md#源码与下载授权)。

```mermaid
erDiagram
    applications ||..o{ source_uploads : "workspace_id, application_id"
    users |o..o{ source_uploads : "created_by"
    source_snapshots |o..o{ source_uploads : "snapshot_id"
    applications ||..o{ source_snapshots : "workspace_id, application_id"
    users |o..o{ source_snapshots : "created_by"
    source_uploads ||..o| source_snapshots : "upload_id"
    worker_certificates ||..o{ source_build_grants : "certificate_serial"
    execution_nodes ||..o{ source_build_grants : "node_id, worker_id"
    build_attempts ||..o| source_build_grants : "build_id, attempt_id"
    source_snapshots ||..o{ source_build_grants : "snapshot_id"

    source_uploads {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint created_by
        bigint snapshot_id
    }
    source_snapshots {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint upload_id UK
        bigint created_by
        text sha256
    }
    source_build_grants {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint snapshot_id
        bigint build_id
        bigint attempt_id UK
        bigint node_id
        text worker_id
        text certificate_serial
    }
    applications {
        bigint id PK
        bigint workspace_id
    }
    build_attempts {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint build_id UK
    }
    execution_nodes {
        bigint id PK
        text worker_id UK
    }
    users {
        bigint id PK
    }
    worker_certificates {
        text serial UK
        bigint id PK
    }
```

## 构建配置与密钥

表定义见[「构建配置与密钥」](data-model.md#构建配置与密钥)。

```mermaid
erDiagram
    users |o..o{ build_config_revisions : "created_by"
    applications ||..o{ build_config_revisions : "workspace_id, application_id"
    application_build_secret_versions ||..o| application_build_secrets : "id, current_version"
    applications ||..o{ application_build_secrets : "workspace_id, application_id"
    application_build_secrets ||..o{ application_build_secret_versions : "secret_id"
    builds ||..o{ build_secret_references : "build_id"
    application_build_secret_versions ||..o{ build_secret_references : "secret_id, version"

    build_config_revisions {
        bigint workspace_id
        bigint application_id
        bigint created_by
        bigint id PK
    }
    application_build_secrets {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint current_version
    }
    application_build_secret_versions {
        bigint secret_id
        bigint workspace_id
        bigint application_id
        text encrypted_value
        bigint id PK
    }
    build_secret_references {
        bigint workspace_id
        bigint application_id
        bigint build_id
        bigint secret_id
        bigint version
        bigint id PK
    }
    applications {
        bigint id PK
        bigint workspace_id
    }
    builds {
        bigint id PK
        bigint workspace_id
        bigint application_id
    }
    users {
        bigint id PK
    }
```

## 构建执行与产物

表定义见[「构建执行与产物」](data-model.md#构建执行与产物)。

### 构建请求与业务输入

```mermaid
erDiagram
    direction LR
    users ||..o{ builds : "actor_id"
    access_tokens |o..o{ builds : "token_id"
    applications ||..o{ builds : "workspace_id, application_id"
    original_build |o..o{ builds : "retry_of"
    runtime_config_revisions |o..o{ builds : "runtime_config_revision"
    source_snapshots ||..o{ builds : "source_snapshot_id"

    builds {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint actor_id
        bigint token_id
        bigint source_snapshot_id
        bigint runtime_config_revision
        bigint retry_of
    }
    original_build["builds（原构建）"] {
        bigint id PK
        bigint workspace_id
        bigint application_id
    }
    access_tokens {
        bigint id PK
    }
    applications {
        bigint id PK
        bigint workspace_id
    }
    runtime_config_revisions {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint revision
    }
    source_snapshots {
        bigint id PK
        bigint workspace_id
        bigint application_id
    }
    users {
        bigint id PK
    }
```

### 构建执行目标与仓库

```mermaid
erDiagram
    direction LR
    execution_nodes ||..o{ builds : "node_id"
    registries ||..o{ builds : "registry_id"
    instance_execution_policies ||..o{ builds : "policy_revision"
    registry_credential_versions ||..o{ builds : "registry_id, credential_version"

    builds {
        bigint id PK
        bigint instance_id
        bigint policy_revision
        bigint node_id
        bigint registry_id
        bigint credential_version
    }
    execution_nodes {
        bigint id PK
        bigint instance_id
    }
    instance_execution_policies {
        bigint instance_id
        bigint revision
        bigint id PK
    }
    registries {
        bigint id PK
        bigint instance_id
    }
    registry_credential_versions {
        bigint registry_id
        bigint version
        bigint id PK
    }
```

### 执行尝试与输出

```mermaid
erDiagram
    execution_nodes ||..o{ build_attempts : "node_id, worker_id"
    builds ||..o| build_attempts : "build_id, node_id"
    build_attempts ||..o{ build_events : "build_id, attempt_id"
    build_attempts ||..o{ build_log_chunks : "build_id, attempt_id"
    registry_credential_versions ||..o{ build_artifacts : "registry_id, credential_version"
    build_attempts ||..o| build_artifacts : "build_id, attempt_id"

    build_attempts {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint build_id UK
        bigint node_id
        text worker_id
    }
    build_events {
        bigint workspace_id
        bigint application_id
        bigint build_id
        bigint attempt_id
        bigint id PK
    }
    build_log_chunks {
        bigint workspace_id
        bigint application_id
        bigint build_id
        bigint attempt_id
        bigint id PK
    }
    build_artifacts {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint build_id UK
        bigint attempt_id
        bigint registry_id
        bigint credential_version
    }
    builds {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint node_id
    }
    execution_nodes {
        bigint id PK
        text worker_id UK
    }
    registry_credential_versions {
        bigint registry_id
        bigint version
        bigint id PK
    }
```

## 运行配置与发布

表定义见[「运行配置与发布」](data-model.md#运行配置与发布)。

### 配置、运行位置与域名

```mermaid
erDiagram
    users |o..o{ runtime_config_revisions : "created_by"
    applications ||..o{ runtime_config_revisions : "workspace_id, application_id"
    execution_nodes ||..o{ application_placements : "node_id"
    execution_nodes ||..o{ application_placements : "node_id, worker_id"
    instance_execution_policies ||..o{ application_placements : "policy_revision"
    applications ||..o| application_placements : "workspace_id, application_id"
    application_placements ||..o{ application_domain_claims : "workspace_id, application_id"

    runtime_config_revisions {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint created_by
    }
    application_placements {
        bigint application_id UK
        bigint workspace_id
        bigint instance_id
        bigint node_id
        text worker_id
        bigint policy_revision
        bigint id PK
    }
    application_domain_claims {
        bigint workspace_id
        bigint application_id
        bigint id PK
    }
    applications {
        bigint id PK
        bigint workspace_id
    }
    execution_nodes {
        bigint id PK
        bigint instance_id
        text worker_id UK
    }
    instance_execution_policies {
        bigint instance_id
        bigint revision
        bigint id PK
    }
    users {
        bigint id PK
    }
```

### 发布版本与产物

```mermaid
erDiagram
    users ||..o{ application_releases : "actor_id"
    registry_credential_versions ||..o{ application_releases : "registry_id, credential_version"
    build_artifacts ||..o{ application_releases : "artifact_id"
    application_placements ||..o{ application_releases : "workspace_id, application_id"
    application_releases |o..o{ application_releases : "previous_serving_id"
    application_releases |o..o{ application_releases : "rollback_of"
    runtime_config_revisions ||..o{ application_releases : "runtime_config_revision"

    application_releases {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint artifact_id
        bigint runtime_config_revision
        bigint registry_id
        bigint credential_version
        bigint previous_serving_id
        bigint rollback_of
        bigint actor_id
    }
    application_placements {
        bigint application_id UK
        bigint workspace_id
        bigint id PK
    }
    build_artifacts {
        bigint id PK
        bigint workspace_id
        bigint application_id
    }
    registry_credential_versions {
        bigint registry_id
        bigint version
        bigint id PK
    }
    runtime_config_revisions {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint revision
    }
    users {
        bigint id PK
    }
```

## 部署运行与清理

表定义见[「部署运行与清理」](data-model.md#部署运行与清理)。

```mermaid
erDiagram
    users ||..o{ deployment_operations : "actor_id"
    deployment_operations |o..o{ deployment_operations : "recovery_of"
    application_releases ||..o{ deployment_operations : "release_id"
    deployment_operations |o..o| application_runtime_states : "active_operation_id"
    application_releases |o..o| application_runtime_states : "desired_release_id"
    applications ||..o| application_runtime_states : "workspace_id, application_id"
    application_releases |o..o| application_runtime_states : "serving_release_id"
    execution_nodes ||..o{ application_cleanup_jobs : "node_id"
    users ||..o{ application_cleanup_jobs : "requested_by"
    applications ||..o| application_cleanup_jobs : "workspace_id, application_id"

    deployment_operations {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint release_id
        bigint actor_id
        bigint recovery_of
    }
    application_runtime_states {
        bigint application_id UK
        bigint workspace_id
        bigint desired_release_id
        bigint serving_release_id
        bigint active_operation_id
        bigint id PK
    }
    application_cleanup_jobs {
        bigint id PK
        bigint workspace_id
        bigint application_id UK
        bigint node_id
        bigint requested_by
    }
    application_releases {
        bigint id PK
        bigint workspace_id
        bigint application_id
    }
    applications {
        bigint id PK
        bigint workspace_id
    }
    execution_nodes {
        bigint id PK
    }
    users {
        bigint id PK
    }
```

## 运行观测

表定义见[「运行观测」](data-model.md#运行观测)。

```mermaid
erDiagram
    direction LR
    worker_certificates ||..o{ runtime_observations : "certificate_serial"
    execution_nodes ||..o{ runtime_observations : "node_id"
    worker_bound_node ||..o{ runtime_observations : "node_id, worker_id"
    deployment_operations ||..o{ runtime_observations : "operation_id"
    application_domain_claims ||..o{ deployment_probe_evidence : "domain"
    deployment_operations ||..o{ deployment_probe_evidence : "operation_id"
    application_releases |o..o{ runtime_log_chunks : "release_id"
    applications ||..o{ runtime_log_chunks : "workspace_id, application_id"
    applications ||..o{ runtime_metric_samples : "workspace_id, application_id"
    application_releases ||..o{ runtime_metric_samples : "release_id"

    runtime_observations {
        bigint workspace_id
        bigint application_id
        bigint operation_id
        bigint node_id
        text worker_id
        text certificate_serial
        bigint id PK
    }
    deployment_probe_evidence {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint operation_id
        text domain
    }
    runtime_log_chunks {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint release_id
    }
    runtime_metric_samples {
        bigint id PK
        bigint workspace_id
        bigint application_id
        bigint release_id
        timestamptz collected_at
    }
    application_domain_claims {
        text domain UK
        bigint id PK
    }
    application_releases {
        bigint id PK
        bigint workspace_id
        bigint application_id
    }
    applications {
        bigint id PK
        bigint workspace_id
    }
    deployment_operations {
        bigint id PK
        bigint workspace_id
        bigint application_id
    }
    execution_nodes {
        bigint id PK
    }
    worker_bound_node["execution_nodes（节点与 worker）"] {
        bigint id PK
        text worker_id UK
    }
    worker_certificates {
        text serial UK
        bigint id PK
    }
```

## 兼容与迁移元数据

表定义见[「兼容与迁移元数据」](data-model.md#兼容与迁移元数据)。

```mermaid
erDiagram
    workers ||..o{ commands : "worker_id"

    workers {
        bigint id PK
    }
    commands {
        bigint id PK
        bigint worker_id
    }
    goose_db_version {
        bigint id PK
        bigint version_id
        boolean is_applied
    }
```
