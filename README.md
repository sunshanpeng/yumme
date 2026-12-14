# Yumme 应用平台

Yumme 是一个把源码构建成镜像并部署到 k3s 运行的应用平台：React 控制台与公共 API 由
控制面进程提供，构建与部署执行由 worker 承担，构建 Pod 内的一次性 runner 进程调用
BuildKit 完成镜像构建。控制面、执行宿主机和用户客户端各有独立的分发二进制。

## 架构

```mermaid
flowchart LR
    UI["React 控制台"] -->|"ConnectRPC /api"| CP["控制面<br/>bin/yumme-server serve"]
    CP --> PG[("PostgreSQL<br/>业务事实源")]
    CP --> Redis[("Redis<br/>会话与在线状态")]
    CP --> OBJ[("RustFS<br/>源码归档（S3）")]
    CP -->|"mTLS 双向流"| W["worker<br/>bin/yumme-worker run"]
    W --> K3S["k3s 集群"]
    K3S --> BP["构建 Pod<br/>BuildKit runner"]
    K3S --> RT["应用运行时 Deployment"]
```

- **控制面**：`yumme-server` 嵌入 Web 控制台并提供 Connect API、远程 MCP、登录与授权、调度与审计。
- **worker**：以注册身份经 mTLS 长连接接入控制面，负责构建 Job、部署与运行时观察、
  节点指标采集；事件经 journal 保证不丢、重投幂等。
- **CLI**：`yumme` 是按需启动的用户客户端，通过公开 API 操作应用、构建和部署。
- **构建 runner**：`cmd/build-runner` 只由构建 Pod 启动，不是常驻服务。

## 前置条件

- Go 1.26 或更高版本；`go.mod` 指定了 `toolchain go1.27.3`，默认的 `GOTOOLCHAIN=auto` 会自动下载并使用该版本；
- Node.js 22.13+、24 或 26+（推荐 24 LTS）、pnpm 10；
- Docker Compose；
- 仅在重新生成协议代码时需要 `protoc`。

## 首次准备

```bash
pnpm --dir web install --frozen-lockfile
docker compose up -d
make build
```

`make build` 构建全部三个二进制。只安装某一端时，可以单独构建对应产物。

| 构建目标 | 产物 | 构建要求 |
|---|---|---|
| `make build-server` | `bin/yumme-server` | Go + Node.js + pnpm |
| `make build-cli` | `bin/yumme` | Go |
| `make build-worker` | `bin/yumme-worker` | Go |

从 macOS 为 Linux/AMD64 的执行宿主机构建时，执行 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 make build-worker`。
分发时按同一 Git 版本构建各端，并选择与安装机器匹配的平台和架构。

compose 使用 PostgreSQL 18、Redis 8 和 RustFS 1.0（S3 兼容对象存储，保存源码归档），并会一次性创建开发用的桶 `yumme-source` 与集成测试用的桶 `yumme-test`。PostgreSQL 18 镜像的数据目录与 17 不兼容，如果本机还留着旧版本创建的容器，先执行 `docker compose down -v` 删除旧容器和数据，再重新启动。

## 快速开始（单机开发）

一键启动，只需要 Docker Compose、Go 和 openssl：

```bash
make dev   # 等同 scripts/dev.sh
```

脚本依次做这些事：

1. 启动 PostgreSQL、Redis、RustFS，并创建开发桶。
2. 首次运行生成四把独立密钥，连同本机开发配置写入 `var/dev/config.yaml`（权限 0600，`var/` 已被 git 忽略）。
3. 在专用库 `yumme_dev` 里迁移并创建管理员 `admin`。密码随机生成，每次启动都会打印，也保存在 `var/dev/admin.env`。专用库与 compose 的默认库 `demo` 互不影响。
4. 构建 `var/dev/yumme-server` 并在前台启动，打开 <http://127.0.0.1:8080> 登录，`Ctrl-C` 停止。

迁移基线 `migrations/*.sql` 在开发期会原地修改。内容与上次初始化时不同，下次启动会自动丢弃并重建 `yumme_dev`，同时重新创建管理员。`scripts/dev.sh reset` 手动丢弃专用库和 `var/dev` 下的状态，`scripts/dev.sh prepare` 只准备环境、不启动控制面。VS Code 的“Go: Control”调试配置会在启动前自动运行 `prepare`。

下面是脚本背后的手动步骤，需要自定义部署时参考：

```bash
# 三把独立密钥（Base64 32 字节），master-key 必须随数据库一同备份
openssl rand -base64 32   # SESSION_KEY
openssl rand -base64 32   # CSRF_KEY
openssl rand -base64 32   # MASTER_KEY
docker compose up -d      # PostgreSQL、Redis、RustFS，并创建开发桶

./bin/yumme-server migrate
./bin/yumme-server admin init --username admin
SESSION_KEY=... CSRF_KEY=... MASTER_KEY=... \
OBJECT_STORE_ENDPOINT=http://127.0.0.1:9000 OBJECT_STORE_BUCKET=yumme-source \
OBJECT_STORE_ACCESS_KEY=yumme-demo OBJECT_STORE_SECRET_KEY=yumme-demo-secret \
  ./bin/yumme-server serve --allow-local-http
```

上面的对象存储凭据是 compose 里的本机演示值。生产必须使用独立的随机凭据和 HTTPS 端点（见 `docs/operations.md`）。

打开 <http://127.0.0.1:8080>，用 `admin init` 创建的账号登录。`--allow-local-http`
只允许回环地址明文访问，生产部署必须 HTTPS（见 `docs/operations.md`）。

## 生产自部署（单机 2 核 4G 一键安装与多机扩容）

Yumme 采用**先装 k3s、全组件容器化部署**，且**一个 k3s 集群只需运行一个集群级 `yumme-worker`**（后续扩容无需重复装 worker）：

| 主机数量 | 部署方式 | 核心特性 |
| --- | --- | --- |
| **1 台主机**（最低 **2C4G**，推荐 4C8G+） | 免 `git clone` 单行 `curl \| sudo bash`（或仓库内 `scripts/install.sh`） | 自动装 k3s 并远程拉取对应版本清单，在 `yumme-system` 中容器化部署 PG、Redis、RustFS、内置轻量私有仓库（默认开启，可 `--external-registry` 关闭）、无状态 rootless BuildKit、`yumme-server` 与 1 个集群级 `yumme-worker` |
| **2 台及以上**（同集群扩容） | 新机器直接粘贴主节点输出的 `curl \| sudo bash` join 命令（或原生 `k3s agent`） | 自动同步国内外镜像加速与私有仓库信任；加入后由 `kube-scheduler` 自动调度并纳入全集群指标采集 |

免 `git clone` 单行一键安装示例（支持 `--region cn|global|auto` 区分国内外网络，支持 `--non-interactive --dry-run --json` 便于 AI Agent 直接执行，可选 `--data-dir` 指定数据盘存储路径，默认 `/var/lib/rancher/k3s`；AI Agent 替用户执行前应先确认 `--data-dir` 与 `--acme-email` 两项可选配置，见 [AI Agent 执行安装前确认清单](deploy/all-in-one/README.md#ai-agent-执行安装前确认清单)）：

```bash
# 国内主机单行一键安装（免 git clone；传入 --acme-email 开启 Let's Encrypt 自动 HTTPS）
curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/yumme-dev/yumme/main/scripts/install.sh | sudo bash -s -- \
  --console-domain control.example.com \
  --app-domain apps.example.com \
  --acme-email ops@example.com \
  --region cn --profile auto --setup-swap \
  --non-interactive --json

# 国外主机单行一键安装（直连 GitHub；可追加 --version <版本标签> 固定版本，如 v0.2.0-rc.5）
curl -fsSL https://raw.githubusercontent.com/yumme-dev/yumme/main/scripts/install.sh | sudo bash -s -- \
  --console-domain control.example.com \
  --app-domain apps.example.com \
  --acme-email ops@example.com \
  --region global --profile auto --setup-swap \
  --non-interactive --json

# 后续节点加入同一集群（第一台安装完成后会直接输出免 git clone 的完整单行命令）
curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/yumme-dev/yumme/main/scripts/join.sh | sudo bash -s -- \
  --server-url https://<主节点内网IP>:6443 \
  --token <k3s-node-token> \
  --region cn --non-interactive --json
```

完整拓扑、2C4G 内存预算与参数说明见 [All-in-One 部署指南](deploy/all-in-one/README.md) 与 [运维手册](docs/operations.md#0-部署拓扑与一键安装一眼看懂)。

## 控制面与 worker 分离（手动部署参考）

控制面启用 worker 登记（生成 CA 与服务端证书）：

```bash
./bin/yumme-server serve --worker-ca-cert var/worker-ca.crt --worker-ca-key var/worker-ca.key \
  --worker-cert var/worker.crt --worker-key var/worker.key --worker-addr :8443
```

worker 所在节点先登记身份再运行执行内核。使用自建 CA 时，将控制面 worker HTTPS 证书的签发 CA 证书复制到执行宿主机。

```bash
./bin/yumme-worker register --server https://control.example.com:8443 --token '一次性注册码' \
  --state-dir /var/lib/yumme-worker --server-ca-file /etc/yumme/control-server-ca.crt
# 集群级模式（推荐）：一个 k3s 集群只运行 1 个 worker，不传 --node-name，
# 自动以 kube-system 命名空间 UID 为集群身份并读取 In-Cluster 凭据
./bin/yumme-worker run --state-dir /var/lib/yumme-worker

# 单节点兼容模式（显式绑定单台节点时才需全部显式传入）
./bin/yumme-worker run --state-dir /var/lib/yumme-worker \
  --kube-apiserver https://10.0.0.5:6443 --kube-ca-file ca.crt --kube-token-file token \
  --node-name node-1
```

worker 主动建立长连接，部署在客户网络时通常只需允许它访问控制面的 worker HTTPS 端口。

## CLI 与 MCP

```bash
./bin/yumme auth login --server https://control.example.com
./bin/yumme workspace list
./bin/yumme use <空间名>/<应用名>
./bin/yumme deploy --dry-run
./bin/yumme deploy
```

`auth login` 使用浏览器 OAuth。使用个人访问令牌时，通过 `yumme auth token --server https://control.example.com --token-stdin` 从标准输入保存 PAT。
`yumme use` 绑定当前目录。确认应用运行配置后，`yumme deploy` 上传源码、构建并等待发布结果；CI 场景下亦可执行 `yumme deploy --image <镜像引用> [--registry <id>]` 直接部署外部镜像（如 GHCR），详见 [GitHub CI/CD 接入指南](docs/github-ci-cd.md)。Agent 也可通过控制面的远程 Streamable HTTP MCP 接入。认证和代理配置见[运维手册](docs/operations.md#身份接入)。

## 常用配置

控制面配置与 worker 的全局日志、遥测选项遵循 **显式命令行参数 > 配置文件 > 环境变量 > 内置默认值** 的优先级。
配置文件用 `--config`（或 `-c`）指定，未指定时查找工作目录下的 `config.yaml`、`config.yml`，再查找 `/etc/yumme/config.yaml`。
键名与 flag 一致，示例见 [config.example.yaml](config.example.yaml)。

| 参数（环境变量为对应大写下划线形式） | 默认值 | 用途 |
|---|---|---|
| `--database-url` / `DATABASE_URL` | `postgres://demo:demo@localhost:5432/demo?sslmode=disable` | PostgreSQL |
| `--redis-addr` / `REDIS_ADDR` | `localhost:6379` | Redis；支持 `redis://` / `rediss://` URL |
| `--public-addr` / `PUBLIC_ADDR` | `127.0.0.1:8080` | 页面、ConnectRPC API 与 /transfer 大文件传输 |
| `--admin-addr` / `ADMIN_ADDR` | `127.0.0.1:8082` | 管理监听：/healthz 与 /metrics，只绑回环，公网不可达 |
| `--session-key` / `--csrf-key` / `--master-key` | 无（必填） | 三把独立 Base64 32 字节密钥 |
| `--object-store-endpoint` / `--object-store-bucket` | 无（必填） | S3 兼容对象存储（默认 RustFS）的 API 根地址与桶，保存源码归档；桶必须预先创建，端点必须 HTTPS |
| `--object-store-access-key` / `--object-store-secret-key` | 无（必填） | 对象存储凭据，推荐用环境变量 `OBJECT_STORE_ACCESS_KEY` / `OBJECT_STORE_SECRET_KEY` |
| `--object-store-region` / `OBJECT_STORE_REGION` | `us-east-1` | 签名区域，RustFS 不校验 |
| `--public-base-url` | 无 | 明确的公开站点根 URL，不从请求头推断 |
| `--behind-tls-proxy` / `BEHIND_TLS_PROXY` | `false` | 公网入口由可信反向代理终止 HTTPS 时必须开启（豁免 CSRF 的 TLS 检查；Cookie Secure、Host 与 Origin 校验不变） |
| `--trusted-proxy-cidrs` / `TRUSTED_PROXY_CIDRS` | 空 | 可信反向代理网段，命中时频控按 `X-Forwarded-For` 右起第一个不可信地址计数 |
| `--otel-endpoint` / `OTEL_EXPORTER_OTLP_ENDPOINT` | 空 | OTLP push 端点（trace/metric/log），留空关闭；serve 另有 `--metrics-pull`（管理端口） 暴露 `/metrics` |
| `--victoria-logs-url` / `--victoria-metrics-url` | 空 | 可选观测外迁：构建/运行日志写 VictoriaLogs、指标采样写 VictoriaMetrics（环境变量 `VICTORIA_LOGS_URL` / `VICTORIA_METRICS_URL`）；留空用进程内内存存储（重启即失） |
| `--disable-system-status` / `DISABLE_SYSTEM_STATUS` | `false` | 关闭「全局管理 → 系统状态」入口与接口（托管控制面形态使用） |
| `--log-level` / `LOG_LEVEL` | `info` | 日志级别 debug/info/warn/error |
| `--worker-ca-cert` / `--worker-ca-key` | 空 | worker 签发 CA，留空禁用登记 |
| `--worker-cert` / `--worker-key` / `--worker-addr` | `127.0.0.1:8443` | worker HTTPS 监听器 |

`yumme-worker run` 推荐集群级模式（每个 k3s 集群 1 个 worker）：省略 `--node-name`，自动以
`kube-system` 命名空间 UID 为集群身份并读取 In-Cluster 凭据；`--build-namespace` 与
`--runtime-namespace` 有默认值（`yumme-build` / `yumme-runtime`），仅作单节点兼容回退。
单节点兼容模式下需显式传入 `--state-dir`、`--kube-apiserver`、`--kube-ca-file`、
`--kube-token-file`、`--node-name`（可选传 `--build-namespace` / `--runtime-namespace` 覆盖默认值）。

## 开发命令

```bash
make test              # Go race 测试 + React 组件测试
make integration-test  # 使用 compose 起的 PostgreSQL/Redis/RustFS 的真实存储集成测试
make build             # 构建三个分发二进制
make check-binary-deps # 检查三个入口的依赖边界
make web-build         # 仅构建前端并同步到 Go 嵌入目录
make generate          # 重新生成 Go/TypeScript 协议代码
make smoke             # 产品冒烟：迁移/管理员/登录/建空间/OAuth 元数据最小真实链路
make dev               # 本机一键启动：依赖、专用开发库、管理员与控制面
```

`make generate` 默认使用系统 `protoc`；本仓库当前也会识别 `work/protoc/bin/protoc`。生成器由 Go tool 依赖和前端 `protoc-gen-es` 提供。

## 数据检查

```bash
docker compose exec postgres psql -U demo -d demo -c '\dt'
docker compose exec redis redis-cli --scan --pattern 'session:*'
```

## 文档

- [产品文档](docs/product.md)涵盖交付方式、权限、源码构建、发布和运行维护。
- [技术文档](docs/technical.md)涵盖进程、接口、数据、执行和验收，链接至架构图与运维手册。
- [GitHub CI/CD 接入指南](docs/github-ci-cd.md)涵盖 GitHub Actions → GHCR → `yumme deploy --image` 与 GitHub Webhook 两种自动部署路径及 AI Agent 接入清单。
- 项目约定：[AGENTS.md](AGENTS.md)

## 许可证

本项目采用 **Apache License, Version 2.0（`Apache-2.0`）**，详见 [LICENSE](LICENSE)：可自由使用、修改和分发，包括个人与企业内部部署、学习研究及商业用途，惟须遵守许可证中的版权声明与专利授权条款。
