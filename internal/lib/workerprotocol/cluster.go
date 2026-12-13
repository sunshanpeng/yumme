package workerprotocol

import "regexp"

// ClusterMachineLimit 限制一条心跳携带的集群清单条数。
const ClusterMachineLimit = 256

const (
	// SystemNamespace 为 Yumme 自部署平台组件所在命名空间。
	SystemNamespace = "yumme-system"
	// KubeSystemNamespace 仅允许只读观察集群内置 Traefik 入口网关，不暴露其他系统 Pod。
	KubeSystemNamespace = "kube-system"
	// TraefikLabelSelector 约束 kube-system 中仅观察 Traefik 入口组件。
	TraefikLabelSelector = "app.kubernetes.io/name=traefik"

	// SystemComponentLimit 限制单次心跳携带的系统组件 Pod 条数上限。
	SystemComponentLimit = 64
	// SystemLogMaxBytes 限制单次系统组件日志返回上限（128 KiB，远低于 1 MiB 流帧限制）。
	SystemLogMaxBytes = 128 << 10
	// SystemLogDefaultTailLines 默认拉取尾部日志行数。
	SystemLogDefaultTailLines = 200
	// SystemLogMaxTailLines 单次日志拉取允许的最大尾部行数。
	SystemLogMaxTailLines = 1000
)

var kubeNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)

// AllowedSystemNamespace 仅放行平台组件观测白名单命名空间。
func AllowedSystemNamespace(namespace string) bool {
	return namespace == SystemNamespace || namespace == KubeSystemNamespace
}

// ValidKubeObjectName 校验 Kubernetes Pod / Container 名称格式，防越界字符。
func ValidKubeObjectName(name string) bool {
	return len(name) > 0 && len(name) <= 253 && kubeNamePattern.MatchString(name)
}
