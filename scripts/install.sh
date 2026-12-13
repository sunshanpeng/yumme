#!/usr/bin/env bash
# Yumme 单机 All-in-One 一键安装脚本（先装 k3s，全组件容器化部署）。
#
# 特性：
#   - 最低支持 2 核 4G（--profile auto 自动启用 2c4g 轻量调优与 Swap 建议/配置）；
#   - 一个集群只运行一个集群级 yumme-worker，后续加机器仅需 scripts/join.sh（或原生 k3s agent）；
#   - 默认内置轻量私有镜像仓库（registry:2），可通过 --external-registry 关闭；
#   - 原生区分国内与国外网络环境（--region cn|global|auto）；
#   - 对 AI Agent 友好：支持 --non-interactive、--dry-run、--json（stdout 仅输出 JSON，日志走 stderr）。

set -euo pipefail

# 支持本地仓库执行与 `curl -fsSL ... | sudo bash -s -- ...` 免 git clone 远程管道执行
SCRIPT_PATH="${BASH_SOURCE[0]:-}"
SCRIPT_DIR=""
REPO_ROOT=""
if [[ -n "${SCRIPT_PATH}" && -f "${SCRIPT_PATH}" ]]; then
  SCRIPT_DIR="$(cd "$(dirname "${SCRIPT_PATH}")" && pwd)"
  REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
fi
ALL_IN_ONE_DIR="${YUMME_ALL_IN_ONE_DIR:-}"
if [[ -z "${ALL_IN_ONE_DIR}" && -n "${REPO_ROOT}" && -d "${REPO_ROOT}/deploy/all-in-one/manifests" ]]; then
  ALL_IN_ONE_DIR="${REPO_ROOT}/deploy/all-in-one"
fi
TEMP_BUNDLE_DIR=""

# 默认参数（均支持同名环境变量覆盖）
CONSOLE_DOMAIN="${YUMME_CONSOLE_DOMAIN:-}"
APP_DOMAIN="${YUMME_APP_DOMAIN:-}"
REGION="${YUMME_REGION:-auto}"
PROFILE="${YUMME_PROFILE:-auto}"
ADMIN_USERNAME="${YUMME_ADMIN_USERNAME:-admin}"
ENABLE_INTERNAL_REGISTRY="${YUMME_INTERNAL_REGISTRY:-true}"
REGISTRY_NODE_PORT="${YUMME_REGISTRY_NODE_PORT:-30500}"
NODE_IP="${YUMME_NODE_IP:-}"
SETUP_SWAP="${YUMME_SETUP_SWAP:-false}"
SWAP_SIZE_MB="${YUMME_SWAP_SIZE_MB:-2048}"
DATA_DIR="${YUMME_DATA_DIR:-}"
TLS_CERT_FILE="${YUMME_TLS_CERT_FILE:-}"
TLS_KEY_FILE="${YUMME_TLS_KEY_FILE:-}"
ACME_EMAIL="${YUMME_ACME_EMAIL:-}"
ACME_STAGING="${YUMME_ACME_STAGING:-false}"
IMAGE_REGISTRY="${YUMME_IMAGE_REGISTRY:-}"
REGISTRY_MIRROR="${YUMME_REGISTRY_MIRROR:-}"
YUMME_VERSION="${YUMME_VERSION:-latest}"
GITHUB_REPO="${YUMME_GITHUB_REPO:-sunshanpeng/yumme}"
BUNDLE_URL="${YUMME_BUNDLE_URL:-}"
RAILPACK_FRONTEND_IMAGE="${YUMME_RAILPACK_FRONTEND_IMAGE:-ghcr.io/railwayapp/railpack-frontend:v0.43.0@sha256:39cd5231c0a33c8809eb0ec0b72d60de890125e5016531701f2eb8866722ee94}"
NON_INTERACTIVE=false
DRY_RUN=false
JSON_OUTPUT=false
FORCE=false

CURRENT_STAGE="init"
EXIT_REPORTED=false
INSTALL_START_TS="$(date +%s)"
STAGE_K3S_S=0
STAGE_PREPULL_S=0
STAGE_INFRA_S=0
STAGE_CONTROLPLANE_S=0
STAGE_BOOTSTRAP_S=0
STAGE_WORKER_S=0

usage() {
  cat >&2 <<'EOF'
用法：
  # 方式 1（免 git clone 单行远程安装，国内示例）：
  curl -fsSL https://gh-proxy.com/https://raw.githubusercontent.com/sunshanpeng/yumme/main/scripts/install.sh | sudo bash -s -- \
    --console-domain <控制台域名> --app-domain <应用根域名> --region cn [选项]

  # 方式 2（国外或本地仓库执行）：
  sudo bash scripts/install.sh --console-domain <控制台域名> --app-domain <应用根域名> [选项]

必填参数：
  --console-domain <domain>     控制台访问域名（例如 control.example.com）
  --app-domain <domain>         应用默认根域名，需与控制台分属不同可注册域或独立后缀（例如 apps.example.com）

常用选项：
  --region <auto|cn|global>     网络区域：国内(cn)、国外(global)或自动探测(auto，默认)
  --profile <auto|2c4g|standard>资源档位：自动按内存检测(auto，默认)、2核4G轻量档(2c4g)或标准档(standard)
  --node-ip <ip>                显式指定本机内网 IP（用于 k3s tls-san 与集群内访问，缺省自动检测）
  --admin-username <name>       初始全局管理员用户名（默认 admin）
  --external-registry           关闭内置私有镜像仓库（改用外部仓库，2C4G 更省内存与磁盘）
  --registry-node-port <port>   内置私有仓库 NodePort（默认 30500）
  --setup-swap                  2C4G 主机未配置 Swap 时自动创建 /swapfile（默认 2048 MiB）
  --swap-size-mb <mb>           自动创建的 Swap 大小（MiB，默认 2048）
  --data-dir <path>             数据存储根目录（默认 /var/lib/rancher/k3s；自定义如 /data/yumme 时 k3s 运行态与镜像落 <path>/k3s，全部持久卷 PVC 落 <path>/storage）
  --acme-email <email>          启用 Traefik Let's Encrypt 自动 HTTPS（控制台与所有应用域名自动签发公网证书，需 80/443 公网可达且域名已解析）
  --acme-staging                配合 --acme-email 使用 Let's Encrypt Staging 测试环境（防止反复测试触发限流）
  --tls-cert-file <path>        可选控制台公网 TLS 证书 PEM 路径（与 --acme-email 互斥；均不传则生成自签证书）
  --tls-key-file <path>         可选控制台公网 TLS 私钥 PEM 路径
  --version <tag>               Yumme 容器镜像标签（默认 latest）
  --repo <owner/repo>           远程拉取部署清单时的 GitHub 仓库（默认 sunshanpeng/yumme）
  --bundle-url <url>            显式指定远程部署清单压缩包（yumme-deploy-*.tar.gz）下载地址
  --image-registry <prefix>     覆盖 Yumme 镜像前缀（如 registry.cn-hangzhou.aliyuncs.com/your-ns）
  --registry-mirror <url>       覆盖国内 Docker Hub 镜像加速地址（逗号分隔可填多个）
  --non-interactive             非交互模式（AI Agent 推荐）
  --dry-run                     仅执行环境与资源预检，不改动系统
  --json                        在 stdout 输出严格 JSON 结果（日志全部输出到 stderr）
  --force                       忽略最低资源/端口软告警继续执行
  -h, --help                    显示帮助

退出码约定：
  0  成功 / dry-run 预检通过
  2  参数无效或缺失
  10 权限不足或系统/架构不支持
  11 宿主机硬件资源不足或关键端口冲突
  12 网络连通性或镜像源检查失败
  20 k3s 安装或集群就绪失败
  30 Yumme 组件部署或初始化校验失败
EOF
}

log() {
  printf '[yumme-install][%s] %s\n' "${CURRENT_STAGE}" "$*" >&2
}

json_escape() {
  local s="${1:-}"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  s="${s//$'\n'/\\n}"
  s="${s//$'\r'/\\r}"
  s="${s//$'\t'/\\t}"
  printf '%s' "${s}"
}

emit_error() {
  local code="$1"
  local message="$2"
  local hint="${3:-}"
  EXIT_REPORTED=true
  if [[ "${JSON_OUTPUT}" == "true" ]]; then
    printf '{"ok":false,"code":%d,"stage":"%s","message":"%s","hint":"%s"}\n' \
      "${code}" "$(json_escape "${CURRENT_STAGE}")" "$(json_escape "${message}")" "$(json_escape "${hint}")"
  else
    printf '[yumme-install][ERROR][code=%d][stage=%s] %s\n' "${code}" "${CURRENT_STAGE}" "${message}" >&2
    if [[ -n "${hint}" ]]; then
      printf '[yumme-install][HINT] %s\n' "${hint}" >&2
    fi
  fi
  exit "${code}"
}

on_exit() {
  local status=$?
  if [[ -n "${TEMP_BUNDLE_DIR}" && -d "${TEMP_BUNDLE_DIR}" ]]; then
    rm -rf "${TEMP_BUNDLE_DIR}" 2>/dev/null || true
  fi
  if [[ "${status}" -ne 0 && "${EXIT_REPORTED}" != "true" ]]; then
    if [[ "${JSON_OUTPUT}" == "true" ]]; then
      printf '{"ok":false,"code":%d,"stage":"%s","message":"安装过程中发生未预期错误，请查看 stderr 日志","hint":"重新运行脚本（支持幂等）或使用 --dry-run 排查"}\n' \
        "${status}" "$(json_escape "${CURRENT_STAGE}")"
    fi
  fi
}
trap on_exit EXIT

# ---------- 数据存储路径（--data-dir / 环境变量 YUMME_DATA_DIR，默认 /var/lib/rancher/k3s） ----------
_normalized_data_dir=""

# 校验并归一化数据目录：去除末尾多余 /（结果为空则回退 /）；必须是绝对路径、
# 不能等于根目录 /、不能含空白字符、不能含 .. 路径段。合法时把归一化结果写入
# 全局 _normalized_data_dir 并返回 0；非法返回 1（是否报错退出由调用方决定）。
validate_data_dir() {
  local p="${1:-}"
  local dotdot_re='(^|/)\.\.(/|$)'
  while [[ "${p}" == */ ]]; do
    p="${p%/}"
  done
  if [[ -z "${p}" ]]; then
    p="/"
  fi
  if [[ "${p}" != /* ]]; then return 1; fi
  if [[ "${p}" == "/" ]]; then return 1; fi
  if [[ "${p}" =~ [[:space:]] ]]; then return 1; fi
  if [[ "${p}" =~ ${dotdot_re} ]]; then return 1; fi
  _normalized_data_dir="${p}"
  return 0
}

# 依据 DATA_DIR 解析生效路径：
#   默认或传入 /var/lib/rancher/k3s：k3s 运行态与 PVC 均在默认位置；
#   自定义 <P>（已去除末尾 /）：k3s 运行态与容器镜像落 <P>/k3s，全部持久卷 PVC
#   落 <P>/storage（与 k3s 目录分离，k3s-uninstall.sh 清理 <P>/k3s 时不会误删业务数据）。
resolve_data_dirs() {
  local p="${1:-}"
  while [[ "${p}" == */ ]]; do
    p="${p%/}"
  done
  if [[ -z "${p}" || "${p}" == "/var/lib/rancher/k3s" ]]; then
    RESOLVED_DATA_DIR="/var/lib/rancher/k3s"
    K3S_DATA_DIR="/var/lib/rancher/k3s"
    STORAGE_PATH="/var/lib/rancher/k3s/storage"
  else
    RESOLVED_DATA_DIR="${p}"
    K3S_DATA_DIR="${p}/k3s"
    STORAGE_PATH="${p}/storage"
  fi
}

# 读取 /etc/yumme/install.env 中的单行单引号键值（幂等重跑复用数据存储路径）
read_install_env_key() {
  local key="$1"
  sed -n "s/^${key}='\(.*\)'$/\1/p" /etc/yumme/install.env 2>/dev/null | head -n 1
}

# 解析参数
while [[ $# -gt 0 ]]; do
  case "$1" in
    --console-domain) CONSOLE_DOMAIN="${2:-}"; shift 2 ;;
    --app-domain) APP_DOMAIN="${2:-}"; shift 2 ;;
    --region) REGION="${2:-}"; shift 2 ;;
    --profile) PROFILE="${2:-}"; shift 2 ;;
    --node-ip) NODE_IP="${2:-}"; shift 2 ;;
    --admin-username) ADMIN_USERNAME="${2:-}"; shift 2 ;;
    --external-registry) ENABLE_INTERNAL_REGISTRY=false; shift ;;
    --registry-node-port) REGISTRY_NODE_PORT="${2:-}"; shift 2 ;;
    --setup-swap) SETUP_SWAP=true; shift ;;
    --swap-size-mb) SWAP_SIZE_MB="${2:-}"; shift 2 ;;
    --data-dir) DATA_DIR="${2:-}"; shift 2 ;;
    --acme-email) ACME_EMAIL="${2:-}"; shift 2 ;;
    --acme-staging) ACME_STAGING=true; shift ;;
    --tls-cert-file) TLS_CERT_FILE="${2:-}"; shift 2 ;;
    --tls-key-file) TLS_KEY_FILE="${2:-}"; shift 2 ;;
    --version) YUMME_VERSION="${2:-}"; shift 2 ;;
    --repo) GITHUB_REPO="${2:-}"; shift 2 ;;
    --bundle-url) BUNDLE_URL="${2:-}"; shift 2 ;;
    --image-registry) IMAGE_REGISTRY="${2:-}"; shift 2 ;;
    --registry-mirror) REGISTRY_MIRROR="${2:-}"; shift 2 ;;
    --non-interactive) NON_INTERACTIVE=true; shift ;;
    --dry-run) DRY_RUN=true; shift ;;
    --json) JSON_OUTPUT=true; shift ;;
    --force) FORCE=true; shift ;;
    -h|--help) usage; EXIT_REPORTED=true; exit 0 ;;
    *) emit_error 2 "未知参数: $1" "执行 --help 查看可用参数" ;;
  esac
done

# 校验基础参数
CURRENT_STAGE="validate-args"
if [[ -z "${CONSOLE_DOMAIN}" ]]; then
  emit_error 2 "缺少必填参数 --console-domain" "请指定控制台域名，例如 --console-domain control.example.com"
fi
if [[ -z "${APP_DOMAIN}" ]]; then
  emit_error 2 "缺少必填参数 --app-domain" "请指定应用根域名，例如 --app-domain apps.example.com"
fi
if [[ "${CONSOLE_DOMAIN}" == "${APP_DOMAIN}" ]]; then
  emit_error 2 "--console-domain 与 --app-domain 不能相同" "请使用不同域名，例如 control.example.com 与 apps.example.com"
fi
case "${REGION}" in
  auto|cn|global) ;;
  *) emit_error 2 "无效的 --region: ${REGION}" "仅支持 auto、cn 或 global" ;;
esac
case "${PROFILE}" in
  auto|2c4g|standard) ;;
  *) emit_error 2 "无效的 --profile: ${PROFILE}" "仅支持 auto、2c4g 或 standard" ;;
esac
if [[ -n "${ACME_EMAIL}" && ( -n "${TLS_CERT_FILE}" || -n "${TLS_KEY_FILE}" ) ]]; then
  emit_error 2 "--acme-email 与 --tls-cert-file/--tls-key-file 不能同时使用" "自动签发 HTTPS 请只传 --acme-email；使用已有证书请只传证书与私钥路径"
fi
if [[ -n "${ACME_EMAIL}" && "${ACME_EMAIL}" != *@*.* ]]; then
  emit_error 2 "无效的 --acme-email: ${ACME_EMAIL}" "请提供合法邮箱地址用于 Let's Encrypt 证书注册与到期提醒"
fi
if [[ -n "${TLS_CERT_FILE}" || -n "${TLS_KEY_FILE}" ]]; then
  if [[ -z "${TLS_CERT_FILE}" || -z "${TLS_KEY_FILE}" ]]; then
    emit_error 2 "--tls-cert-file 与 --tls-key-file 必须同时提供" ""
  fi
  if [[ ! -f "${TLS_CERT_FILE}" || ! -f "${TLS_KEY_FILE}" ]]; then
    emit_error 2 "指定的 TLS 证书或私钥文件不存在" ""
  fi
fi
if [[ -n "${ACME_EMAIL}" ]]; then
  TLS_MODE="acme"
  INGRESS_CERT_RESOLVER="letsencrypt"
elif [[ -n "${TLS_CERT_FILE}" ]]; then
  TLS_MODE="custom"
  INGRESS_CERT_RESOLVER=""
else
  TLS_MODE="self-signed"
  INGRESS_CERT_RESOLVER=""
fi
if [[ -n "${YUMME_ALL_IN_ONE_DIR:-}" && ! -d "${ALL_IN_ONE_DIR}/manifests" ]]; then
  emit_error 2 "显式指定的 YUMME_ALL_IN_ONE_DIR 缺少 manifests 目录: ${ALL_IN_ONE_DIR}" "请检查路径或取消该环境变量以自动远程拉取"
fi

# 校验可选 --data-dir（非法立即退出）
if [[ -n "${DATA_DIR}" ]]; then
  if ! validate_data_dir "${DATA_DIR}"; then
    emit_error 2 "无效的 --data-dir: ${DATA_DIR}" "必须是绝对路径（以 / 开头）、不能为根目录 /、不能包含空白字符或 .. 路径段，例如 --data-dir /data/yumme"
  fi
  DATA_DIR="${_normalized_data_dir}"
fi

# 幂等重跑复用：未显式指定数据目录时，优先读取既有安装记录，避免路径漂移
if [[ -z "${DATA_DIR}" && -r /etc/yumme/install.env ]]; then
  _saved_data_dir="$(read_install_env_key DATA_DIR)"
  _saved_k3s_data_dir="$(read_install_env_key K3S_DATA_DIR)"
  _saved_storage_path="$(read_install_env_key STORAGE_PATH)"
  if [[ -n "${_saved_data_dir}" && -n "${_saved_k3s_data_dir}" && -n "${_saved_storage_path}" ]]; then
    if validate_data_dir "${_saved_data_dir}"; then
      DATA_DIR="${_normalized_data_dir}"
      if [[ "${DATA_DIR}" != "/var/lib/rancher/k3s" ]]; then
        log "检测到既有安装记录，复用数据存储路径: ${DATA_DIR}（更换路径需按备份恢复流程迁移）"
      fi
    else
      log "警告：/etc/yumme/install.env 中的 DATA_DIR 非法，忽略并回退默认路径"
    fi
  fi
fi

resolve_data_dirs "${DATA_DIR}"

# 检测宿主机系统、硬件与网络
CURRENT_STAGE="preflight"
OS_NAME="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH_RAW="$(uname -m)"
case "${ARCH_RAW}" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) ARCH="${ARCH_RAW}" ;;
esac

detect_cpu_cores() {
  if command -v nproc >/dev/null 2>&1; then
    nproc
  elif [[ "${OS_NAME}" == "darwin" ]]; then
    sysctl -n hw.ncpu
  else
    echo 2
  fi
}

detect_mem_mib() {
  if [[ -r /proc/meminfo ]]; then
    awk '/MemTotal:/ {printf "%d", $2/1024}' /proc/meminfo
  elif [[ "${OS_NAME}" == "darwin" ]]; then
    awk -v b="$(sysctl -n hw.memsize)" 'BEGIN {printf "%d", b/1024/1024}'
  else
    echo 4096
  fi
}

detect_swap_mib() {
  if [[ -r /proc/meminfo ]]; then
    awk '/SwapTotal:/ {printf "%d", $2/1024}' /proc/meminfo
  else
    echo 0
  fi
}

detect_disk_avail_gib() {
  # 测量目标路径所在分区的可用空间（GiB）：目标目录尚不存在时向上查找最近已存在的父目录；缺省测 /
  local target="${1:-/}"
  local dir="${target%/}"
  if [[ -z "${dir}" ]]; then
    dir="/"
  fi
  while [[ ! -d "${dir}" && "${dir}" != "/" ]]; do
    dir="$(dirname "${dir}")"
  done
  local avail=""
  avail="$(df -Pk "${dir}" 2>/dev/null | awk 'NR==2 {printf "%d", $4/1024/1024}')"
  if [[ -z "${avail}" ]]; then
    avail="$(df -Pk / 2>/dev/null | awk 'NR==2 {printf "%d", $4/1024/1024}')"
  fi
  printf '%s' "${avail:-0}"
}

detect_node_ip() {
  if [[ -n "${NODE_IP}" ]]; then
    printf '%s' "${NODE_IP}"
    return
  fi
  if command -v ip >/dev/null 2>&1; then
    ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="src") {print $(i+1); exit}}' || true
  fi
}

detect_region() {
  if [[ "${REGION}" != "auto" ]]; then
    printf '%s' "${REGION}"
    return
  fi
  # 自动探测：若直连 GitHub 超时但可连阿里云/rancher.cn，则判定为国内网络
  if command -v curl >/dev/null 2>&1; then
    if curl -fsS --connect-timeout 3 --max-time 5 -o /dev/null https://get.k3s.io 2>/dev/null; then
      printf 'global'
      return
    fi
    if curl -fsS --connect-timeout 3 --max-time 5 -o /dev/null https://rancher-mirror.rancher.cn 2>/dev/null; then
      printf 'cn'
      return
    fi
  fi
  printf 'global'
}

CPU_CORES="$(detect_cpu_cores)"
MEM_MIB="$(detect_mem_mib)"
SWAP_MIB="$(detect_swap_mib)"
DISK_AVAIL_GIB="$(detect_disk_avail_gib)"
DETECTED_IP="$(detect_node_ip)"
if [[ -z "${DETECTED_IP}" ]]; then
  DETECTED_IP="127.0.0.1"
fi
RESOLVED_REGION="$(detect_region)"

RESOLVED_PROFILE="${PROFILE}"
if [[ "${RESOLVED_PROFILE}" == "auto" ]]; then
  if [[ "${MEM_MIB}" -le 4608 || "${CPU_CORES}" -le 2 ]]; then
    RESOLVED_PROFILE="2c4g"
  else
    RESOLVED_PROFILE="standard"
  fi
fi

# 按数据存储路径实际所在分区重新测量可用磁盘（自定义 --data-dir 指向独立数据盘时更准确）
DISK_AVAIL_GIB="$(detect_disk_avail_gib "${RESOLVED_DATA_DIR}")"

# 当通过 `curl | sudo bash` 远程执行且本机没有 deploy/all-in-one 时，自动拉取对应版本清单包（单次 HTTP 请求）
ensure_all_in_one_bundle() {
  if [[ -n "${ALL_IN_ONE_DIR}" && -d "${ALL_IN_ONE_DIR}/manifests" && -f "${ALL_IN_ONE_DIR}/profiles/${RESOLVED_PROFILE}.env" ]]; then
    return 0
  fi
  if ! command -v curl >/dev/null 2>&1; then
    emit_error 10 "缺少必需命令: curl" "请先安装 curl 以拉取远程部署清单"
  fi
  if ! command -v tar >/dev/null 2>&1; then
    emit_error 10 "缺少必需命令: tar" "请先安装 tar 以解压远程部署清单"
  fi
  TEMP_BUNDLE_DIR="$(mktemp -d)"

  # 按优先级构建单文件压缩包候选地址：
  # 1) 显式 --bundle-url；
  # 2) Release 轻量部署包 yumme-deploy-<tag>.tar.gz（约 15KB，支持 SHA256SUMS.txt 严格校验）；
  # 3) GitHub 分支/标签归档压缩包（约 1.2MB，单次请求，覆盖 main / latest / 早期 rc）。
  local tarball_urls=()
  if [[ -n "${BUNDLE_URL}" ]]; then
    tarball_urls+=("${BUNDLE_URL}")
  else
    local raw_targets=()
    if [[ "${YUMME_VERSION}" == v* ]]; then
      raw_targets+=(
        "https://github.com/${GITHUB_REPO}/releases/download/${YUMME_VERSION}/yumme-deploy-${YUMME_VERSION}.tar.gz"
        "https://github.com/${GITHUB_REPO}/archive/refs/tags/${YUMME_VERSION}.tar.gz"
      )
    else
      raw_targets+=(
        "https://github.com/${GITHUB_REPO}/archive/refs/heads/main.tar.gz"
      )
    fi
    local target
    for target in "${raw_targets[@]}"; do
      if [[ "${RESOLVED_REGION}" == "cn" ]]; then
        tarball_urls+=(
          "https://ghfast.top/${target}"
          "https://gh-proxy.com/${target}"
          "${target}"
        )
      else
        tarball_urls+=("${target}")
      fi
    done
  fi

  local tar_file="${TEMP_BUNDLE_DIR}/bundle.tar.gz"
  local extract_dir="${TEMP_BUNDLE_DIR}/extracted"
  local url
  for url in "${tarball_urls[@]}"; do
    rm -rf "${extract_dir}" "${tar_file}"
    mkdir -p "${extract_dir}"
    if ! curl -fsSL --connect-timeout 5 --max-time 20 -o "${tar_file}" "${url}" 2>/dev/null; then
      continue
    fi
    # 若拉取的是 Release yumme-deploy-<tag>.tar.gz 且同源存在 SHA256SUMS.txt，则严格校验摘要
    if [[ -z "${BUNDLE_URL}" && "${url}" == *"/releases/download/"*"/yumme-deploy-"*".tar.gz" ]]; then
      local sums_url="${url%/*}/SHA256SUMS.txt"
      local sums_file="${TEMP_BUNDLE_DIR}/SHA256SUMS.txt"
      local tar_name="yumme-deploy-${YUMME_VERSION}.tar.gz"
      if curl -fsSL --connect-timeout 3 --max-time 8 -o "${sums_file}" "${sums_url}" 2>/dev/null; then
        local expected_sha
        expected_sha="$(awk -v f="${tar_name}" '$2==f || $2=="*"f {print $1; exit}' "${sums_file}" || true)"
        if [[ -n "${expected_sha}" ]]; then
          local actual_sha=""
          if command -v sha256sum >/dev/null 2>&1; then
            actual_sha="$(sha256sum "${tar_file}" | awk '{print $1}')"
          elif command -v shasum >/dev/null 2>&1; then
            actual_sha="$(shasum -a 256 "${tar_file}" | awk '{print $1}')"
          fi
          if [[ -n "${actual_sha}" && "${actual_sha}" != "${expected_sha}" ]]; then
            log "警告：部署清单包 SHA-256 校验不匹配（${url}），切换备用源..."
            continue
          fi
        fi
      fi
    fi
    if tar -xzf "${tar_file}" -C "${extract_dir}" 2>/dev/null; then
      local found_dir=""
      if [[ -d "${extract_dir}/deploy/all-in-one/manifests" ]]; then
        found_dir="${extract_dir}/deploy/all-in-one"
      else
        local cand
        for cand in "${extract_dir}"/*/deploy/all-in-one; do
          if [[ -d "${cand}/manifests" ]]; then
            found_dir="${cand}"
            break
          fi
        done
      fi
      if [[ -n "${found_dir}" && -f "${found_dir}/profiles/${RESOLVED_PROFILE}.env" ]]; then
        ALL_IN_ONE_DIR="${found_dir}"
        log "已自动拉取远程部署清单包: ${url}"
        return 0
      fi
    fi
  done

  if [[ -n "${BUNDLE_URL}" ]]; then
    emit_error 12 "无法下载或解压 --bundle-url 指定的部署清单包: ${BUNDLE_URL}" "请检查下载地址连通性与压缩包结构（需包含 deploy/all-in-one/manifests）"
  fi
  emit_error 12 "无法从远程拉取部署清单包（repo=${GITHUB_REPO}, version=${YUMME_VERSION}, region=${RESOLVED_REGION}）" "国内主机请加 --region cn，或手动下载仓库后设置 YUMME_ALL_IN_ONE_DIR / --bundle-url"
}
ensure_all_in_one_bundle

# 载入档位调优参数
# shellcheck source=/dev/null
source "${ALL_IN_ONE_DIR}/profiles/${RESOLVED_PROFILE}.env"

# 按国内外网络配置默认镜像源与加速地址
configure_images_for_region() {
  if [[ "${RESOLVED_REGION}" == "cn" ]]; then
    K3S_INSTALL_URL="https://rancher-mirror.rancher.cn/k3s/k3s-install.sh"
    K3S_INSTALL_MIRROR="cn"
    if [[ -n "${REGISTRY_MIRROR}" ]]; then
      DEFAULT_DOCKER_MIRRORS="${REGISTRY_MIRROR}"
    else
      # 自动探测云厂商内网免鉴权加速源（如腾讯云内网 30+ MB/s），非对应云 2 秒内跳过并回退公网加速源
      _cn_docker_mirrors=""
      _tc_code="$(curl -sS --connect-timeout 2 --max-time 3 -o /dev/null -w '%{http_code}' https://mirror.ccs.tencentyun.com/v2/ 2>/dev/null || true)"
      if [[ "${_tc_code}" == "200" || "${_tc_code}" == "401" ]]; then
        _cn_docker_mirrors="https://mirror.ccs.tencentyun.com,"
      fi
      DEFAULT_DOCKER_MIRRORS="${_cn_docker_mirrors}https://docker.m.daocloud.io,https://docker.1ms.run"
    fi
    # ghcr.io 优先走实测层吞吐最快的镜像源（~1.8 MB/s），失败按序回退，全部失败仍回源 ghcr.io
    DEFAULT_GHCR_MIRRORS="https://ghcr.dockerproxy.net,https://ghcr.nju.edu.cn,https://ghcr.m.daocloud.io"
  else
    K3S_INSTALL_URL="https://get.k3s.io"
    K3S_INSTALL_MIRROR=""
    DEFAULT_DOCKER_MIRRORS="${REGISTRY_MIRROR:-}"
    DEFAULT_GHCR_MIRRORS=""
  fi
  DEFAULT_YUMME_PREFIX="${IMAGE_REGISTRY:-ghcr.io/sunshanpeng}"
  IMAGE_POSTGRES="docker.io/library/postgres:18-alpine"
  IMAGE_REDIS="docker.io/library/redis:8-alpine"
  IMAGE_RUSTFS="docker.io/rustfs/rustfs:1.0.0"
  IMAGE_REGISTRY="docker.io/library/registry:2.8.3"
  IMAGE_BUILDKIT="docker.io/moby/buildkit:v0.20.2-rootless"
  IMAGE_YUMME_SERVER="${DEFAULT_YUMME_PREFIX}/yumme-server:${YUMME_VERSION}"
  IMAGE_YUMME_WORKER="${DEFAULT_YUMME_PREFIX}/yumme-worker:${YUMME_VERSION}"
}
configure_images_for_region

WARNINGS=()
if [[ "${OS_NAME}" != "linux" && "${DRY_RUN}" != "true" ]]; then
  emit_error 10 "生产安装仅支持 Linux 主机（当前: ${OS_NAME}）" "本地开发请使用 make dev；若仅做配置预检可加 --dry-run"
fi
if [[ "${ARCH}" != "amd64" && "${DRY_RUN}" != "true" && "${FORCE}" != "true" ]]; then
  emit_error 10 "当前一期执行构建与运行仅认证 linux/amd64（当前: ${ARCH}）" "如需强行测试请追加 --force"
fi
if [[ "${EUID:-$(id -u)}" -ne 0 && "${DRY_RUN}" != "true" ]]; then
  emit_error 10 "安装 k3s 与系统配置需要 root 权限" "请使用 sudo bash scripts/install.sh ..."
fi
if [[ "${CPU_CORES}" -lt 2 && "${FORCE}" != "true" ]]; then
  emit_error 11 "CPU 核数不足（检测到 ${CPU_CORES} 核，最低要求 2 核）" "请升级主机或使用 --force 覆盖"
fi
if [[ "${MEM_MIB}" -lt 3500 && "${FORCE}" != "true" ]]; then
  emit_error 11 "物理内存不足（检测到 ${MEM_MIB} MiB，最低要求 4 GiB / 约 3500 MiB 可用物理内存）" "请升级至 2C4G 及以上或使用 --force 覆盖"
fi
if [[ "${DISK_AVAIL_GIB}" -lt 15 ]]; then
  WARNINGS+=("数据存储路径 ${RESOLVED_DATA_DIR} 所在分区可用空间仅 ${DISK_AVAIL_GIB} GiB，建议至少 30 GiB")
fi
if [[ "${RESOLVED_PROFILE}" == "2c4g" && "${SWAP_MIB}" -lt 1024 && "${SETUP_SWAP}" != "true" ]]; then
  WARNINGS+=("2C4G 主机当前 Swap 仅 ${SWAP_MIB} MiB，强烈建议追加 --setup-swap 开启 2GiB Swap 防止源码构建峰值 OOM")
fi
if [[ "${NON_INTERACTIVE}" == "true" && -z "${ACME_EMAIL}" && -z "${TLS_CERT_FILE}" ]]; then
  WARNINGS+=("未提供 --acme-email 或 --tls-cert-file，将使用自签证书（浏览器会有不安全提示）；生产公网建议向用户询问邮箱并传入 --acme-email 开启 Let's Encrypt 自动 HTTPS")
fi
if [[ "${NON_INTERACTIVE}" == "true" && -z "${DATA_DIR}" && ! -f /etc/yumme/install.env ]]; then
  WARNINGS+=("未提供 --data-dir，将使用默认路径 /var/lib/rancher/k3s（当前分区可用约 ${DISK_AVAIL_GIB} GiB）；若主机挂载了独立数据盘，建议向用户确认后传入 --data-dir（如 /data/yumme）")
fi
for bin in curl openssl; do
  if ! command -v "${bin}" >/dev/null 2>&1; then
    emit_error 10 "缺少必需命令: ${bin}" "请先安装 ${bin}（如 apt-get install -y curl openssl）"
  fi
done

log "环境检测完成: os=${OS_NAME}/${ARCH} cpu=${CPU_CORES}C mem=${MEM_MIB}MiB swap=${SWAP_MIB}MiB disk=${DISK_AVAIL_GIB}GiB ip=${DETECTED_IP}"
log "生效方案: region=${RESOLVED_REGION} profile=${RESOLVED_PROFILE} internal_registry=${ENABLE_INTERNAL_REGISTRY} server_image=${IMAGE_YUMME_SERVER}"

# dry-run 模式：直接输出结构化预检结果并退出
if [[ "${DRY_RUN}" == "true" ]]; then
  EXIT_REPORTED=true
  if [[ "${JSON_OUTPUT}" == "true" ]]; then
    warn_json="[]"
    if [[ ${#WARNINGS[@]} -gt 0 ]]; then
      warn_json="["
      for i in "${!WARNINGS[@]}"; do
        [[ "$i" -gt 0 ]] && warn_json+=","
        warn_json+="\"$(json_escape "${WARNINGS[$i]}")\""
      done
      warn_json+="]"
    fi
    printf '{"ok":true,"dry_run":true,"stage":"preflight","os":"%s","arch":"%s","cpu_cores":%d,"memory_mib":%d,"swap_mib":%d,"disk_avail_gib":%d,"node_ip":"%s","region":"%s","profile":"%s","data_dir":"%s","k3s_data_dir":"%s","storage_path":"%s","tls_mode":"%s","internal_registry":%s,"console_url":"https://%s","app_domain":"%s","images":{"server":"%s","worker":"%s","postgres":"%s","redis":"%s","rustfs":"%s","buildkit":"%s","registry":"%s"},"warnings":%s}\n' \
      "${OS_NAME}" "${ARCH}" "${CPU_CORES}" "${MEM_MIB}" "${SWAP_MIB}" "${DISK_AVAIL_GIB}" \
      "$(json_escape "${DETECTED_IP}")" "${RESOLVED_REGION}" "${RESOLVED_PROFILE}" "$(json_escape "${RESOLVED_DATA_DIR}")" "$(json_escape "${K3S_DATA_DIR}")" "$(json_escape "${STORAGE_PATH}")" "${TLS_MODE}" "${ENABLE_INTERNAL_REGISTRY}" \
      "$(json_escape "${CONSOLE_DOMAIN}")" "$(json_escape "${APP_DOMAIN}")" \
      "$(json_escape "${IMAGE_YUMME_SERVER}")" "$(json_escape "${IMAGE_YUMME_WORKER}")" \
      "$(json_escape "${IMAGE_POSTGRES}")" "$(json_escape "${IMAGE_REDIS}")" \
      "$(json_escape "${IMAGE_RUSTFS}")" "$(json_escape "${IMAGE_BUILDKIT}")" "$(json_escape "${IMAGE_REGISTRY}")" \
      "${warn_json}"
  else
    log "预检通过（--dry-run 未改动系统）"
    for w in "${WARNINGS[@]+"${WARNINGS[@]}"}"; do
      log "注意: ${w}"
    done
  fi
  exit 0
fi

# 交互模式下的数据存储路径与 Let's Encrypt 邮箱确认。
# 兼容 `curl | sudo bash` 场景（stdin 是管道时经 /dev/tty 交互）；--non-interactive 或无控制终端时绝不阻塞。
_prompt_tty=""
if [[ -t 0 ]]; then
  _prompt_tty="/dev/stdin"
elif [[ -t 2 && -r /dev/tty ]]; then
  _prompt_tty="/dev/tty"
fi

# 数据存储路径确认（k3s 已安装的幂等重跑不再询问；既有安装记录已在参数校验阶段自动复用）。
if [[ "${NON_INTERACTIVE}" != "true" && -z "${DATA_DIR}" && -n "${_prompt_tty}" ]] && ! command -v k3s >/dev/null 2>&1; then
  cat >&2 <<EOF

[yumme-install] 数据存储路径放在哪里？
  1. 用途：用于存放 PostgreSQL 数据库、RustFS 对象存储（源码归档与内置私有仓库镜像）、应用持久卷（PVC）以及 k3s 容器镜像缓存。
  2. 非必填：直接回车使用默认路径 /var/lib/rancher/k3s（该分区当前可用约 ${DISK_AVAIL_GIB} GiB）。
  3. 建议与影响：若主机系统盘较小并挂载了独立数据盘（如 /data），建议填写数据盘子目录（如 /data/yumme），避免后续镜像与业务数据撑满系统盘；路径确定后会写入 k3s 配置，后续迁移需按备份恢复流程处理。
EOF
  data_dir_reply=""
  while true; do
    printf '%s' "[yumme-install] 请输入数据存储目录（直接回车使用默认 /var/lib/rancher/k3s）: " >&2
    read -r data_dir_reply < "${_prompt_tty}" || data_dir_reply=""
    if [[ -z "${data_dir_reply}" ]]; then
      log "未指定数据存储目录，使用默认路径 ${RESOLVED_DATA_DIR}（k3s=${K3S_DATA_DIR}, PVC=${STORAGE_PATH}）"
      break
    fi
    if validate_data_dir "${data_dir_reply}"; then
      DATA_DIR="${_normalized_data_dir}"
      resolve_data_dirs "${DATA_DIR}"
      DISK_AVAIL_GIB="$(detect_disk_avail_gib "${RESOLVED_DATA_DIR}")"
      log "已设置数据存储路径: ${RESOLVED_DATA_DIR}（k3s=${K3S_DATA_DIR}, PVC=${STORAGE_PATH}）"
      break
    else
      printf '%s\n' "[yumme-install] 路径无效：必须是以 / 开头的绝对路径，不能为根目录 /，不能包含空白字符或 .. 路径段；请重新输入，或直接回车使用默认路径" >&2
      continue
    fi
  done
fi

if [[ "${NON_INTERACTIVE}" != "true" && -z "${ACME_EMAIL}" && -z "${TLS_CERT_FILE}" && -z "${TLS_KEY_FILE}" && -n "${_prompt_tty}" ]]; then
  cat >&2 <<'EOF'

[yumme-install] 是否配置 Let's Encrypt 自动 HTTPS？
  1. 用途：邮箱仅用于向 Let's Encrypt 注册免费公网 HTTPS 证书，并接收续期失败与紧急安全通知，不是登录账号。
  2. 非必填：直接回车跳过。
  3. 影响：填写邮箱（且域名已解析、80/443 公网可达）→ 控制台与所有应用域名自动签发并无感续期公网可信 HTTPS；
          跳过 → 使用自签证书，浏览器会提示「不安全」，后续可随时补传 --acme-email 幂等重跑切换。
EOF
  acme_reply=""
  while true; do
    printf '%s' "[yumme-install] 请输入 Let's Encrypt 邮箱（直接回车跳过，使用自签证书）: " >&2
    read -r acme_reply < "${_prompt_tty}" || acme_reply=""
    if [[ -z "${acme_reply}" ]]; then
      log "未提供 --acme-email，将使用自签证书；后续可补传 --acme-email 幂等重跑切换自动 HTTPS"
      break
    fi
    if [[ "${acme_reply}" != *@*.* ]]; then
      printf '%s\n' "[yumme-install] 邮箱格式无效（应形如 name@example.com），请重新输入或直接回车跳过" >&2
      continue
    fi
    ACME_EMAIL="${acme_reply}"
    TLS_MODE="acme"
    INGRESS_CERT_RESOLVER="letsencrypt"
    log "已启用 Let's Encrypt 自动 HTTPS（邮箱已登记，不回显于日志）"
    break
  done
fi

# 准备配置目录与 Swap
CURRENT_STAGE="host-prepare"
YUMME_ETC="/etc/yumme"
mkdir -p "${YUMME_ETC}/certs" "${YUMME_ETC}/rendered"
chmod 0700 "${YUMME_ETC}"

# 持久化数据存储路径（0600）：幂等重跑时自动复用，避免路径漂移；同时创建 k3s 数据与 PVC 存储目录
cat > "${YUMME_ETC}/install.env" <<EOF
DATA_DIR='${RESOLVED_DATA_DIR}'
K3S_DATA_DIR='${K3S_DATA_DIR}'
STORAGE_PATH='${STORAGE_PATH}'
EOF
chmod 0600 "${YUMME_ETC}/install.env"
mkdir -p "${K3S_DATA_DIR}" "${STORAGE_PATH}"
log "数据存储路径: ${RESOLVED_DATA_DIR}（k3s=${K3S_DATA_DIR}, PVC=${STORAGE_PATH}）"

if [[ "${SETUP_SWAP}" == "true" && "${SWAP_MIB}" -lt 1024 ]]; then
  log "正在创建 ${SWAP_SIZE_MB} MiB Swap 文件 /swapfile ..."
  if [[ ! -f /swapfile ]]; then
    dd if=/dev/zero of=/swapfile bs=1M count="${SWAP_SIZE_MB}" status=none
    chmod 0600 /swapfile
    mkswap /swapfile >/dev/null
  fi
  swapon /swapfile || true
  if ! grep -q '^/swapfile ' /etc/fstab 2>/dev/null; then
    printf '/swapfile none swap sw 0 0\n' >> /etc/fstab
  fi
  SWAP_MIB="$(detect_swap_mib)"
  log "Swap 已就绪: ${SWAP_MIB} MiB"
fi

# 生成内部自签 CA 与服务证书（幂等：已存在则复用）
CURRENT_STAGE="certs-and-secrets"
CA_KEY="${YUMME_ETC}/certs/internal-ca.key"
CA_CRT="${YUMME_ETC}/certs/internal-ca.crt"
if [[ ! -f "${CA_KEY}" || ! -f "${CA_CRT}" ]]; then
  openssl genrsa -out "${CA_KEY}" 2048 2>/dev/null
  # 显式声明 keyUsage=keyCertSign：yumme-server 启动时校验节点签发 CA 必须
  # 含 KeyUsageCertSign（openssl req -x509 默认不写 keyUsage 扩展）。
  openssl req -x509 -new -nodes -key "${CA_KEY}" -sha256 -days 3650 \
    -subj "/CN=yumme-internal-ca" \
    -addext "basicConstraints=critical,CA:TRUE" \
    -addext "keyUsage=critical,keyCertSign,cRLSign" \
    -addext "subjectKeyIdentifier=hash" \
    -out "${CA_CRT}" 2>/dev/null
  chmod 0600 "${CA_KEY}"
fi

issue_cert() {
  local name="$1"
  local cn="$2"
  local san="$3"
  local key_out="${YUMME_ETC}/certs/${name}.key"
  local crt_out="${YUMME_ETC}/certs/${name}.crt"
  if [[ -f "${key_out}" && -f "${crt_out}" ]]; then
    return
  fi
  local tmp_cfg
  tmp_cfg="$(mktemp)"
  cat > "${tmp_cfg}" <<EOF
[req]
distinguished_name = dn
req_extensions = v3_req
prompt = no
[dn]
CN = ${cn}
[v3_req]
subjectAltName = ${san}
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = serverAuth
EOF
  openssl genrsa -out "${key_out}" 2048 2>/dev/null
  openssl req -new -key "${key_out}" -config "${tmp_cfg}" -out "${tmp_cfg}.csr" 2>/dev/null
  openssl x509 -req -in "${tmp_cfg}.csr" -CA "${CA_CRT}" -CAkey "${CA_KEY}" -CAcreateserial \
    -out "${crt_out}" -days 1825 -sha256 -extensions v3_req -extfile "${tmp_cfg}" 2>/dev/null
  chmod 0600 "${key_out}"
  rm -f "${tmp_cfg}" "${tmp_cfg}.csr"
}

issue_cert "rustfs" "yumme-rustfs" "DNS:yumme-rustfs,DNS:yumme-rustfs.yumme-system.svc,DNS:yumme-rustfs.yumme-system.svc.cluster.local"
issue_cert "worker-server" "yumme-server" "DNS:yumme-server,DNS:yumme-server.yumme-system.svc,DNS:yumme-server.yumme-system.svc.cluster.local,DNS:${CONSOLE_DOMAIN},IP:${DETECTED_IP}"
if [[ "${ENABLE_INTERNAL_REGISTRY}" == "true" ]]; then
  issue_cert "registry" "yumme-registry" "DNS:yumme-registry,DNS:yumme-registry.yumme-system.svc,DNS:yumme-registry.yumme-system.svc.cluster.local,IP:${DETECTED_IP},IP:127.0.0.1"
fi
if [[ "${TLS_MODE}" == "self-signed" ]]; then
  issue_cert "console" "${CONSOLE_DOMAIN}" "DNS:${CONSOLE_DOMAIN},DNS:*.${APP_DOMAIN}"
  TLS_CERT_FILE="${YUMME_ETC}/certs/console.crt"
  TLS_KEY_FILE="${YUMME_ETC}/certs/console.key"
fi

# 生成或复用随机密钥与初始凭据
CRED_FILE="${YUMME_ETC}/credentials.env"
if [[ -f "${CRED_FILE}" ]]; then
  # shellcheck source=/dev/null
  source "${CRED_FILE}"
else
  SESSION_KEY="$(openssl rand -base64 32)"
  CSRF_KEY="$(openssl rand -base64 32)"
  MASTER_KEY="$(openssl rand -base64 32)"
  OAUTH_KEY="$(openssl rand -base64 32)"
  POSTGRES_PASSWORD="$(openssl rand -hex 20)"
  REDIS_PASSWORD="$(openssl rand -hex 20)"
  RUSTFS_ACCESS_KEY="yumme-$(openssl rand -hex 8)"
  RUSTFS_SECRET_KEY="$(openssl rand -hex 24)"
  REGISTRY_USER="yumme"
  REGISTRY_PASSWORD="$(openssl rand -hex 20)"
  ADMIN_PASSWORD="$(openssl rand -base64 18 | tr -dc 'A-Za-z0-9' | head -c 20)"
  umask 0077
  cat > "${CRED_FILE}" <<EOF
SESSION_KEY='${SESSION_KEY}'
CSRF_KEY='${CSRF_KEY}'
MASTER_KEY='${MASTER_KEY}'
OAUTH_KEY='${OAUTH_KEY}'
POSTGRES_PASSWORD='${POSTGRES_PASSWORD}'
REDIS_PASSWORD='${REDIS_PASSWORD}'
RUSTFS_ACCESS_KEY='${RUSTFS_ACCESS_KEY}'
RUSTFS_SECRET_KEY='${RUSTFS_SECRET_KEY}'
REGISTRY_USER='${REGISTRY_USER}'
REGISTRY_PASSWORD='${REGISTRY_PASSWORD}'
ADMIN_USERNAME='${ADMIN_USERNAME}'
ADMIN_PASSWORD='${ADMIN_PASSWORD}'
EOF
  chmod 0600 "${CRED_FILE}"
fi

# 生成 k3s registries.yaml（区分国内/国外镜像加速，并自动信任内置私有仓库 CA）
CURRENT_STAGE="install-k3s"
_t_k3s_start="$(date +%s)"
mkdir -p /etc/rancher/k3s
cp -f "${CA_CRT}" /etc/rancher/k3s/yumme-internal-ca.crt
chmod 0644 /etc/rancher/k3s/yumme-internal-ca.crt

REGISTRY_ENDPOINT="${DETECTED_IP}:${REGISTRY_NODE_PORT}"
{
  echo "mirrors:"
  if [[ -n "${DEFAULT_DOCKER_MIRRORS}" ]]; then
    echo '  "docker.io":'
    echo "    endpoint:"
    IFS=',' read -ra _mirrors <<< "${DEFAULT_DOCKER_MIRRORS}"
    for m in "${_mirrors[@]}"; do
      m="$(echo "${m}" | xargs)"
      [[ -n "${m}" ]] && printf '      - "%s"\n' "${m}"
    done
  fi
  if [[ -n "${DEFAULT_GHCR_MIRRORS}" ]]; then
    echo '  "ghcr.io":'
    echo "    endpoint:"
    IFS=',' read -ra _ghcr_mirrors <<< "${DEFAULT_GHCR_MIRRORS}"
    for m in "${_ghcr_mirrors[@]}"; do
      m="$(echo "${m}" | xargs)"
      [[ -n "${m}" ]] && printf '      - "%s"\n' "${m}"
    done
  fi
  if [[ "${ENABLE_INTERNAL_REGISTRY}" == "true" ]]; then
    echo "configs:"
    printf '  "%s":\n' "${REGISTRY_ENDPOINT}"
    echo "    tls:"
    echo '      ca_file: "/etc/rancher/k3s/yumme-internal-ca.crt"'
    printf '  "yumme-registry.yumme-system.svc.cluster.local:5000":\n'
    echo "    tls:"
    echo '      ca_file: "/etc/rancher/k3s/yumme-internal-ca.crt"'
  fi
} > /etc/rancher/k3s/registries.yaml

# 关闭 servicelb 后无 klipper-lb 绑定宿主端口，必须显式给 Traefik 配置 hostPort 80/443，
# 否则控制台与应用入口从公网不可达；ACME 模式在此配置上叠加 Let's Encrypt 参数。
log "正在写入 k3s Traefik 配置（hostPort 80/443）..."
mkdir -p "${K3S_DATA_DIR}/server/manifests"
{
  cat <<EOF
apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: traefik
  namespace: kube-system
spec:
  valuesContent: |-
    ports:
      web:
        hostPort: 80
      websecure:
        hostPort: 443
EOF
  if [[ "${TLS_MODE}" == "acme" ]]; then
    cat <<EOF
    persistence:
      enabled: true
      size: 64Mi
      path: /data
    additionalArguments:
      - "--certificatesresolvers.letsencrypt.acme.email=${ACME_EMAIL}"
      - "--certificatesresolvers.letsencrypt.acme.storage=/data/acme.json"
      - "--certificatesresolvers.letsencrypt.acme.httpchallenge=true"
      - "--certificatesresolvers.letsencrypt.acme.httpchallenge.entrypoint=web"
EOF
    if [[ "${ACME_STAGING}" == "true" ]]; then
      echo '      - "--certificatesresolvers.letsencrypt.acme.caserver=https://acme-staging-v02.api.letsencrypt.org/directory"'
    fi
  fi
} > "${K3S_DATA_DIR}/server/manifests/yumme-traefik-config.yaml"

if ! command -v k3s >/dev/null 2>&1; then
  log "正在安装 k3s（region=${RESOLVED_REGION}，关闭 servicelb 与 metrics-server 以适配 2C4G）..."
  # --data-dir 与 --default-local-storage-path 指向自定义数据盘；管道传入 K3S_DATA_DIR 确保生成的
  # k3s-uninstall.sh 卸载时只清理 <P>/k3s，不误碰同级的 <P>/storage 业务数据目录。
  K3S_ARGS="--disable=servicelb --disable=metrics-server --write-kubeconfig-mode=0600 --tls-san=${DETECTED_IP} --tls-san=${CONSOLE_DOMAIN} --data-dir=${K3S_DATA_DIR} --default-local-storage-path=${STORAGE_PATH}"
  if [[ -n "${K3S_INSTALL_MIRROR}" ]]; then
    curl -sfL "${K3S_INSTALL_URL}" | INSTALL_K3S_MIRROR="${K3S_INSTALL_MIRROR}" INSTALL_K3S_EXEC="${K3S_ARGS}" K3S_DATA_DIR="${K3S_DATA_DIR}" sh - >&2 || \
      emit_error 20 "k3s 安装失败（国内镜像源）" "请检查网络连通性或重试"
  else
    curl -sfL "${K3S_INSTALL_URL}" | INSTALL_K3S_EXEC="${K3S_ARGS}" K3S_DATA_DIR="${K3S_DATA_DIR}" sh - >&2 || \
      emit_error 20 "k3s 安装失败" "请检查网络连通性，国内主机请使用 --region cn"
  fi
else
  log "检测到已安装 k3s，重载配置并复用现有集群"
  systemctl reload-or-restart k3s || true
fi

export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
log "等待 k3s 节点就绪..."
for _ in $(seq 1 60); do
  if k3s kubectl get nodes 2>/dev/null | grep -q ' Ready '; then
    break
  fi
  sleep 2
done
if ! k3s kubectl get nodes 2>/dev/null | grep -q ' Ready '; then
  emit_error 20 "k3s 节点未能在预期时间内进入 Ready 状态" "请执行 systemctl status k3s 与 journalctl -u k3s 排查"
fi
STAGE_K3S_S=$(( $(date +%s) - _t_k3s_start ))
log "k3s 节点已就绪（耗时 ${STAGE_K3S_S}s）"

# 并行预拉取全部平台镜像与 k3s local-path helper 镜像（经 k3s crictl 走 registries.yaml 加速与故障转移），
# 避免后续 PVC 供给与各 Deployment 串行拉镜像拖慢冷启动。
CURRENT_STAGE="prepull-images"
_t_prepull_start="$(date +%s)"
LOCAL_PATH_HELPER_IMAGE=""
for _ in $(seq 1 15); do
  LOCAL_PATH_HELPER_IMAGE="$(k3s kubectl -n kube-system get cm local-path-config -o jsonpath='{.data.helperPod\.yaml}' 2>/dev/null \
    | sed -n 's/^[[:space:]]*image:[[:space:]]*["'\'']*\([^"'\'' ]*\)["'\'']*$/\1/p' | head -n 1 || true)"
  [[ -n "${LOCAL_PATH_HELPER_IMAGE}" ]] && break
  sleep 1
done
if [[ -z "${LOCAL_PATH_HELPER_IMAGE}" ]]; then
  LOCAL_PATH_HELPER_IMAGE="rancher/mirrored-library-busybox:1.38.0"
fi
# 补全 docker.io 前缀以命中 registries.yaml 的 docker.io 镜像加速规则
if [[ "${LOCAL_PATH_HELPER_IMAGE}" != *.*/* ]]; then
  LOCAL_PATH_HELPER_IMAGE="docker.io/${LOCAL_PATH_HELPER_IMAGE}"
fi

PREPULL_IMAGES=(
  "${IMAGE_YUMME_SERVER}"
  "${LOCAL_PATH_HELPER_IMAGE}"
  "${IMAGE_POSTGRES}"
  "${IMAGE_REDIS}"
  "${IMAGE_RUSTFS}"
  "${IMAGE_BUILDKIT}"
)
if [[ "${ENABLE_INTERNAL_REGISTRY}" == "true" ]]; then
  PREPULL_IMAGES+=("${IMAGE_REGISTRY}")
fi

prepull_one_image() {
  local img="$1"
  if k3s crictl inspecti -q "${img}" >/dev/null 2>&1; then
    log "镜像已缓存，跳过预拉: ${img}"
    return 0
  fi
  local t0 t1
  t0="$(date +%s)"
  local _attempt
  for _attempt in 1 2; do
    if timeout 240 k3s crictl pull "${img}" >/dev/null 2>&1; then
      t1="$(date +%s)"
      log "镜像预拉完成 ($((t1 - t0))s): ${img}"
      return 0
    fi
    sleep 1
  done
  log "警告：镜像预拉失败（将交由 kubelet 启动时回退拉取）: ${img}"
  return 0
}

log "正在并行预拉取 $(( ${#PREPULL_IMAGES[@]} + 1 )) 个镜像（yumme-worker 后台异步预拉，其余 4 并发）..."
# yumme-worker 在最后阶段才部署且体积较大，独立后台预拉，与数据面/控制面启动完全重叠，不阻塞主链路。
prepull_one_image "${IMAGE_YUMME_WORKER}" &
_worker_prepull_pid="$!"

_prepull_pids=()
for _img in "${PREPULL_IMAGES[@]}"; do
  prepull_one_image "${_img}" &
  _prepull_pids+=("$!")
  while [[ "$(jobs -pr | wc -l | tr -d ' ')" -ge 5 ]]; do
    sleep 0.5
  done
done
for _pid in "${_prepull_pids[@]}"; do
  wait "${_pid}" || true
done
STAGE_PREPULL_S=$(( $(date +%s) - _t_prepull_start ))
log "前置镜像并行预拉完成（耗时 ${STAGE_PREPULL_S}s，yumme-worker 若未完将在后台继续）"

# 渲染清单模板的纯 POSIX/awk 替换（不依赖 envsubst）
render_template() {
  local src="$1"
  local dst="$2"
  export PG_SHARED_BUFFERS PG_WORK_MEM PG_MAX_CONNECTIONS PG_CPU_REQUEST PG_CPU_LIMIT PG_MEM_REQUEST PG_MEM_LIMIT PG_STORAGE_SIZE
  export REDIS_MAXMEMORY REDIS_CPU_REQUEST REDIS_CPU_LIMIT REDIS_MEM_REQUEST REDIS_MEM_LIMIT
  export RUSTFS_CPU_REQUEST RUSTFS_CPU_LIMIT RUSTFS_MEM_REQUEST RUSTFS_MEM_LIMIT RUSTFS_STORAGE_SIZE
  export REGISTRY_CPU_REQUEST REGISTRY_CPU_LIMIT REGISTRY_MEM_REQUEST REGISTRY_MEM_LIMIT REGISTRY_NODE_PORT
  export BUILDKIT_MAX_PARALLELISM BUILDKIT_GC_KEEP_STORAGE_MB BUILDKIT_CACHE_SIZE_LIMIT BUILDKIT_CPU_REQUEST BUILDKIT_CPU_LIMIT BUILDKIT_MEM_REQUEST BUILDKIT_MEM_LIMIT
  export SERVER_DB_MAX_OPEN_CONNS SERVER_GOMEMLIMIT SERVER_CPU_REQUEST SERVER_CPU_LIMIT SERVER_MEM_REQUEST SERVER_MEM_LIMIT
  export WORKER_GOMEMLIMIT WORKER_CPU_REQUEST WORKER_CPU_LIMIT WORKER_MEM_REQUEST WORKER_MEM_LIMIT WORKER_WORKSPACE_LIMIT
  export IMAGE_POSTGRES IMAGE_REDIS IMAGE_RUSTFS IMAGE_REGISTRY IMAGE_BUILDKIT IMAGE_YUMME_SERVER IMAGE_YUMME_WORKER
  export CONSOLE_DOMAIN RAILPACK_FRONTEND_IMAGE INGRESS_CERT_RESOLVER
  python3 - "$src" "$dst" <<'PY' 2>/dev/null || perl -pe 's/\$\{([A-Za-z0-9_]+)\}/exists $ENV{$1} ? $ENV{$1} : $&/ge' "$src" > "$dst"
import os, re, sys
src, dst = sys.argv[1], sys.argv[2]
with open(src, "r", encoding="utf-8") as f:
    text = f.read()
text = re.sub(r"\$\{([A-Za-z0-9_]+)\}", lambda m: os.environ.get(m.group(1), m.group(0)), text)
with open(dst, "w", encoding="utf-8") as f:
    f.write(text)
PY
}

# 创建命名空间、RBAC、Secrets 与 ConfigMaps
CURRENT_STAGE="deploy-infra"
_t_infra_start="$(date +%s)"
k3s kubectl apply -f "${ALL_IN_ONE_DIR}/manifests/00-namespace-rbac.yaml" >&2

# 组合系统 CA + 内部 CA
CA_BUNDLE="${YUMME_ETC}/certs/ca-bundle.crt"
if [[ -f /etc/ssl/certs/ca-certificates.crt ]]; then
  cat /etc/ssl/certs/ca-certificates.crt "${CA_CRT}" > "${CA_BUNDLE}"
else
  cp -f "${CA_CRT}" "${CA_BUNDLE}"
fi

k3s kubectl -n yumme-system create secret generic yumme-internal-ca \
  --from-file=ca.crt="${CA_CRT}" --dry-run=client -o yaml | k3s kubectl apply -f - >&2
# 系统信任捆绑包约 220KB：kubectl apply 客户端会把完整输入写入 last-applied-configuration 注解，
# 超过 Kubernetes 256KiB 注解上限，故改用 replace --force（删除重建、不落该注解，幂等不受影响）。
k3s kubectl -n yumme-system create secret generic yumme-ca-bundle \
  --from-file=ca.crt="${CA_CRT}" --from-file=ca-bundle.crt="${CA_BUNDLE}" \
  --dry-run=client -o yaml \
  | k3s kubectl replace --force -f - >&2
k3s kubectl -n yumme-system create secret generic yumme-rustfs-tls \
  --from-file=rustfs_cert.pem="${YUMME_ETC}/certs/rustfs.crt" \
  --from-file=rustfs_key.pem="${YUMME_ETC}/certs/rustfs.key" \
  --dry-run=client -o yaml | k3s kubectl apply -f - >&2
k3s kubectl -n yumme-system create secret generic yumme-worker-tls \
  --from-file=worker-ca.crt="${CA_CRT}" \
  --from-file=worker-ca.key="${CA_KEY}" \
  --from-file=worker.crt="${YUMME_ETC}/certs/worker-server.crt" \
  --from-file=worker.key="${YUMME_ETC}/certs/worker-server.key" \
  --dry-run=client -o yaml | k3s kubectl apply -f - >&2
if [[ "${TLS_MODE}" != "acme" ]]; then
  k3s kubectl -n yumme-system create secret tls yumme-console-tls \
    --cert="${TLS_CERT_FILE}" --key="${TLS_KEY_FILE}" \
    --dry-run=client -o yaml | k3s kubectl apply -f - >&2
fi
k3s kubectl -n yumme-system create secret generic yumme-infra-secrets \
  --from-literal=POSTGRES_PASSWORD="${POSTGRES_PASSWORD}" \
  --from-literal=REDIS_PASSWORD="${REDIS_PASSWORD}" \
  --from-literal=RUSTFS_ACCESS_KEY="${RUSTFS_ACCESS_KEY}" \
  --from-literal=RUSTFS_SECRET_KEY="${RUSTFS_SECRET_KEY}" \
  --dry-run=client -o yaml | k3s kubectl apply -f - >&2

DATABASE_URL="postgres://yumme:${POSTGRES_PASSWORD}@yumme-postgres.yumme-system.svc.cluster.local:5432/yumme?sslmode=disable"
REDIS_URL="redis://:${REDIS_PASSWORD}@yumme-redis.yumme-system.svc.cluster.local:6379/0"

k3s kubectl -n yumme-system create secret generic yumme-server-secrets \
  --from-literal=DATABASE_URL="${DATABASE_URL}" \
  --from-literal=REDIS_ADDR="${REDIS_URL}" \
  --from-literal=SESSION_KEY="${SESSION_KEY}" \
  --from-literal=CSRF_KEY="${CSRF_KEY}" \
  --from-literal=MASTER_KEY="${MASTER_KEY}" \
  --from-literal=OAUTH_KEY="${OAUTH_KEY}" \
  --from-literal=OBJECT_STORE_ACCESS_KEY="${RUSTFS_ACCESS_KEY}" \
  --from-literal=OBJECT_STORE_SECRET_KEY="${RUSTFS_SECRET_KEY}" \
  --dry-run=client -o yaml | k3s kubectl apply -f - >&2

k3s kubectl -n yumme-system create secret generic yumme-bootstrap-admin \
  --from-literal=ADMIN_USERNAME="${ADMIN_USERNAME}" \
  --from-literal=ADMIN_PASSWORD="${ADMIN_PASSWORD}" \
  --dry-run=client -o yaml | k3s kubectl apply -f - >&2

# 生成控制面只读配置文件（信任 k3s 集群 Pod 网段 10.42.0.0/16 作为可信 Traefik 代理）
cat > "${YUMME_ETC}/rendered/control.yaml" <<EOF
public-addr: "0.0.0.0:8080"
# 全容器化部署下健康探针与 Prometheus 抓取来自集群内（Pod IP），admin 必须监听全部网卡；
# /healthz 与 /metrics 只出现在 admin 监听，公网入口（Traefik Ingress）不转发该端口。
admin-addr: "0.0.0.0:8082"
worker-addr: "0.0.0.0:8443"
public-base-url: "https://${CONSOLE_DOMAIN}"
behind-tls-proxy: true
trusted-proxy-cidrs:
  - "10.42.0.0/16"
  - "127.0.0.1/32"
object-store-endpoint: "https://yumme-rustfs.yumme-system.svc.cluster.local:9000"
object-store-bucket: "yumme-source"
object-store-region: "us-east-1"
worker-ca-cert: "/etc/yumme/tls/worker-ca.crt"
worker-ca-key: "/etc/yumme/tls/worker-ca.key"
worker-cert: "/etc/yumme/tls/worker.crt"
worker-key: "/etc/yumme/tls/worker.key"
log-level: "info"
EOF
k3s kubectl -n yumme-system create configmap yumme-server-config \
  --from-file=control.yaml="${YUMME_ETC}/rendered/control.yaml" \
  --dry-run=client -o yaml | k3s kubectl apply -f - >&2

# 生成 BuildKit 配置（按区域写加速源、按档位限并发与 GC、并信任内置仓库 CA）
{
  echo "[worker.oci]"
  echo "  max-parallelism = ${BUILDKIT_MAX_PARALLELISM}"
  echo "  gc = true"
  echo "  gckeepstorage = ${BUILDKIT_GC_KEEP_STORAGE_MB}"
  if [[ -n "${DEFAULT_DOCKER_MIRRORS}" ]]; then
    echo '[registry."docker.io"]'
    printf '  mirrors = ['
    IFS=',' read -ra _bmirrors <<< "${DEFAULT_DOCKER_MIRRORS}"
    _first=true
    for m in "${_bmirrors[@]}"; do
      m="$(echo "${m}" | sed -E 's#^https?://##' | xargs)"
      if [[ -n "${m}" ]]; then
        [[ "${_first}" != "true" ]] && printf ', '
        printf '"%s"' "${m}"
        _first=false
      fi
    done
    echo ']'
  fi
  if [[ -n "${DEFAULT_GHCR_MIRRORS}" ]]; then
    echo '[registry."ghcr.io"]'
    _gm_first=true
    printf '  mirrors = ['
    IFS=',' read -ra _ghcr_ms <<< "${DEFAULT_GHCR_MIRRORS}"
    for m in "${_ghcr_ms[@]}"; do
      m="$(echo "${m}" | xargs | sed -E 's#^https?://##')"
      [[ -z "${m}" ]] && continue
      if [[ "${_gm_first}" == "true" ]]; then
        printf '"%s"' "${m}"
        _gm_first=false
      else
        printf ', "%s"' "${m}"
      fi
    done
    echo ']'
  fi
  if [[ "${ENABLE_INTERNAL_REGISTRY}" == "true" ]]; then
    printf '[registry."%s"]\n' "${REGISTRY_ENDPOINT}"
    echo '  ca = ["/etc/buildkit/certs/ca.crt"]'
    echo '[registry."yumme-registry.yumme-system.svc.cluster.local:5000"]'
    echo '  ca = ["/etc/buildkit/certs/ca.crt"]'
  fi
} > "${YUMME_ETC}/rendered/buildkitd.toml"
k3s kubectl -n yumme-system create configmap yumme-buildkit-config \
  --from-file=buildkitd.toml="${YUMME_ETC}/rendered/buildkitd.toml" \
  --dry-run=client -o yaml | k3s kubectl apply -f - >&2

# 部署基础容器（PG / Redis / RustFS / BuildKit）
# rustfs-init Job 模板不可变，重复安装/升级前先删除旧 Job（建桶本身对 409 幂等）。
k3s kubectl -n yumme-system delete job yumme-rustfs-init --ignore-not-found >/dev/null 2>&1 || true
for tpl in 10-postgres.yaml 20-redis.yaml 30-rustfs.yaml 50-buildkit.yaml; do
  render_template "${ALL_IN_ONE_DIR}/manifests/${tpl}" "${YUMME_ETC}/rendered/${tpl}"
  k3s kubectl apply -f "${YUMME_ETC}/rendered/${tpl}" >&2
done

log "等待 PostgreSQL、Redis 与 RustFS 就绪..."
# 镜像已并行预拉，基础数据面就绪后即刻并行启动内置仓库与控制面，减少串行等待
k3s kubectl -n yumme-system rollout status deployment/yumme-postgres --timeout=600s >&2 || emit_error 30 "PostgreSQL 启动超时" "执行 kubectl -n yumme-system describe pod -l app.kubernetes.io/name=yumme-postgres 排查"
k3s kubectl -n yumme-system rollout status deployment/yumme-redis --timeout=600s >&2 || emit_error 30 "Redis 启动超时" ""
k3s kubectl -n yumme-system rollout status deployment/yumme-rustfs --timeout=600s >&2 || emit_error 30 "RustFS 启动超时" ""
k3s kubectl -n yumme-system wait --for=condition=complete job/yumme-rustfs-init --timeout=600s >&2 || emit_error 30 "RustFS 桶初始化失败" ""
STAGE_INFRA_S=$(( $(date +%s) - _t_infra_start ))
log "基础数据面已就绪（耗时 ${STAGE_INFRA_S}s）"

# 并行部署内置私有镜像仓库（如开启）与控制面（含数据库迁移/管理员初始化）
CURRENT_STAGE="deploy-controlplane"
_t_cp_start="$(date +%s)"
if [[ "${ENABLE_INTERNAL_REGISTRY}" == "true" ]]; then
  k3s kubectl -n yumme-system create secret tls yumme-registry-tls \
    --cert="${YUMME_ETC}/certs/registry.crt" --key="${YUMME_ETC}/certs/registry.key" \
    --dry-run=client -o yaml | k3s kubectl apply -f - >&2
  k3s kubectl -n yumme-system create secret generic yumme-registry-auth \
    --from-literal=REGISTRY_USER="${REGISTRY_USER}" \
    --from-literal=REGISTRY_PASSWORD="${REGISTRY_PASSWORD}" \
    --dry-run=client -o yaml | k3s kubectl apply -f - >&2
  render_template "${ALL_IN_ONE_DIR}/manifests/40-registry.yaml" "${YUMME_ETC}/rendered/40-registry.yaml"
  k3s kubectl apply -f "${YUMME_ETC}/rendered/40-registry.yaml" >&2
fi

render_template "${ALL_IN_ONE_DIR}/manifests/60-yumme-server.yaml" "${YUMME_ETC}/rendered/60-yumme-server.yaml"
# Job 模板不可变更（Pod 模板字段 immutable）：重复安装/升级时先删旧 bootstrap Job 再重新创建，
# 迁移与 admin init 均为幂等操作，删除重建不影响结果。
k3s kubectl -n yumme-system delete job yumme-server-bootstrap --ignore-not-found >/dev/null 2>&1 || true
k3s kubectl apply -f "${YUMME_ETC}/rendered/60-yumme-server.yaml" >&2
if [[ "${TLS_MODE}" == "acme" ]]; then
  render_template "${ALL_IN_ONE_DIR}/manifests/61-console-ingress-acme.yaml" "${YUMME_ETC}/rendered/61-console-ingress.yaml"
else
  render_template "${ALL_IN_ONE_DIR}/manifests/61-console-ingress-static.yaml" "${YUMME_ETC}/rendered/61-console-ingress.yaml"
fi
k3s kubectl apply -f "${YUMME_ETC}/rendered/61-console-ingress.yaml" >&2

k3s kubectl -n yumme-system wait --for=condition=complete job/yumme-server-bootstrap --timeout=600s >&2 || emit_error 30 "数据库迁移或管理员初始化失败" "执行 kubectl -n yumme-system logs job/yumme-server-bootstrap 排查"
k3s kubectl -n yumme-system rollout status deployment/yumme-server --timeout=600s >&2 || emit_error 30 "yumme-server 启动超时" "执行 kubectl -n yumme-system logs deployment/yumme-server 排查"
if [[ "${ENABLE_INTERNAL_REGISTRY}" == "true" ]]; then
  k3s kubectl -n yumme-system rollout status deployment/yumme-registry --timeout=600s >&2 || emit_error 30 "内置私有仓库启动超时" ""
fi
k3s kubectl -n yumme-system rollout status deployment/yumme-buildkit --timeout=600s >&2 || emit_error 30 "BuildKit 容器启动超时" ""
STAGE_CONTROLPLANE_S=$(( $(date +%s) - _t_cp_start ))
log "控制面、内置仓库与 BuildKit 已就绪（耗时 ${STAGE_CONTROLPLANE_S}s）"

# 全自动闭环引导：创建集群执行节点、登记资格、签发注册码、登记并校验内置仓库、保存平台策略与默认工作空间配额
CURRENT_STAGE="bootstrap-cluster"
_t_boot_start="$(date +%s)"
CLUSTER_UID="$(k3s kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')"
QUAL_ID="all-in-one-${CLUSTER_UID}"
BOOTSTRAP_ARGS=(
  /usr/local/bin/yumme-server admin bootstrap-cluster
  --admin-username "${ADMIN_USERNAME}"
  --cluster-uid "${CLUSTER_UID}"
  --worker-id cluster-default
  --node-name "默认集群"
  --qualification-id "${QUAL_ID}"
  --worker-ca-cert /etc/yumme/tls/worker-ca.crt
  --worker-ca-key /etc/yumme/tls/worker-ca.key
  --app-domain "${APP_DOMAIN}"
  --workspace-slug main
  --workspace-name "默认工作空间"
  --build-concurrency "${WORKER_DEFAULT_BUILD_CONCURRENCY}"
)
if [[ "${ENABLE_INTERNAL_REGISTRY}" == "true" ]]; then
  BOOTSTRAP_ARGS+=(
    --registry-name "内置私有仓库"
    --registry-url "https://${REGISTRY_ENDPOINT}"
    --registry-prefix yumme
    --registry-username "${REGISTRY_USER}"
    --verify-registry=true
  )
fi
log "正在自动完成集群节点、资格、仓库、平台策略与默认工作空间闭环初始化..."
# 内置仓库 Pod 刚 Ready 时 kube-proxy NodePort 规则可能存在 1-2 秒同步窗口；bootstrap-cluster 完全幂等，短重试即可消除竞态。
BOOTSTRAP_JSON=""
_boot_ok=false
for _boot_try in 1 2 3 4 5; do
  if BOOTSTRAP_JSON="$(k3s kubectl -n yumme-system exec deployment/yumme-server -- \
    env REGISTRY_PASSWORD="${REGISTRY_PASSWORD}" "${BOOTSTRAP_ARGS[@]}")"; then
    _boot_ok=true
    break
  fi
  if [[ "${_boot_try}" -lt 5 ]]; then
    log "集群引导第 ${_boot_try} 次遇到瞬态未就绪，2s 后幂等重试..."
    sleep 2
  fi
done
if [[ "${_boot_ok}" != "true" ]]; then
  emit_error 30 "集群全自动引导失败" "执行 kubectl -n yumme-system logs deployment/yumme-server 排查"
fi

REG_TOKEN="$(printf '%s' "${BOOTSTRAP_JSON}" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("registrationToken",""))' 2>/dev/null || true)"
REGISTRY_VERIFIED="$(printf '%s' "${BOOTSTRAP_JSON}" | python3 -c 'import json,sys; print("true" if json.load(sys.stdin).get("registryVerified") else "false")' 2>/dev/null || echo false)"
POLICY_REVISION="$(printf '%s' "${BOOTSTRAP_JSON}" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("policyRevision",0))' 2>/dev/null || echo 0)"
DEFAULT_WS_SLUG="$(printf '%s' "${BOOTSTRAP_JSON}" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("workspaceSlug",""))' 2>/dev/null || true)"

if [[ -n "${REG_TOKEN}" ]]; then
  k3s kubectl -n yumme-system create secret generic yumme-worker-bootstrap \
    --from-literal=register-token="${REG_TOKEN}" \
    --dry-run=client -o yaml | k3s kubectl apply -f - >&2
fi
STAGE_BOOTSTRAP_S=$(( $(date +%s) - _t_boot_start ))

# 部署集群级无状态 worker（一个集群仅一个 worker，0 PVC）
CURRENT_STAGE="deploy-worker"
_t_worker_start="$(date +%s)"
if [[ -n "${_worker_prepull_pid:-}" ]]; then
  wait "${_worker_prepull_pid}" || true
fi
cat > "${YUMME_ETC}/rendered/qualification.json" <<EOF
{
  "qualification_id": "${QUAL_ID}",
  "build": true,
  "runtime": true,
  "ingress": true,
  "metrics": true,
  "host_build": true,
  "railpack_frontend_image": "${RAILPACK_FRONTEND_IMAGE}"
}
EOF
k3s kubectl -n yumme-system create configmap yumme-worker-qualification \
  --from-file=qualification.json="${YUMME_ETC}/rendered/qualification.json" \
  --dry-run=client -o yaml | k3s kubectl apply -f - >&2

render_template "${ALL_IN_ONE_DIR}/manifests/70-yumme-worker.yaml" "${YUMME_ETC}/rendered/70-yumme-worker.yaml"
k3s kubectl apply -f "${YUMME_ETC}/rendered/70-yumme-worker.yaml" >&2
k3s kubectl -n yumme-system rollout status deployment/yumme-worker --timeout=600s >&2 || \
  emit_error 30 "yumme-worker 启动超时" "执行 kubectl -n yumme-system logs deployment/yumme-worker 排查"

# 等待 worker 自动完成首次登记并将 mTLS 证书写入 Secret 后，清理临时一次性注册码 Secret
if [[ -n "${REG_TOKEN}" ]]; then
  for _ in $(seq 1 30); do
    if k3s kubectl -n yumme-system get secret yumme-worker-identity >/dev/null 2>&1; then
      k3s kubectl -n yumme-system delete secret yumme-worker-bootstrap --ignore-not-found >/dev/null 2>&1 || true
      break
    fi
    sleep 1
  done
fi
STAGE_WORKER_S=$(( $(date +%s) - _t_worker_start ))
ELAPSED_SECONDS=$(( $(date +%s) - INSTALL_START_TS ))

# 生成可供后续节点直接执行的免 git clone 单行 join 命令（AI Agent 友好）
K3S_NODE_TOKEN=""
if [[ -r "${K3S_DATA_DIR}/server/node-token" ]]; then
  K3S_NODE_TOKEN="$(tr -d '\r\n' < "${K3S_DATA_DIR}/server/node-token")"
elif [[ -r /var/lib/rancher/k3s/server/node-token ]]; then
  # 兼容旧安装：k3s 数据仍在默认路径
  K3S_NODE_TOKEN="$(tr -d '\r\n' < /var/lib/rancher/k3s/server/node-token)"
fi
CA_B64="$(base64 < "${CA_CRT}" | tr -d '\r\n')"
JOIN_REF="main"
if [[ "${YUMME_VERSION}" == v* ]]; then
  JOIN_REF="${YUMME_VERSION}"
fi
if [[ "${RESOLVED_REGION}" == "cn" ]]; then
  JOIN_SCRIPT_URL="https://gh-proxy.com/https://raw.githubusercontent.com/${GITHUB_REPO}/${JOIN_REF}/scripts/join.sh"
else
  JOIN_SCRIPT_URL="https://raw.githubusercontent.com/${GITHUB_REPO}/${JOIN_REF}/scripts/join.sh"
fi
JOIN_CMD="curl -fsSL ${JOIN_SCRIPT_URL} | sudo bash -s -- --server-url https://${DETECTED_IP}:6443 --token '${K3S_NODE_TOKEN}' --region ${RESOLVED_REGION}"
if [[ "${ENABLE_INTERNAL_REGISTRY}" == "true" ]]; then
  JOIN_CMD+=" --registry-endpoint ${REGISTRY_ENDPOINT} --registry-ca-b64 '${CA_B64}'"
fi
JOIN_CMD+=" --non-interactive --json"

CURRENT_STAGE="done"
EXIT_REPORTED=true
if [[ "${JSON_OUTPUT}" == "true" ]]; then
  printf '{"ok":true,"stage":"done","elapsed_seconds":%d,"stage_seconds":{"k3s":%d,"prepull":%d,"infra":%d,"controlplane":%d,"bootstrap":%d,"worker":%d},"region":"%s","profile":"%s","data_dir":"%s","k3s_data_dir":"%s","storage_path":"%s","tls_mode":"%s","cluster_uid":"%s","node_ip":"%s","console_url":"https://%s","app_domain":"%s","admin_username":"%s","credentials_file":"%s","default_workspace":"%s","policy_revision":%s,"internal_registry":{"enabled":%s,"endpoint":"%s","username":"%s","verified":%s},"qualification_id":"%s","join_command":"%s"}\n' \
    "${ELAPSED_SECONDS}" "${STAGE_K3S_S}" "${STAGE_PREPULL_S}" "${STAGE_INFRA_S}" "${STAGE_CONTROLPLANE_S}" "${STAGE_BOOTSTRAP_S}" "${STAGE_WORKER_S}" \
    "${RESOLVED_REGION}" "${RESOLVED_PROFILE}" "$(json_escape "${RESOLVED_DATA_DIR}")" "$(json_escape "${K3S_DATA_DIR}")" "$(json_escape "${STORAGE_PATH}")" "${TLS_MODE}" "$(json_escape "${CLUSTER_UID}")" "$(json_escape "${DETECTED_IP}")" \
    "$(json_escape "${CONSOLE_DOMAIN}")" "$(json_escape "${APP_DOMAIN}")" \
    "$(json_escape "${ADMIN_USERNAME}")" "$(json_escape "${CRED_FILE}")" \
    "$(json_escape "${DEFAULT_WS_SLUG}")" "${POLICY_REVISION:-0}" \
    "${ENABLE_INTERNAL_REGISTRY}" "$(json_escape "${REGISTRY_ENDPOINT}")" "$(json_escape "${REGISTRY_USER}")" "${REGISTRY_VERIFIED}" \
    "$(json_escape "${QUAL_ID}")" "$(json_escape "${JOIN_CMD}")"
else
  cat >&2 <<EOF

============================================================
Yumme 单机 All-in-One 全自动部署完成（开箱即用，总耗时 ${ELAPSED_SECONDS}s）！
  分阶段耗时:     k3s=${STAGE_K3S_S}s, prepull=${STAGE_PREPULL_S}s, infra=${STAGE_INFRA_S}s, controlplane=${STAGE_CONTROLPLANE_S}s, bootstrap=${STAGE_BOOTSTRAP_S}s, worker=${STAGE_WORKER_S}s
  控制台地址:     https://${CONSOLE_DOMAIN}（HTTPS 模式: ${TLS_MODE}）
  应用根域名:     *.${APP_DOMAIN}
  数据存储路径:   ${RESOLVED_DATA_DIR}（k3s=${K3S_DATA_DIR}, PVC=${STORAGE_PATH}）
  管理员账号:     ${ADMIN_USERNAME}（初始密码查看: sudo grep '^ADMIN_' ${CRED_FILE}）
  默认工作空间:   ${DEFAULT_WS_SLUG:-已跳过}（已自动分配集群额度，可直接创建应用部署）
  生效配置:       region=${RESOLVED_REGION}, profile=${RESOLVED_PROFILE}
  集群身份 UID:   ${CLUSTER_UID}（集群级单 worker，0 PVC 无状态，已自动登记并核验资格）
  内置私有仓库:   enabled=${ENABLE_INTERNAL_REGISTRY} (${REGISTRY_ENDPOINT}, verified=${REGISTRY_VERIFIED})

后续扩展新节点（无需再装 yumme-worker），在新机器上直接执行：
  ${JOIN_CMD}
============================================================
EOF
fi
