package kube

import (
	"fmt"
	"net/url"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// NewFromRESTConfig 仅使用调用者显式提供的受限凭据，不读取kubeconfig或环境默认集群。
// 安装凭据不允许执行本地插件，TLS必须验证；New保留显式客户端注入便于适配逻辑测试。
func NewFromRESTConfig(config *rest.Config, options Config) (*Adapter, error) {
	if config == nil {
		return nil, ErrInvalid
	}
	endpoint, err := url.Parse(config.Host)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || config.Insecure || config.ExecProvider != nil || config.AuthProvider != nil || config.Transport != nil || config.WrapTransport != nil || config.Proxy != nil || config.Dial != nil {
		return nil, fmt.Errorf("%w: 必须显式使用验证TLS的Kubernetes HTTPS受限凭据，禁止执行插件/自定义传输", ErrInvalid)
	}
	copy := rest.CopyConfig(config)
	copy.UserAgent = "yumme-worker-kube"
	if copy.Timeout == 0 {
		copy.Timeout = 30e9
	}
	client, err := kubernetes.NewForConfig(copy)
	if err != nil {
		return nil, err
	}
	// FollowLogs 长连接流若共用带 Timeout 的 http.Client，会被 net/http 在超时点强制中断，
	// 导致运行日志按固定周期断流重连并重复回放历史日志，或 Pod 模式长构建日志中途截断。
	// 流式客户端不设全局请求 Timeout，由调用方 ctx 控制生命周期。
	streamCopy := rest.CopyConfig(copy)
	streamCopy.Timeout = 0
	streamClient, err := kubernetes.NewForConfig(streamCopy)
	if err != nil {
		return nil, err
	}
	adapter, err := New(client, options)
	if err != nil {
		return nil, err
	}
	adapter.streamClient = streamClient
	return adapter, nil
}
