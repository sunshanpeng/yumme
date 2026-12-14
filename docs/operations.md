# Yumme 第一期运维手册

面向自部署与独立托管实例的安装、配置、升级与限制说明。产品只含控制面（`yumme-server serve`）与 worker（`yumme-worker run`）两类常驻进程；CLI 为按需启动的客户端。PostgreSQL、Redis、S3 兼容对象存储（默认 RustFS）、Kubernetes（k3s）、镜像仓库是安装方自备的外部基础设施，产品代码本身不内置这些服务；面向自部署开箱体验，仓库另提供先装 k3s、再全容器化部署上述依赖的一键安装脚本与清单（见下文「部署拓扑与一键安装」）。控制面无状态，不把业务数据写入本地磁盘：配置来自环境变量、命令行参数或只读挂载的配置文件，源码归档保存在对象存储。使用路径见 [产品文档](product.md)，实现及验证边界见 [技术文档](technical.md)。

## 0. 部署拓扑与一键安装（一眼看懂）

| 主机数量 | 推荐部署方式 | 核心说明 |
| --- | --- | --- |
| **1 台主机（最低 2 核 4G，推荐 4C8G+）** | 运行 [scripts/install.sh](../scripts/install.sh) 全容器化 All-in-One | 先装 k3s（关闭 `servicelb` 与 `metrics-server`，不额外安装 Docker），在 `yumme-system` 中容器化部署 PG、Redis、RustFS、内置轻量私有仓库（默认开启，S3 后端直存 RustFS `yumme-registry` 桶，可 `--external-registry` 关闭）、无状态 rootless BuildKit、`yumme-server` 与 1 个集群级无状态 `yumme-worker`（证书存 K8s Secret，0 PVC）。整个平台仅 PG 与 RustFS 带 PVC；检测到 ≤4.5 GiB 内存自动启用 [2c4g.env](../deploy/all-in-one/profiles/2c4g.env) 轻量调优 |
| **2 台及以上（同集群平滑扩容）** | 新机器运行 [scripts/join.sh](../scripts/join.sh)（或原生 `k3s agent`） | **一个 k3s 集群只需要运行一个集群级 `yumme-worker`**。新节点加入后自动进入 `kube-scheduler` 调度池并纳入全集群 Kubelet 指标采集，不需要在新节点重复装 `yumme-worker` 或 BuildKit |
| **多台分离（控制数据与执行解耦）** | 将 PG/Redis/RustFS/仓库外迁至独立机或云托管，执行集群保持 1 个集群级 worker + N 台 `k3s agent` | 控制面无状态可随时迁移重建；构建负载可通过给 `yumme-buildkit` 设置 `nodeSelector` 隔离至高配节点 |

- **免 `git clone` 单行远程安装与扩容**：`scripts/install.sh` 支持直接经 `curl -fsSL <脚本URL> | sudo bash -s -- ...` 管道运行（本机缺少 `deploy/all-in-one/` 时自动按版本拉取 Release 压缩包 `yumme-deploy-<tag>.tar.gz` 并校对 `SHA256SUMS.txt`，无发布包或 `latest`/`main` 时自动回退多源拉取轻量清单文件，结束后自动清理临时目录；亦支持 `--bundle-url` / `--repo` / `YUMME_ALL_IN_ONE_DIR` 覆盖）；安装完成后输出的 `join_command` 同样为免 `git clone` 的 `curl | sudo bash` 单行命令。
- **自动 HTTPS（Traefik ACME）与零手工闭环初始化**：`scripts/install.sh` 传入 `--acme-email <email>`（可配合 `--acme-staging` 测试）时自动生成 k3s Traefik `HelmChartConfig` 开启 Let's Encrypt HTTP-01（持久化 `/data/acme.json`），为控制台与全部应用域名（经 worker `--ingress-cert-resolver=letsencrypt`）自动签发公网 HTTPS 证书；脚本同时调用 `yumme-server admin bootstrap-cluster` 幂等完成集群执行节点登记、worker 一次性注册码与首次 mTLS 登记、内置私有仓库校验及默认平台策略，安装完毕开箱即用。
- **国内外网络分流**：`scripts/install.sh` 与 `scripts/join.sh` 支持 `--region cn|global|auto`。国内（`cn`）自动切换 `INSTALL_K3S_MIRROR=cn`、写入 `/etc/rancher/k3s/registries.yaml` 镜像加速并为 BuildKit 同步加速源，同时支持 `--image-registry` 与 `--registry-mirror` 覆盖；国外（`global`）直连官方源。
- **数据存储路径 `--data-dir`（可选，环境变量 `YUMME_DATA_DIR`，默认 `/var/lib/rancher/k3s`）**：两个脚本均支持。未传或传默认值时，k3s 运行态与镜像位于 `/var/lib/rancher/k3s`、全部持久卷（PG、RustFS、Traefik ACME 证书及应用 PVC）位于 `/var/lib/rancher/k3s/storage`；传入自定义路径（如 `/data/yumme`）时，k3s 运行态与容器镜像落到 `<path>/k3s`、全部持久卷落到 `<path>/storage`，既防止镜像与业务数据撑满小系统盘，又避免卸载 k3s 误删业务存储目录。`install.sh` 在交互终端（含 `curl | sudo bash` 经 `/dev/tty`）首次安装未传该参数时主动询问并说明用途、非必填与默认值、数据盘建议；`join.sh` 同样接受可选 `--data-dir` 将扩容节点的容器镜像与运行数据落盘到指定数据盘；路径确定后的迁移需走备份恢复流程。
- **对 AI Agent 友好**：两个脚本均支持 `--non-interactive`（全参数/环境变量无交互）、`--dry-run`（仅环境与网络预检，不改动系统）和 `--json`（stdout 严格输出单行 JSON，日志全部走 stderr，含明确退出码与可复制的 `join_command`）。交互终端下脚本会在预检后主动询问 `--data-dir`（数据盘存储路径）与 `--acme-email`（开启 Let's Encrypt 自动 HTTPS）（`--non-interactive` 绝不等待 stdin，未指定 `--data-dir` 时在 `--dry-run --json` 的 `warnings` 中提示默认路径 `/var/lib/rancher/k3s`，未提供邮箱与证书时提示自签边界，`data_dir`/`k3s_data_dir`/`storage_path` 字段反馈最终路径）；AI Agent 替用户执行前应先确认 `--data-dir` 与 `--acme-email` 两项可选配置，见 [AI Agent 执行安装前确认清单](../deploy/all-in-one/README.md#ai-agent-执行安装前确认清单)。详尽命令与 2C4G 内存预算见 [All-in-One 部署指南](../deploy/all-in-one/README.md)。

## 1. 构建与依赖

- 工具链：Go（go.mod 声明版本，工具链 1.27.4 验证）、Node（^22/^24/≥26，pnpm 10）、make、openssl（证书）、docker（本地基础设施，可选）。
- `make build-server` 生成内嵌 Web 控制台的 `bin/yumme-server`（先执行 `make install`）。`make build-cli` 生成 `bin/yumme`，`make build-worker` 生成 `bin/yumme-worker`，这两个目标使用 Go 工具链。三个二进制均通过 `internal/lib/buildinfo` 统一注入编译期版本元信息，并支持 `--version` / `version` 子命令。
- 控制面主机安装 `yumme-server`，执行宿主机安装 `yumme-worker`，用户安装 `yumme`。执行宿主机为 Linux/AMD64 时，使用 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 make build-worker` 构建；容器化及标准生产部署模板见 [control-plane Dockerfile](../deploy/server.Dockerfile)、[worker Dockerfile](../deploy/worker.Dockerfile)、[systemd 单元示例](../deploy/systemd/yumme-control.service.example)、[K8s 部署示例](../deploy/kubernetes/control-plane.example.yaml) 与 `.github/workflows/{ci,release}.yml`，变更记录见 [CHANGELOG](../CHANGELOG.md)。构建 Pod 的一次性 runner 由 `cmd/build-runner` 打成镜像。
- 本地 PostgreSQL、Redis 和 RustFS 通过 `docker compose up -d` 启动。`rustfs-init` 随后创建开发桶 `yumme-source` 与集成测试桶 `yumme-test` 并退出。Compose 项目名为 `yumme`，冒烟脚本默认使用 `yumme-postgres-1` 容器。切换本地 Compose 项目时，先停止占用端口的旧 PostgreSQL、Redis 和 RustFS 容器（RustFS 占用 9000 与 9001）。
- 本机开发一键启动：`make dev`（脚本 `scripts/dev.sh`）补启动缺失的 compose 容器，首次运行生成密钥并写入 `var/dev/config.yaml`，在专用库 `yumme_dev` 里迁移并创建管理员 `admin`，再前台启动控制面。迁移基线变化时自动丢弃并重建专用库，`scripts/dev.sh reset` 手动重置。脚本不碰默认库 `demo`，也不重建已有容器（compose 的 postgres 没有命名卷，重建会丢数据）。它只服务本机开发，生产部署按下文「控制面安装与启动」。
- 运行 `yumme-server migrate --database-url …` 通过 Goose 初始化空库。迁移入口使用 PostgreSQL 会话锁，禁止 AutoMigrate。

## 2. 控制面安装与启动

配置文件（可选）：`--config /etc/yumme/config.yaml` 承载全部启动参数（数据库、Redis、监听、密钥、
OAuth、worker TLS、可观测性），键名与命令行 flag 一致，完整示例见仓库 `config.example.yaml`。
读取优先级：显式命令行参数 > 配置文件 > 环境变量 > 内置默认值；未指定 `--config` 时依次查找
`./config.yaml` 与 `/etc/yumme/config.yaml`。含密钥的文件权限设为 0600；改配置文件需重启进程生效。

1. 准备 PostgreSQL、Redis（会话、频控与 OAuth/OIDC 短时效状态）与 S3 兼容对象存储（保存源码归档，见下文「对象存储」）；可选部署 VictoriaLogs / VictoriaMetrics 承载日志与指标（参数见下表）。
2. `yumme-server migrate --database-url "postgres://user:pass@host:5432/db?sslmode=disable"`。
3. 初始化首位全局管理员（无匿名初始化接口）：
   `yumme-server admin init --database-url … --username <管理员> --password-stdin`
4. 生成三把独立密钥（Base64 32 字节）：`openssl rand -base64 32`，分别作为 session-key / csrf-key / master-key；如需 OAuth 与远程 MCP 再加 oauth-key。
5. 在对象存储里创建桶，并签发只限该桶的访问密钥。控制面启动时会写入、读回并删除一个探针对象，桶不存在或凭据无权限时拒绝启动。
6. 启动：`yumme-server serve`。关键参数（均有同名环境变量，密钥推荐走环境变量）：

| 参数 | 说明 |
|---|---|
| `--database-url` | PostgreSQL 连接地址 |
| `--redis-addr` | Redis 地址或 redis(s) URL |
| `--public-addr` | HTTP 监听地址（默认 127.0.0.1:8080） |
| `--admin-addr` | 管理监听：/healthz 与 /metrics（默认 127.0.0.1:8082，只绑回环，公网不可达，不进反向代理） |
| `--public-base-url` | 明确的公开站点根 URL，不从请求头推断 |
| `--session-key` / `--csrf-key` / `--master-key` | 三把独立密钥；master-key 丢失则已加密的源码授权令牌、仓库凭据、构建密钥、所有工作空间的数据密钥与实例数据密钥（含账号联系方式等可搜索字段）不可解密，当前不支持轮换，必须随数据库一同备份 |
| `--oauth-key` | 留空关闭 OAuth 与远程 MCP |
| `--object-store-endpoint` / `--object-store-bucket` | 对象存储 API 根地址与桶（必填）；端点必须 HTTPS，桶必须预先创建 |
| `--object-store-access-key` / `--object-store-secret-key` | 对象存储访问密钥（必填，推荐用环境变量 `OBJECT_STORE_ACCESS_KEY`、`OBJECT_STORE_SECRET_KEY`） |
| `--object-store-region` | 签名区域，默认 `us-east-1`；RustFS 不校验 |
| `--worker-ca-cert` / `--worker-ca-key` | worker 登记签发 CA；留空禁用登记与 worker 网关 |
| `--worker-cert` / `--worker-key` / `--worker-addr` | worker mTLS 监听的服务端证书与地址（默认 127.0.0.1:8443） |
| `--allow-local-http` | 仅开发：允许回环 HTTP（控制台与对象存储端点都适用）；生产必须 HTTPS |
| `--victoria-logs-url` | VictoriaLogs HTTP 根地址；构建/运行日志与 worker 事件写入外部存储，保留边界由其保留策略管理。留空时使用进程内内存存储（重启即失） |
| `--victoria-metrics-url` | VictoriaMetrics HTTP 根地址；运行时指标写入外部存储。留空时使用进程内内存存储（重启即失） |
| `--victoria-token` | VictoriaLogs/VictoriaMetrics 可选共享 Bearer 令牌（推荐用环境变量 `VICTORIA_TOKEN`） |
| `--disable-system-status` | 可选关闭「全局管理 → 系统状态」预设只读观测与组件日志入口（适用于控制面与客户集群分离的托管控制面形态；开源自部署默认开启） |

产品冒烟：`make smoke`（临时库自动清理，验证迁移→管理员→启动→登录→建空间→OAuth 元数据）。

### 对象存储

控制面把源码归档（用户上传的 tar.gz，单个不超过 256 MiB）保存在 S3 兼容对象存储，自身不写本地磁盘。对象存储是必选依赖：启动时写入、读回并删除一个探针对象，桶不存在、凭据无权限、证书不受信任或端点不可达时拒绝启动，错误信息会指出原因。运行期间不可用时：源码上传、完成校验和快照下载返回「源码存储不可用，请重新上传」，构建取源码得到 503（构建失败），过期回收失败后下一轮重试。存储明确拒绝或快速失败时，登录、配置管理和已发布应用不受影响；同时控制面默认提供 25 个数据库连接（`MaxIdleConns=10`，可通过 `YUMME_DB_MAX_OPEN_CONNS` 在 `5..200` 之间覆盖），并对事务内对象打开头响应与过期删除实施 10 秒超时及 4 路打开并发上限保护（打开后流式读取体不受该 10 秒超时限制），防止慢速对象存储长期占满连接池。启动检查失败会拒绝启动，所以存储故障期间重启控制面会导致整站不可用，运行期间的降级不适用于重启。

适配层使用路径风格寻址，任何兼容服务都可以使用，默认选择的是 RustFS 1.0.0（Apache-2.0）。已验证的范围是适配层契约与启动检查，见 [技术文档](technical.md#源码归档存储)。部署要点：

1. 镜像固定版本（如 `rustfs/rustfs:1.0.0`），不要用 `latest`。
2. 必须显式设置管理员凭据 `RUSTFS_ACCESS_KEY` 与 `RUSTFS_SECRET_KEY`，或用 `RUSTFS_ACCESS_KEY_FILE`、`RUSTFS_SECRET_KEY_FILE` 读取 Secret 挂载的文件。不设置时 RustFS 使用默认的 `rustfsadmin` / `rustfsadmin`。管理员凭据只用于建桶和签发应用凭据，不交给控制面。
3. 数据目录 `/data` 必须是持久卷。镜像以 uid 10001 运行：命名卷无需处理，绑定宿主目录要先 `chown 10001`。
4. S3 端口 9000 只允许控制面访问。控制台端口 9001 带管理权限，不对公网开放。
5. 端点必须是 HTTPS。在 RustFS 上设置 `RUSTFS_TLS_PATH`，指向含 `rustfs_cert.pem` 与 `rustfs_key.pem` 的目录；或放在终止 TLS 的反向代理之后。证书由私有 CA 签发时，在控制面进程的环境里设置 `SSL_CERT_FILE` 指向该 CA 的 PEM 文件。控制面不提供关闭证书校验的开关，`--allow-local-http` 只放行回环地址。
6. 用管理员凭据创建桶（如 `yumme-source`），再创建只限该桶的应用凭据。控制面不建桶，也不需要建桶权限。

应用凭据的策略如下。已用只含这些动作的用户在 RustFS 1.0.0 上跑通全部适配层契约测试（分片上传、服务端复制和列表），该用户访问其他桶和建桶都被拒绝：

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {"Effect": "Allow", "Action": ["s3:ListBucket"], "Resource": ["arn:aws:s3:::yumme-source"]},
    {"Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload"], "Resource": ["arn:aws:s3:::yumme-source/*"]}
  ]
}
```

策略与用户可在 RustFS 控制台的 Identity、`rc admin` 或管理 API 中创建，见 [RustFS 用户与策略](https://docs.rustfs.com/en/security-compliance/iam/policies)。

控制面在分片上传中途崩溃时，已写入的分片留在存储里，既不可见也不会被控制面回收。用管理员凭据在桶上配置生命周期规则 `AbortIncompleteMultipartUpload`，建议 1 天。RustFS 1.0.0 接受并回读该规则，到期后的实际清理未验证。

### 身份接入

- 网页默认使用本地账号密码。OIDC 身份源在运行期由全局管理员在「全局管理」增删改（多身份源，免重启即时生效）：在身份提供方注册回调地址 `https://<控制台域名>/auth/oidc/callback`，按身份源开启首次登录自动建号（JIT）或为已有账号绑定返回的 `sub`。启动参数 `oidc-issuer` / `oidc-client-id` / `oidc-client-secret`（依赖 `oauth-key`）仅作为首组身份源的引导种子，完整的多 IdP 配置以数据库 `oidc_providers` 为准。绑定以 issuer 和 `sub` 为键，邮箱变化不影响绑定；账号创建与空间成员资格仍由 Yumme 管理。
- CLI 可在个人「访问令牌」页创建个人访问令牌（PAT，只需名称与有效期，权限与当前账户角色实时一致），随后用 `yumme auth token --server <控制台地址> --token-stdin` 保存。启用 `oauth-key` 后也可执行 `yumme auth login --server <控制台地址>`，通过浏览器确认授权。个人「Agent 连接」可复制统一 MCP 地址并查询、撤销已有连接。
- 在本地项目目录执行 `yumme use <空间名>/<应用名>`。确认运行配置后，`yumme deploy --dry-run` 预览文件与目标，`yumme deploy` 上传、构建、部署并等待结果。`--build-only` 停在构建阶段，`--no-wait` 返回构建 ID。两者可组合，异步且只构建。未加 `--build-only` 的异步发布由控制面在构建成功后受理，配置或运行版本在此期间发生变化时会拒绝覆盖。用 `--timeout` 调整本地等待时限。若镜像已由外部 CI（如 GitHub Actions）构建并推送至 GHCR 等镜像仓库，可直接执行 `yumme deploy --image <镜像引用> [--registry <id>]`（通过 `YUMME_SERVER` / `YUMME_TOKEN` / `YUMME_WORKSPACE` / `YUMME_APPLICATION` 环境变量即可运行，无需本地目录绑定），完整模板与 AI Agent 清单见 [GitHub CI/CD 接入指南](github-ci-cd.md)。
- 已关联的目录可用 `yumme status` 查看运行状态、`yumme logs --follow` 追踪运行日志、`yumme logs --release <发布 ID>` 筛选来源发布、`yumme logs --build <构建 ID>` 查询构建日志，`yumme metrics` 查询 CPU 与内存采样。远程 MCP 同样提供 `runtime_status`、`runtime_logs`（支持 `releaseId`/`podUid`/`container`/`since`/`until`）和 `runtime_metrics`（支持 `since`/`until`）。
- 远程 MCP 统一地址为 `https://<控制台域名>/mcp`，可从个人「Agent 连接」复制。同时支持 PAT Bearer 与 OAuth 登录（即使未启用 OAuth，仍可用 PAT 接入），权限实时等同于当前用户在控制台上的角色权限（不含改密码与个人凭证管理）。MCP 可通过 `source_upload_files` 直接提交小规模源码文件（最多 200 个文件、总计 2 MiB），或通过 `source_upload_create` + `HTTP PUT` + `source_upload_complete` 上传大归档，也可使用 CLI 上传的已有快照，并按模块操作工作空间、应用、配置、构建、发布观测及平台管理。
- OAuth 端点包括 `/.well-known/oauth-authorization-server`、`/oauth/authorize`、`/oauth/token` 和 `/oauth/revoke`，支持的 scope 为 `access` 与 `offline_access`，规范资源为 `<base>/api` 与 `<base>/mcp`。远程 MCP 发布 `/.well-known/oauth-protected-resource/mcp`，支持受管客户端与 CIMD。依赖匿名动态注册的客户端需要预先确认兼容性。真实外部身份提供方与目标 MCP 客户端的兼容性仍需逐一验收。

## 3. worker 登记与运行

1. 控制面启用 worker CA（见上）。
2. 全局管理员创建执行节点并签发一次性注册码（全局管理或 `InventoryService.CreateNode` + `EnrollmentService.CreateNodeRegistration`）。
3. worker 机上：`yumme-worker register --server https://控制面:8443 --token <一次性码> --state-dir /var/lib/yumme-worker --server-ca-file <控制面CA>`。状态目录 0700（私钥/证书/CA/身份），注册码一次性、不可重放。
4. 能力就绪：worker 经 mTLS 认证后自探测集群节点身份（如 `kube-system` 命名空间 UID）、OS、架构与构建/运行/入口/指标能力，直接上报到执行节点记录并附原因说明；控制面直接信任上报内容并据此展示与调度，无线下资格审批环节。
5. `yumme-worker run` 支持两种运行形态：
   - **集群级模式（推荐默认，不传 `--node-name`）**：一个 k3s 集群只需运行 1 个 `yumme-worker`（可容器化跑在 `yumme-system`）。容器内留空 `--kube-apiserver`/`--kube-ca-file`/`--kube-token-file` 时自动读取标准 In-Cluster ServiceAccount 凭据（仍经 HTTPS/CA 校验，绝不读 kubeconfig），以 `kube-system` 命名空间 UID 为集群身份，交由 `kube-scheduler` 在全集群节点间调度并自动按 `nodes:list` 抓取全部就绪节点的 Kubelet `/metrics/resource`；支持 `--register-token-file` 自动引导首次登记。
   - **单节点兼容模式（显式传入 `--node-name`）**：需显式传入 `--state-dir`、`--kube-apiserver`、`--kube-ca-file`、`--kube-token-file`、`--node-name`、`--build-namespace` 和 `--runtime-namespace`。可选 `--storage-class`、`--ingress-class`、`--runner-image`、`--buildkit-image`（非 `host_build` 时镜像必须固定 digest）。`--journal-dir` 用于持久化事件，默认是状态目录下的 `journal`。
6. 证书轮换：7 天轮换窗（`/worker/rotate` 自动）；轮换与撤销不影响在途构建下载（节点粒度信任），节点全部证书撤销才阻断。

「全局管理 → 执行节点」的集群机器清单读取默认运行节点 worker 的最新心跳。worker 服务账号需要 Kubernetes `nodes:list`，示例权限见 [RBAC 配置](../deploy/kubernetes/rbac.example.yaml)。单次最多 256 台，超过上限时标明截断。worker 离线、上报过期或权限不足时，页面显示原因；调度封锁一列反映节点的 `spec.unschedulable`。

v0.2.0 起的 worker 能力边界：容器化 worker 镜像（[worker Dockerfile](../deploy/worker.Dockerfile)）已内置 `git`，用于集群内 Git 源码拉取构建；全容器化 All-in-One 清单（[00-namespace-rbac.yaml](../deploy/all-in-one/manifests/00-namespace-rbac.yaml)）中的 `yumme-cluster-worker` ClusterRole 新增 `pods/exec`（`create`、`get`），仅供容器 Web 终端使用——运行时由 worker 侧 `kubeexec` 严格限定为自有 `prod-<空间名>` 命名空间内、携带完整 `yumme.dev/*` 归属标签的应用 Pod，`yumme-system` 与 `kube-system` 显式拒绝，仍不授予 `nodes/proxy`、`pods/attach` 或 `delete namespaces`。

使用 VS Code 调试时，`Go: Control` 读取常规启动配置，`Go: Worker` 按 [启动配置](../.vscode/launch.json) 将本机环境中的执行参数传入 `yumme-worker run`。

## 4. 反向代理与 HTTPS（生产必须）

- 公网入口必须由可信反向代理以 HTTPS 终止，并把全部路径（包括 `/auth/`、`/api/`、`/transfer/`、`/oauth/`、`/mcp/`、`/.well-known/`、`/webhooks/git/`、`/ws/`）转发到 `--public-addr` 且保留原始 Host 头（传输与会话校验 Host 必须等于 `--public-base-url` host，防 DNS 重绑定）；`/transfer/` 的大文件上传需放宽反代的 body 上限（源码上限见运行配置）。管理监听 `--admin-addr`（/healthz、/metrics）不进反向代理，Prometheus 抓取走管理网络或带访问控制的内部通道。
- **Webhook 与 WebSocket 透传（v0.2.0）**：Git Webhook（`/webhooks/git/:token`）与容器终端 WebSocket（`/ws/workspaces/:workspaceId/apps/:appId/terminal`）也走公网入口。反向代理必须支持 `Upgrade: websocket` / `Connection: Upgrade` 透传：Traefik 开箱即用；Nginx 需在对应 location 设置 `proxy_http_version 1.1`、`proxy_set_header Upgrade $http_upgrade`、`proxy_set_header Connection "upgrade"` 并放宽读写超时。终端的同源校验要求实际访问域名与 `--public-base-url` 一致，反代不得改写 Host。
- 反向代理须设置 `X-Forwarded-For`，并用 `--trusted-proxy-cidrs`（配置文件键同名）把代理地址声明为可信：命中时登录与匿名端点频控按转发链右起第一个不可信地址计数。代理必须把对端地址追加到已有转发链（nginx 的 `$proxy_add_x_forwarded_for`；HAProxy `option forwardfor` 追加的独立头行会被合并成一条链处理），不能原样透传客户端自带的头。网段只列代理自身的地址，不要写客户端所在的网段，前缀长度 0 会被拒绝；还要用网络策略或安全组限制只有代理能访问 `--public-addr`，否则同网段的其他主机可以自带转发头。未配置时按直连对端地址计数：代理后全部请求共享同一计数器，登录成败、账号激活、密码重置共用一个计数，`/oauth/authorize` 单独计数，各自在 15 分钟内第 21 次起被拒。代理未携带转发头或链路畸形时回退对端地址计数。解析结果只用于频控，不参与身份与授权判断。2026-12-05 已在 `tencent-sh` 真实 Traefik 与 Nginx（`$proxy_add_x_forwarded_for`）反代链路上实机验收来源解析、伪造头折叠、`/oauth/authorize` 独立计数及缺失网段时的连带拒绝；HAProxy 与云负载均衡链路仍待实机验证。
- 应用 HTTPS：支持两种模式——① 在安装时传入 `--acme-email` 启用 Traefik Let's Encrypt ACME（worker 透传 `--ingress-cert-resolver=letsencrypt`），未绑定静态 Secret 的应用域名自动签发公网证书；② 管理员预置 TLS Secret 并通过 `SetDomainTLSSecret` 绑定到域名声明（优先级高于自动 ACME），发布领取时全部域名绑定同一非空 Secret 才下发静态 `spec.tls`，否则失败关闭。
- 本地开发可用 `--allow-local-http`。

## 5. 运行配置与数据保留

- 登录与匿名端点频控：20 次/15 分钟/账号与来源 IP（Redis `yumme:login:*`；`yumme:endpoint:*` 限 `/oauth/authorize`）。来源地址按可信代理配置解析（见 §4），未配置时按直连对端计数。自动化测试连续全量运行前需清理这两个前缀键或等待窗口。
- OAuth 客户端收敛：CIMD 未验证发布者客户端追加资源前校验为实例规范资源（`/api` 或 `/mcp`），单客户端资源数组上限 100；从未建立授权的激活客户端保留 24 小时，由控制面后台清理循环随过期授权请求一并删除。被停用或有授权记录（含已撤销）的客户端保留——停用是管理员意志，删除会被 CIMD 再登记复活。
- 源码保留：快照与上传各自有到期时间；控制面后台循环每 10 分钟清理过期上传与无引用快照；被构建引用的快照仅删除对象、保留墓碑行；在途构建引用的对象绝不删除。收包临时对象（`source/part/` 前缀）超过 1 小时仍在，视为进程崩溃遗留并回收。数据库是源码清单的事实源：对象丢失后，对应快照读取返回「源码存储不可用，请重新上传」。
- 运行日志与构建日志存储在 VictoriaLogs，指标采样存储在 VictoriaMetrics；保留边界由两者在客户集群侧的保留策略管理，控制面经 worker mTLS 隧道代理查询。未配置 `--victoria-logs-url` / `--victoria-metrics-url` 时使用进程内内存存储（重启即失），生产实例应配置外部观测后端。
- 空间管理员可在「应用 → 已归档应用」发起删除。平台等待正在执行的构建结束，再由 worker 清理集群资源。若仍有持久卷，需输入应用名单独确认。删除 PVC 前按存储回收策略核对备份和底层数据影响。清理需要更新后的 worker 和对应 RBAC，worker 离线或版本未更新时任务等待。完成后释放名称，原应用 ID 与审计、历史数据的关联继续保留。

## 6. 升级与备份

- 切换到当前数据库基线时，按下文 [空库重建](#空库重建) 流程更新。开发期数据库结构变化直接合入空库基线 [01_init.sql](../migrations/01_init.sql)（版本 `1`），升级到含基线变更的版本需重建到全新实例；基线冻结后的增量迁移另行按发版版本提供。控制面和 worker 使用同一 Git 版本。
- worker 为无状态进程：Pod 或宿主重启后事件序号与控制面不一致时，控制面在序号冲突回执中携带期望序号（`WorkerRejection.expected_next_seq`），worker journal 自动播种并重同步 `deployment` / `runtime-log` 通道（详见 [技术文档](technical.md#5-运行观测与平台可观测性)）；升级后 worker 重启不再产生 `SEQUENCE_CONFLICT` 日志噪音。
- 备份必须成套：PostgreSQL + master-key。缺任何一个，源码授权/仓库凭据恢复即不完整。对象存储里的源码归档只是上传到构建完成、快照到期之间的缓冲，用户本地仍有源码；建议随数据库同一恢复点备份该桶，但不备份也不阻碍恢复，丢失的快照需要重新上传，已发布的应用不受影响。
- 会话存于 Redis，可整库丢失重建（用户重新登录）；OAuth 授权族随 oauth-key 丢失失效。

备份恢复应覆盖三个位置：

| 位置 | 数据与恢复顺序 |
| --- | --- |
| 控制面 | 暂停写入后成套备份 PostgreSQL 与启动配置，建议同时备份对象存储的源码桶。先恢复数据库和源码桶，再恢复密钥并启动同版本控制面。保留 master-key 以解密历史配置、构建密钥、仓库凭据及各空间的数据密钥。构建日志、运行日志与指标存于 VictoriaLogs / VictoriaMetrics，随其自身存储的备份与保留策略管理（内存形态下随重建丢失）。 |
| worker | 保留 CA 私钥和证书、服务端 TLS 证书，以及 worker 的状态目录和 journal。恢复到同一受管集群时核对节点身份和证书状态。 |
| 应用运行集群 | 单独备份 k3s 状态、入口证书、镜像仓库的必要历史镜像和应用卷数据。需要应用一致性的卷应先暂停写入，按对应 StorageClass 或存储提供方流程恢复。 |

恢复演练使用隔离实例和测试域名。检查工作空间与权限、源码下载、配置解密、日志、worker 重连，以及一个带卷应用的历史数据。保留演练结果和恢复耗时。

2026-11-25 在本机两个独立 PostgreSQL 数据库、两份源码目录和分别使用 Redis 逻辑库的控制面上完成早期本机恢复演练（备份至恢复 2 秒）。

2026-12-05 在 `tencent-sh`（Linux/AMD64，k3s v1.34.5 + PostgreSQL 18 + Redis 7 + RustFS 1.0.0 HTTPS）完成覆盖全部三个位置的实机恢复演练：

- **备份（用时 1 秒）**：先对带 PVC 与加密变量的演练应用 `dr-vault-app` 执行 `STOP` 暂停卷写入，再成套备份 PostgreSQL（`pg_dump -Fc`）、`control.yaml`（含 `master-key`）、RustFS `yumme-source` 桶全部 8 个对象、worker CA/服务端 TLS/状态目录与 journal，以及 `local-path` 宿主卷归档。
- **控制面与对象存储隔离恢复（用时约 9 秒）**：在同机隔离库 `yumme_dr`（`pg_restore --exit-on-error`）、独立 RustFS 桶 `yumme-source-dr`（最小权限恢复凭据回传全部对象）和 Redis 逻辑库 2 上拉起隔离控制面，实测通过登录、应用查询、跨空间越权 404 拒绝、审计历史读取、经恢复后的 RustFS 桶下载源码并精确匹配 SHA-256、`master-key` 解密恢复历史敏感运行配置（`RestoreRuntimeConfig` 与 `keepExisting`）、历史运行日志读取，以及使用从备份解包的原 `worker-cert.pem`/`worker-key.pem` 通过恢复实例 mTLS 网关 `VerifyPeer`（无客户端证书返回 401）。
- **k3s 应用卷灾难恢复（用时 50 秒，含停启核验）**：清空 `dr-vault-app` 对应 `local-path` 宿主卷目录，重启后确认 `GET /read` 返回 404；再次 `STOP`、从备份 tar 还原目录并恢复 `1000:1000` 属主后 `START`，公网 HTTPS 读回原持久数据与加密敏感变量校验结果一致。演练后已清理临时库与临时桶。

### 空库重建

[基线 01](../migrations/01_init.sql)（当前开发期合并后的 30 表空库基线，版本号 1；正式发版冻结后通过增量迁移演进）面向空库。同名表冲突会使基线事务回滚。

1. 在旧实例仍运行时，按原流程处理需要清理的工作负载、域名和卷。完成后停止旧控制面和 worker。新实例的数字 ID 会从各表的序列起点开始分配。
2. 为新版准备空 PostgreSQL 库、独立 Redis 实例或逻辑库、新的对象存储桶和 worker 状态目录。执行 `yumme-server migrate`，初始化管理员并启动新版。
3. 重新登记 worker、配置仓库和执行策略，再创建工作空间与应用，重新上传源码、构建和发布。

## 7. 验证状态与限制

### 7.1 实机部署形态（2026-11-13 至 2026-11-18，tencent-sh）

- 公网入口由可信反向代理终止 HTTPS 时，控制面必须加 `--behind-tls-proxy`（豁免 gorilla/csrf 的 TLS 检查；Cookie Secure、Host 与 Origin 校验不变）。不加该标志则所有 Cookie 会话写请求 403。
- 输出仓库凭据必须先经全局管理员 VerifyRegistry 验证（真实网络/认证探测，可选读取引用），成功才标记 verified；凭据更新会重置标记，需重新验证。构建与部署均以该标记为准。
- 构建执行形态：k8s pod 内嵌套 rootless 不可行（containerd 锁定挂载+默认 seccomp），采用节点级 rootless BuildKit 守护（worker 资格 `host_build: true` + `allow_privilege_escalation: true`，宿主专用用户 systemd user 服务；需要 uidmap 包与 sysctl `kernel.apparmor_restrict_unprivileged_userns=0`）。worker 启动参数加 `--buildkit-addr`（守护 socket）与 `--buildctl-path`。守护的 buildkitd.toml 需为 docker.io 配置镜像加速（不经 containerd 加速）。（注：此为该轮的历史宿主部署形态；当前 all-in-one 全容器化部署改用集群内无状态 `yumme-buildkit`（`tcp://yumme-buildkit:1234`），不再依赖宿主 systemd `buildkitd`。）
- 应用镜像必须是 non-root 兼容（构建 pod 固定 uid 1000）：官方 nginx 需换 nginx-unprivileged 变体。
- 带端口的私有仓库：凭据 auths 键为完整 host:port（缺陷⑤修复后行为）。
- k3s 1.34 已知坑：config.yaml 的 tls-san 占位符会在证书重签时导致启动循环失败；registries.yaml 生成的 hosts.toml 丢弃 auth（需手工恢复）；certs.d 目录名必须为字面 host（含冒号）。

### 7.2 一期收口实机验收（2026-12-05，tencent-sh）

在同一台 `tencent-sh`（Ubuntu 24.04 x86_64，k3s v1.34.5+k3s1）上按 [空库重建](#空库重建) 清空旧版并部署 PostgreSQL 18、Redis 7、RustFS 1.0.0（HTTPS + 私有 CA）、`yumme-server` 与 `yumme-worker`，完成以下实机验收（保留同机非 Yumme 业务不变）：

- **对象存储（RustFS 1.0.0）**：HTTPS + 私有 CA（`SSL_CERT_FILE`）与最小权限 IAM 用户（`ListBucket`/`Get`/`Put`/`Delete`/`AbortMultipartUpload` 通过，建桶与跨桶 403）及 `AbortIncompleteMultipartUpload`（1 天）生命周期规则实测通过；验证未信任 CA 与无权限桶启动失败关闭且不泄露端点/凭据；经 Traefik HTTPS 完成 18 MiB（>16 MiB 分片阈值）源码上传且无 `source/part/` 残留；重启 `yumme-control` 后无状态下载并校验 SHA-256 一致；将 `yumme-rustfs` 缩容至 0 后确认登录与常规列表查询不受影响、源码读写返回 503「源码存储不可用，请重新上传」且不泄露底层地址，恢复后同上传会话重试成功。
- **真实反向代理频控**：在真实 Traefik（`trusted-proxy-cidrs` 配集群 Pod 网段）下验证 20 个伪造 `X-Forwarded-For` 折叠为同一真实源 IP、第 21 次登录 429，且 `/oauth/authorize` 独立计数 429；在真实 Nginx（`$proxy_add_x_forwarded_for`）下完成对照实验：未配代理网段时客户端 B 被客户端 A 连带 429，配置后客户端 A 429 而客户端 B 经同一代理正常 200 登录。
- **Railpack v0.43.0 纯源码构建到 HTTPS 与回滚**：无 Dockerfile 的纯 Go 源码自动识别为 `RAILPACK`，宿主 rootless BuildKit 构建推入私有仓库并校验 digest（72 秒），`ReadBuildLogs` 返回完整含框线字符的构建日志；自动发布到默认域名 `*.122.51.59.201.sslip.io` 通过公网 HTTPS（`runAsNonRoot` uid 1000 及加密敏感变量注入生效）；核验按 `releaseId` 筛选的运行日志与 Kubelet CPU/内存采样；验证 worker 重启后 `claimResume`（`RECONCILE`）自动恢复运行态、日志与指标采集；绑定自定义域名与预置 TLS Secret（`SetDomainTLSSecret`）后经严格 `--cacert`（无 `-k`）验证真实证书链 HTTPS；`RollbackDeployment` 回滚首版后公网 HTTPS 与单块运行日志恢复正常。
- **Railpack 宿主构建运维要点**：worker 以 `nobody` 执行 `railpack`，因此 `/opt/yumme` 及 `--railpack-path` 指向的二进制须具备 `0755` 可执行权限；`railpack v0.43.0` 默认将 `mise` 安装到 `/tmp/railpack/mise/mise-2026.10.14`，在访问 GitHub 受限的网络需预置该二进制（`0755`）；同时应在 `buildkitd.toml` 为 `ghcr.io` 配置可用镜像或本地回环镜像缓存 `railpack-frontend:v0.43.0`、`railpack-builder:mise-2026.10.14` 与 `railpack-runtime:mise-2026.10.14`，并通过 `--railpack-frontend-image` 固定同版本 linux/amd64 digest。
- **PVC 停启保卷、确认删卷、最小 RBAC 与隔离**：带 `local-path`（`WaitForFirstConsumer`）PVC 应用写入数据后 `STOP` 保卷、`START` 恢复数据完整；归档后退出常规列表并可在归档列表查询；`DeleteApplication` 清理 Deployment/Service/Ingress 并保留 PVC 进入 `WAITING_VOLUMES`；错误确认名返回 400 拒绝，输入准确应用名 `DeleteApplicationVolumes` 后彻底删卷并释放名称，重建同名应用获得新 ID（`3 → 4`）。使用 worker 真实 SA token（`--kubeconfig=/dev/null`）核验 [RBAC 配置](../deploy/kubernetes/rbac.example.yaml)：允许 `get/list nodes` 与本节点 `nodes/metrics`（Kubelet `/metrics/resource` 200），拒绝跨节点 `nodes/metrics`、`nodes/proxy`、`pods/exec`、`pods/attach`、`delete namespaces` 与 `*/*`。实测 `kube-router` CNI 下的 `yumme-workspace-isolation` `NetworkPolicy`：同命名空间探针 200，跨命名空间探针连接被拒。
- **三位置与 PVC 灾备恢复**：已按 §6 在隔离库、隔离 RustFS 桶、原 worker 证书与真实 k3s PVC 上全链演练通过。
- **本轮实机收口顺带修复并入库的缺陷**：① `yumme-worker` 忽略 `--server-ca-file`；② 宿主长构建期间收到 `RECONCILE` 未续租导致误判 `LOST`；③ 多字节 UTF-8 日志跨分块截断导致 `ReadBuildLogs` 500；④ `ClusterRole/yumme-worker-cluster` 缺 `services:update`（并收紧 `pods`/`events` 权限与补齐 YAML 分隔符）；⑤ `claimResume` 漏填 `Domains`/`TLS` 且 `RECONCILE` 误走 `Apply` 与凭据版本指纹不一致；⑥ 低频运行日志阻塞读流未定时刷出、`PodLogOptions.TailLines=0` 跳过启动日志，以及 K8s 30 秒全局客户端超时导致日志流每 30 秒断流重复回放；⑦ 回滚首版时 `Placement` 结构体直接 `!=` 触发 PostgreSQL `timestamptz` 纳秒截断与时区误判；⑧ Pod 固定 `NodeName` 绕过 scheduler 导致 `WaitForFirstConsumer`（k3s 默认 `local-path`）PVC 永久 `Pending`（改为建 PVC 时预写 `volume.kubernetes.io/selected-node`）。
- **2026-12-06 增量部署与联调（tencent-sh）**：升级控制面/worker/CLI 至统一 `buildinfo` 版本注入与现代云控制台改版构建，在空表确认后清理旧版 OAuth/PAT 列与关联表，核验三二进制 `version` 输出与服务健康检查；在严格校验 `acceptance-ca.crt` 证书链的公网 HTTPS（`https://122.51.59.201.nip.io`，不使用 `-k`）下验证静态资源与严格 CSP、`accept-ws` BFF 运行摘要与运行时/构建/快照/节点/审计接口（含 `CompareRuntimeConfigs` 与 `PreviewDeployment` 回滚预检）、临时 PAT 下 `yumme` CLI（`version` / `workspace list` / `app list` / `status` / `logs` / `metrics`）、`/.well-known/oauth-protected-resource/mcp`（含 `access`/`offline_access`）、未认证 `/mcp` 401 `WWW-Authenticate`、已认证 `/mcp`（`initialize`、87 工具列表及 `workspace_list`/`app_list`/`runtime_status`/`runtime_metrics`）以及撤销 PAT 后即时 401。内置无头浏览器沙箱对自签 CA 站点 `https://122.51.59.201.nip.io` 返回 `ERR_CONNECTION_CLOSED`，同版本内嵌 Web UI 已通过本机 6 组/19 用例 Playwright E2E（含重构后的 `oauth-flow.spec.ts`）与桌面 Chromium 走查。

### 7.3 全容器化 v0.1.0-rc.1 / rc.2 一键部署与 5 分钟冷装验收（2026-12-12，tencent-sh）

清理旧版宿主部署与 k3s 残留（保留同机非 Yumme 的 `docker.service` 与 `derper` 容器）后，在干净 2C4G 主机（Ubuntu 24.04 x86_64，实测 3724 MiB 内存 + 4 GiB Swap，47-48 GiB 可用磁盘）上用 `scripts/install.sh`（`--region cn --profile auto` 自动命中 2c4g 档 + 内置 S3 后端 `registry:2` + 自签证书）完成全容器化一键部署与全链路验收（全程严格 `--cacert`，未使用 `-k`，无任何密钥/密码/PAT 明文外泄）：

- **从零冷装计时实测（`v0.1.0-rc.2` 正式 GHCR 镜像，彻底清空重装）**：总耗时 **83 秒（1 分 23 秒，远低于 5 分钟目标）**；分阶段为 `install-k3s` 19s、前置 7 镜像 4 并发预拉 29s（`busybox` 4s、`redis` 6s、`postgres` 10s、`registry` 18s、`yumme-server` 23s、`buildkit` 23s、`rustfs` 24s；`yumme-worker` 独立后台异步预拉 37s 与数据面完全重叠）、`deploy-infra`（PG/Redis/RustFS/`rustfs-init` 零重启）22s、`deploy-controlplane`（Server/Registry/BuildKit/`bootstrap` Job）8s、`bootstrap-cluster` + `deploy-worker` 约 5s。幂等重跑（`--json` stdout 严格纯 JSON）耗时 **28 秒**。
- **边界与资源**：全部 9 个工作负载 Running/Completed 且 0 重启；仅 `yumme-postgres-data`（5 Gi）与 `yumme-rustfs-data`（15 Gi）2 个 PVC；`yumme-worker-identity` Secret 自动生成且 `yumme-worker-bootstrap` 已清理；数据库 `goose_db_version` 为 `1`（新基线 `01_init.sql`）；整机可用内存约 2.0 GiB（工作负载约 240 MiB：server 17 MiB、worker 10 MiB、buildkit 17 MiB、registry 8 MiB、postgres 60 MiB、redis 5 MiB、rustfs 73 MiB、traefik 25 MiB）；控制台 `GET /` 返回 HTTP/2 200 含 `/assets/` 与严格 CSP（`script-src 'self'`）。
- **控制台与 RPC**：`/auth/csrf` + Cookie 登录成功且识别 `instanceAdmin`；`GetSession`、`ListWorkspaces`（默认空间 `main` ACTIVE）、`ListNodes`（集群级 `cluster-default` 四项能力 build/runtime/ingress/metrics 全绿）、`ListClusterMachines`（上报 `vm-16-4-ubuntu` 2000 mCPU / 3724 MiB / Ready+Schedulable）、`ListRegistries`（内置仓库 ACTIVE 且 `verifiedAt` 已置、`VerifyRegistry` 含产物读取引用回验 `readVerified=true`）、`GetExecutionPolicy`（revision 1，默认额度与上限已保存）全部通过。
- **端到端源码交付闭环**：CLI（临时 PAT，用后撤销）创建应用 → 上传 nginx-unprivileged 源码 → 容器化 rootless BuildKit 构建推入内置 S3 后端 `registry:2` → 控制面独立回验 digest 通过 → 自动发布到 `*.122.51.59.201.sslip.io` 公网 HTTPS 返回 200 且内容精确匹配 → 运行日志分块上报与 Kubelet CPU/内存真实采样可读 → `deploy stop`（携带 expected 三元组）后 `observed_state=STOPPED`、公网返回 503。
- **CLI 与远程 `/mcp`**：`yumme` CLI 全链可用；`/.well-known/oauth-protected-resource/mcp` 返回 200；未认证 `POST /mcp` 返回 401 且 `WWW-Authenticate` 指向 resource_metadata；Bearer PAT 下 `initialize`（serverInfo yumme）、`tools/list`、`tools/call workspace_list`（返回默认空间 `main`）成功；撤销 PAT 后同一请求立即 401；实机 `yumme-server` 与 `yumme-worker` 均为正式 `v0.1.0-rc.2` 镜像（`ac5d2ba`）。
- **本轮实机发现并修复（已全部回库，最小范围）**：① cn 区域镜像加速按真实层吞吐优化：`install.sh`/`join.sh` 自动探测腾讯云内网免鉴权源（`mirror.ccs.tencentyun.com`，实测 36 MB/s）并回退 `docker.m.daocloud.io` / `docker.1ms.run`，GHCR 改为 `ghcr.dockerproxy.net`（实测 1.8 MB/s）优先并回退 `ghcr.nju.edu.cn` / `ghcr.m.daocloud.io`，全部基础镜像使用规范名走 containerd `registries.yaml` 多源故障转移；② k3s 就绪后通过 `k3s crictl pull` 并行预拉取前置镜像与 `local-path-config` 辅助镜像（`rancher/mirrored-library-busybox`），同时将 `yumme-worker` 独立后台异步预拉与数据面/控制面启动重叠，并输出分阶段耗时；③ `yumme-rustfs-init` 容器内先等待 `/health` 就绪再建桶（消除首次退出触发 Kubernetes Job 2 分钟退避），`bootstrap-cluster` 增加短重试消除 `kube-proxy` NodePort 1-2 秒同步竞态，`k3s-install.sh` 输出重定向至 stderr 确保 `--json` stdout 严格纯 JSON；④ CA 生成显式 `-addext keyUsage=keyCertSign,cRLSign`；⑤ `yumme-ca-bundle` 改 `replace --force` 避开 256 KiB 注解上限；⑥ 新增 `yumme-server admin htpasswd --username ... --password-stdin`，`yumme-registry` init 容器直接复用 `yumme-server` 镜像，省去额外 `httpd` 拉取；⑦ registry readiness 改用免认证 `/debug/health`，并设 `REGISTRY_STORAGE_REDIRECT_DISABLE=true` 由 registry 自代理 S3 blobs；⑧ `yumme-rustfs-init` 与 `yumme-server-bootstrap` Job 在 apply 前删除重建保证幂等；⑨ `yumme-server` 用 root init 容器拷贝 CA 私钥到有界 `emptyDir`（1Mi）并 chown 10001，`admin-addr` 渲染为 `0.0.0.0:8082`，Traefik 恒写入 `HelmChartConfig` 绑定 `hostPort: 80/443`；⑩ 业务代码两处：`workerexec/hostbuild.go` 清理固定契约目录改为「只清空内容保留目录」并容忍挂载点 chmod EPERM，`workergateway` 放宽集群级 worker（UID 为 `kube-system` 命名空间 UID）的机器清单上报校验（拒绝空未截断上报，不硬编码 `worker_id`）。数据库迁移基线已重置为 `01_init.sql`（版本号 1 对应 `v0.1.0`）。
- **免 `git clone` 单行安装 + 真实公网域名 `--acme-email` 自动 HTTPS 与浏览器实机验收（2026-12-12，tencent-sh）**：清空主机后在空 `/tmp` 目录直接执行公开单行命令 `curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/sunshanpeng/yumme/main/scripts/install.sh | sudo bash -s -- --console-domain yumme.apeng.tech --app-domain apps.apeng.tech --acme-email <email> --version v0.1.0-rc.2 --region cn --profile auto --non-interactive --json`（注：仓库现已迁至 `yumme-dev/yumme`，默认工作空间已改为 `default`）（总耗时 231s，含自动拉取 `v0.1.0-rc.2` 归档包；`v0.1.0` 起将携带 `30-rustfs.yaml` 就绪等待优化与 15KB 清单包，冷装约 85s）。Traefik 在 14 秒内完成 HTTP-01 验证并自动签发 Let's Encrypt 正式公网证书（`CN=yumme.apeng.tech`，Issuer `Let's Encrypt / YR2`，90 天有效期，`/data/acme.json` 持久化在 `kube-system/traefik` 64Mi PVC，`yumme-system` 仍保持 2 个 PVC）；通过 `yumme` CLI 在默认工作空间 `main` 部署 `acme-demo` 后，集群级 worker 自动为应用 Ingress 注入 `traefik.ingress.kubernetes.io/router.tls.certresolver=letsencrypt`，Traefik 自动为 `acme-demo-rcp4a7.apps.apeng.tech` 签发独立 Let's Encrypt 正式证书，OS 系统信任链直接访问返回 HTTP/2 200；无头 Playwright Chromium（严格 TLS，未启用 `ignoreHTTPSErrors`）走查 `https://yumme.apeng.tech` 登录与工作空间页及 `https://acme-demo-rcp4a7.apps.apeng.tech/` 均 200、零控制台错误、零横向溢出。
- **限制与待办**：第二台机器 `join.sh` 跨节点扩容与多节点指标抓取待复测；非腾讯云等无内网镜像环境的国内主机仍受公网镜像源吞吐波动影响，可通过 `--registry-mirror` 覆盖为自有云镜像加速地址。

### 7.4 v0.2.0-rc.3 / rc.5 全链路实机验收（2026-12-13 至 2026-12-14，tencent-sh）

- **`v0.2.0-rc.3` 统一应用与心跳验收（2026-12-13）**：在 `tencent-sh` 实机验证统一应用三种交付模式（源码 / 直接镜像 / 模板目录）、内置模板部署与连接信息按需解密审计、运行观察心跳保持 `RUNNING` 以及无状态 worker 重启后事件序号自愈。
- **`v0.2.0-rc.5` 干净重建与全链路验收（2026-12-14）**：清空旧 k3s 与 `prod-main` 残留（保留宿主机 `docker.service` 与 `derper` 容器），通过免 `git clone` 单行命令从 `yumme-dev/yumme` 冷装 `v0.2.0-rc.5`（`--region cn --profile auto --acme-email <email> --non-interactive --json`），全流程耗时 **73 秒**（`k3s` 18s、8 镜像预拉 22s、数据面 19s、控制面 7s、引导 1s、worker 3s），`yumme-system` 保持 2 个 PVC、默认工作空间为 `default`；Let's Encrypt 正式证书自动签发，严格 TLS 下核验 `script-src 'self'` CSP、`yumme_csrf` 7 天 `Max-Age=604800` 与 `X-Yumme-Error: csrf_invalid` 响应头；无头 Playwright 验证官网对齐默认深色主题、亮色切换、本地打包 `.woff2` 字体零外链、四档响应式（`375/768/1024/1440`）零溢出，以及清除 `yumme_csrf` 后原位刷新静默自愈；使用 `yumme deploy --image nginxinc/nginx-unprivileged:alpine`（纯环境变量，无目录绑定）实机部署至 `prod-default`（27 秒 `SUCCEEDED`）并自动签发 Let's Encrypt 证书返回严格 HTTPS 200，验收后彻底删除测试应用并撤销全部临时 PAT。

### 7.5 剩余待验收与限制

- 已在真实环境验证：PostgreSQL/Redis 集成测试全绿；真实控制面浏览器 6 组 Playwright e2e（登录/OAuth 全协议/上传/成员权限/管理页/部署观测）；worker mTLS 登记与证书校验真实链路；`make smoke`；Linux/AMD64 实机上的 Dockerfile 与 Railpack 构建推拉、RustFS 对象存储、Traefik/Nginx 反代频控、公网 HTTPS 与自定义域名预置 TLS、运行日志、Kubelet 监控、回滚预检、停启保卷、确认删卷与名称释放、最小 RBAC、CNI 跨空间隔离、三位置灾备恢复，以及严格证书链下的 `yumme` CLI 与远程 `/mcp`。示例应用见 [部署示例](../examples/README.md)。
- 发版前仍需验收：目标第三方远程 MCP 客户端（如 Cursor / Claude Code）的 OAuth 登录与实际应用操作、真实外部 OIDC 身份提供方登录、第二台机器 `scripts/join.sh` 跨节点调度及多节点指标抓取实机验证、HAProxy/云负载均衡反代链路、RustFS 生命周期规则到期后的实际清理与多节点/纠删码部署，以及控制台读屏和 WCAG AA。已有协议及浏览器自动化证据见 [技术验证清单](technical.md#8-测试与实机验收)。
- Railpack Pod 模式目前通过日志查看规划阶段，任务失败对外仍使用通用构建失败码。
- 第一期不含：多副本、跨节点自动迁移、多容器编排、模板应用（含托管数据库）的定时备份与公网暴露、Git PR 预览环境、复杂告警/APM/Trace、计费、跨实例自动迁移。
- rootless BuildKit 不构成对任意陌生租户代码的强隔离承诺；节点权限最小 RBAC 与 NetworkPolicy 是否生效仍取决于安装侧 CNI 与集群配置。
- 已知权衡：e2e 连续全量运行需管理登录频控窗口。
