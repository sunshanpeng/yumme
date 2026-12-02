package clientip

import (
	"net/http"
	"testing"
)

// 解析规则逐分支验证：未配置回退、直连忽略转发链、可信链路取右起第一个不可信
// 地址、畸形与全可信保守回退。任何分支都不得让客户端可伪造的头越过可信网段约束。
func TestResolve(t *testing.T) {
	resolver, err := NewResolver([]string{"10.0.0.0/8", "  ", "192.168.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewResolver([]string{"not-a-cidr"}); err == nil {
		t.Fatal("非法网段必须报错")
	}
	// 环境变量形态：单条目内嵌逗号分隔必须可用。
	comma, err := NewResolver([]string{"10.0.0.0/8,192.168.0.0/16"})
	if err != nil || comma.Resolve("10.1.2.3:1", "203.0.113.9") != "203.0.113.9" {
		t.Fatalf("逗号分隔网段=%v err=%v", comma, err)
	}
	cases := []struct {
		name         string
		resolver     *Resolver
		remoteAddr   string
		forwardedFor string
		expect       string
	}{
		{"未配置可信网段时忽略转发头", nil, "203.0.113.7:4432", "9.9.9.9", "203.0.113.7"},
		{"零值解析器等价未配置", &Resolver{}, "203.0.113.7:4432", "9.9.9.9", "203.0.113.7"},
		{"直连客户端忽略自带转发头", resolver, "203.0.113.7:4432", "9.9.9.9", "203.0.113.7"},
		{"单级代理取转发链客户端", resolver, "10.1.2.3:5000", "203.0.113.7", "203.0.113.7"},
		{"多级代理右起跳过可信取首个不可信", resolver, "10.1.2.3:5000", "203.0.113.7, 192.168.5.6, 10.1.2.3", "203.0.113.7"},
		{"转发链混入不可信中间层即取该层", resolver, "10.1.2.3:5000", "8.8.8.8, 203.0.113.7, 10.1.2.3", "203.0.113.7"},
		{"畸形链路回退对端", resolver, "10.1.2.3:5000", "not-an-ip, 10.1.2.3", "10.1.2.3"},
		{"全可信链路回退对端", resolver, "10.1.2.3:5000", "10.9.9.9, 10.1.2.3", "10.1.2.3"},
		{"代理未携带转发头回退对端", resolver, "10.1.2.3:5000", "", "10.1.2.3"},
		{"IPv6 客户端正常解析", resolver, "10.1.2.3:5000", "2001:db8::7, 10.1.2.3", "2001:db8::7"},
		{"非 IP 对端回退原值", resolver, "unix-socket", "203.0.113.7", "unix-socket"},
		{"带端口的元素视为畸形回退对端", resolver, "10.1.2.3:5000", "203.0.113.7:8080", "10.1.2.3"},
		{"带区域标识的 IPv6 视为畸形回退对端", resolver, "10.1.2.3:5000", "fe80::1%eth0", "10.1.2.3"},
		// 同一地址的不同写法必须得到同一个限流键。
		{"IPv4 映射的 IPv6 写法规范化", resolver, "10.1.2.3:5000", "::ffff:203.0.113.7", "203.0.113.7"},
		{"IPv6 大小写与展开写法规范化", resolver, "10.1.2.3:5000", "2001:0DB8:0:0:0:0:0:7", "2001:db8::7"},
	}
	for _, item := range cases {
		if got := item.resolver.Resolve(item.remoteAddr, item.forwardedFor); got != item.expect {
			t.Fatalf("%s: got=%q expect=%q", item.name, got, item.expect)
		}
	}
}

// 有的代理（如 HAProxy 的 option forwardfor）把对端地址追加成独立的头行。net/http 的
// Header.Get 只返回第一行，而第一行恰是客户端自带的；必须把全部行合并成一条链，
// 才能取到最后一行里可信代理追加的地址。
func TestFromRequestJoinsEveryForwardedForLine(t *testing.T) {
	resolver, err := NewResolver([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	request := &http.Request{RemoteAddr: "10.1.2.3:5000", Header: http.Header{}}
	request.Header.Add("X-Forwarded-For", "198.51.100.77") // 客户端自带
	request.Header.Add("X-Forwarded-For", "203.0.113.7")   // 代理追加
	if got := resolver.FromRequest(request); got != "203.0.113.7" {
		t.Fatalf("多行转发头应取最后一行追加的地址: got=%q", got)
	}
	// 单行形态保持不变。
	single := &http.Request{RemoteAddr: "10.1.2.3:5000", Header: http.Header{}}
	single.Header.Set("X-Forwarded-For", "198.51.100.77, 203.0.113.7")
	if got := resolver.FromRequest(single); got != "203.0.113.7" {
		t.Fatalf("单行转发头: got=%q", got)
	}
	// 对端不可信时整体忽略，多行也一样。
	direct := &http.Request{RemoteAddr: "203.0.113.9:1", Header: http.Header{}}
	direct.Header.Add("X-Forwarded-For", "1.1.1.1")
	direct.Header.Add("X-Forwarded-For", "2.2.2.2")
	if got := resolver.FromRequest(direct); got != "203.0.113.9" {
		t.Fatalf("不可信对端必须忽略转发头: got=%q", got)
	}
}

// 前缀长度为 0 的网段等于信任整个地址族，且 IPv4 网段不包含 IPv6 地址，只配一族时
// 直连者还能用另一族的字面量指定限流键，必须在启动时拒绝。
func TestNewResolverRejectsZeroPrefixNetworks(t *testing.T) {
	for _, cidr := range []string{"0.0.0.0/0", "::/0", "10.0.0.0/8,0.0.0.0/0"} {
		if _, err := NewResolver([]string{cidr}); err == nil {
			t.Errorf("%q 必须被拒绝", cidr)
		}
	}
	if _, err := NewResolver([]string{"10.0.0.1/32", "2001:db8::1/128"}); err != nil {
		t.Fatalf("只列代理自身地址必须可用: %v", err)
	}
}
