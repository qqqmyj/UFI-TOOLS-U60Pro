package smsforward

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// ipv4DNSResolver 与 timesync 相同策略：强制走可达 IPv4 公共 DNS，
// 绕开中兴设备换卡/固件导致的 /etc/resolv.conf 损坏
// （现象：curl: (6) Could not resolve host: oapi.dingtalk.com）。
var ipv4DNSResolver = &net.Resolver{
	PreferGo: true,
	Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: 5 * time.Second}
		var lastErr error
		for _, dns := range []string{"223.5.5.5:53", "119.29.29.29:53", "8.8.8.8:53"} {
			c, err := d.DialContext(ctx, "udp4", dns)
			if err == nil {
				return c, nil
			}
			lastErr = err
		}
		return nil, lastErr
	},
}

// resilientHTTPClient 返回带自定义 DNS + 强制 IPv4 拨号的 HTTP 客户端。
// 用于钉钉 / CURL 转发：系统 DNS 坏掉时仍可能发出请求。
func resilientHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	base := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			// 已是 IP 则直接拨
			if ip := net.ParseIP(host); ip != nil {
				return base.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port))
			}
			// 先用自带 IPv4 DNS 解析
			lctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			addrs, err := ipv4DNSResolver.LookupIP(lctx, "ip4", host)
			cancel()
			if err == nil && len(addrs) > 0 {
				var last error
				for _, a := range addrs {
					c, e := base.DialContext(ctx, "tcp4", net.JoinHostPort(a.String(), port))
					if e == nil {
						return c, nil
					}
					last = e
				}
				if last != nil {
					return nil, fmt.Errorf("dial %s after resolve: %w", host, last)
				}
			}
			// 回退系统解析（有时公共 DNS 也被墙，但系统 DNS 偶发可用）
			if c, e := base.DialContext(ctx, "tcp4", addr); e == nil {
				return c, nil
			}
			if err != nil {
				return nil, fmt.Errorf("resolve %s via public DNS failed (system DNS often broken on this device): %w", host, err)
			}
			return nil, fmt.Errorf("resolve %s: no A record", host)
		},
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}
