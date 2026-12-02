// Package clientip 解析 HTTP 请求的真实客户端来源地址，供频控等需要区分来源的
// 场景使用。只有 RemoteAddr 命中可信代理网段时才采信 X-Forwarded-For：自右向左
// 跳过可信代理地址，取第一个不可信地址作为客户端来源；未配置可信网段、直连、
// 头缺失或链路畸形时一律回退 RemoteAddr 对端地址，绝不采信客户端可直接伪造的头。
// 解析结果只允许进入限流键等非鉴权决策，不参与身份与授权判断。
package clientip

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

// Resolver 保存可信代理网段；nil 或未配置任何网段等价于"没有可信代理"。
type Resolver struct {
	trusted []*net.IPNet
}

// NewResolver 解析 CIDR 可信网段列表；条目允许内嵌逗号分隔（环境变量与
// GetStringSlice 的空白切分语义差异兜底），空白项跳过，非法网段返回错误——
// 调用方应启动失败，不允许带病运行。
func NewResolver(cidrs []string) (*Resolver, error) {
	resolver := &Resolver{}
	for _, cidr := range cidrs {
		for _, part := range strings.Split(cidr, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			_, network, err := net.ParseCIDR(part)
			if err != nil {
				return nil, err
			}
			// 前缀长度为 0 等于信任整个地址族；且 IPv4 网段不包含 IPv6 地址，
			// 只配一族时直连者还能用另一族的字面量指定限流键。可信网段只应列代理自身。
			if ones, _ := network.Mask.Size(); ones == 0 {
				return nil, fmt.Errorf("可信代理网段 %q 的前缀长度为 0，等于信任所有来源", part)
			}
			resolver.trusted = append(resolver.trusted, network)
		}
	}
	return resolver, nil
}

// FromRequest 返回请求来源地址：可信代理链路下为 X-Forwarded-For 右起第一个
// 不可信地址，否则为 RemoteAddr 的主机部分（不含端口）。
func (r *Resolver) FromRequest(request *http.Request) string {
	// 代理可能把地址追加成独立的头行（如 HAProxy 的 option forwardfor），Header.Get 只返回
	// 第一行，那一行恰是客户端自带的。按 RFC 9110 把全部行合并成一条链，右起第一个元素
	// 才来自最后一行，也就是离控制面最近的可信代理追加的值。
	return r.Resolve(request.RemoteAddr, strings.Join(request.Header.Values("X-Forwarded-For"), ","))
}

// Resolve 是 FromRequest 的纯函数形态，便于测试与跨端点复用。
func (r *Resolver) Resolve(remoteAddr, forwardedFor string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	if r == nil || len(r.trusted) == 0 {
		return host
	}
	peer := net.ParseIP(host)
	if peer == nil || !r.trustedOf(peer) {
		// 直连或对端不在可信网段：转发链由请求方自带，整体忽略。
		return host
	}
	if strings.TrimSpace(forwardedFor) == "" {
		// 可信代理未携带转发链，回退对端（代理）地址计数，不比无配置更差。
		return host
	}
	elements := strings.Split(forwardedFor, ",")
	for i := len(elements) - 1; i >= 0; i-- {
		value := strings.TrimSpace(elements[i])
		ip := net.ParseIP(value)
		if ip == nil {
			// 链路出现畸形值，保守回退对端地址。
			return host
		}
		if !r.trustedOf(ip) {
			// 规范化后返回，避免同一地址的不同写法（IPv4 映射、大小写）变成不同的限流键。
			return ip.String()
		}
	}
	// 全链可信（发起方本身位于可信网段内），回退对端地址。
	return host
}

func (r *Resolver) trustedOf(ip net.IP) bool {
	for _, network := range r.trusted {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}
