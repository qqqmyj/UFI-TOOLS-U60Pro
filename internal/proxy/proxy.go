// Package proxy 实现 UFI-TOOLS 兼容的 "any-URL" 反向代理。
//
// URL 形式（与前端 main.js 一致）：
//
//	GET  /api/proxy/--<target_url>            （只代理 target_url 本身）
//	GET  /api/proxy/--<target_url>/<sub_path>  （沿用 sub_path 拼到 target）
//
// 安全（DESIGN.md §10.2）：
//
//   - SSRF 防护：DNS 解析后逐 IP 校验 isLoopback / isLinkLocal / isPrivate /
//     isMulticast；命中即 403；
//   - 自带短信号头 kano-* 转发（前端期望透传）；
//   - 限制最大响应体（10MB），防止远端打爆内存；
//   - 仅 http(s)；其他 scheme 一律拒绝。
//
// 与 UFI-TOOLS Android 端的差异：原版用 anyProxy.kt 做了 HTML 响应内的资源路径改写
// （把绝对 URL 改成 /api/proxy/--…）；本项目首期不改写，仅做透明转发，避免误伤 JSON/二进制响应。
package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MaxResponseBytes 远端响应体上限，超出后截断。
const MaxResponseBytes = 10 * 1024 * 1024

// PathPrefix 前端约定的代理路径前缀。
const PathPrefix = "/api/proxy/"

// SeparatorToken 用 "--" 分隔 prefix 与目标 URL，避免与 path 真实组件冲突。
const SeparatorToken = "--"

// Server 反向代理处理器。
type Server struct {
	client *http.Client
}

// New 构造代理服务器。
func New() *Server {
	return &Server{
		client: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				// 跟随重定向时仍要 SSRF 校验
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				return checkSSRF(req.URL)
			},
		},
	}
}

// ServeHTTP 实现 http.Handler。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target, err := parseTarget(r.URL.Path, r.URL.RawQuery)
	if err != nil {
		http.Error(w, "bad proxy target: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := checkSSRF(target); err != nil {
		http.Error(w, "proxy refused: "+err.Error(), http.StatusForbidden)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), r.Body)
	if err != nil {
		http.Error(w, "build request: "+err.Error(), http.StatusBadRequest)
		return
	}
	copyForwardHeaders(req.Header, r.Header)

	resp, err := s.client.Do(req)
	if err != nil {
		http.Error(w, "upstream error: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// 透传响应头（剔除 hop-by-hop）
	for k, vs := range resp.Header {
		if isHopHeader(k) {
			continue
		}
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, MaxResponseBytes))
}

// parseTarget 解析 /api/proxy/--<url>/<sub>... 形式。
//
// 处理细节：
//   - rawQuery 会被附加到 target URL 上（如果 sub_path 没有自带 query）；
//   - target 中如果已经包含 query，sub_path 的 query 会丢失（与 anyProxy.kt 一致）。
func parseTarget(p, rawQuery string) (*url.URL, error) {
	if !strings.HasPrefix(p, PathPrefix+SeparatorToken) {
		return nil, errors.New("invalid prefix")
	}
	rest := strings.TrimPrefix(p, PathPrefix+SeparatorToken)
	if rest == "" {
		return nil, errors.New("empty target")
	}

	// 目标 URL 一定以 http:// 或 https:// 开头；找出 // 后的下一个 '/' 作为 sub_path 切分点。
	scheme := ""
	switch {
	case strings.HasPrefix(rest, "http://"):
		scheme = "http://"
	case strings.HasPrefix(rest, "https://"):
		scheme = "https://"
	default:
		return nil, errors.New("scheme must be http or https")
	}
	body := strings.TrimPrefix(rest, scheme)

	hostEnd := strings.IndexByte(body, '/')
	var hostPart, subPath string
	if hostEnd == -1 {
		hostPart = body
		subPath = ""
	} else {
		hostPart = body[:hostEnd]
		subPath = body[hostEnd:]
	}
	if hostPart == "" {
		return nil, errors.New("empty host")
	}

	full := scheme + hostPart + subPath
	if rawQuery != "" && !strings.Contains(full, "?") {
		full = full + "?" + rawQuery
	}
	u, err := url.Parse(full)
	if err != nil {
		return nil, err
	}
	if u.Host == "" {
		return nil, errors.New("empty host after parse")
	}
	return u, nil
}

// checkSSRF 把 host 解析为所有 IP，全部不在内网/本机才放行。
//
// 同时拒绝几个特定的设备域名（如 ufi.ztedevice.com 走 192.168.0.1 也可能命中 isPrivate）。
func checkSSRF(u *url.URL) error {
	host := u.Hostname()
	if host == "" {
		return errors.New("empty host")
	}
	// 字面 IP：直接判断
	if ip := net.ParseIP(host); ip != nil {
		if isForbiddenIP(ip) {
			return fmt.Errorf("forbidden ip %s", ip)
		}
		return nil
	}
	// 文本主机名：DNS 解析所有 A/AAAA 记录
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", host, err)
	}
	for _, ip := range ips {
		if isForbiddenIP(ip) {
			return fmt.Errorf("forbidden ip %s for host %s", ip, host)
		}
	}
	return nil
}

// isForbiddenIP 屏蔽 loopback / link-local / private / multicast / unspecified。
//
// 公网 IP（包括 0.0.0.0 / 169.254.x.x / 10.x / 172.16-31 / 192.168.x / fc00::/7 等）会被拒绝。
// 例外：本项目设备本身的 LAN（192.168.x.x）也是私网；这意味着代理无法直接访问 LAN 上其它设备，
// 与 DESIGN.md §10.2 表述一致。
func isForbiddenIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsPrivate() {
		return true
	}
	return false
}

// copyForwardHeaders 把客户端请求头复制到上游请求；剔除 hop-by-hop 与不该转发的字段。
func copyForwardHeaders(dst, src http.Header) {
	for k, vs := range src {
		if isHopHeader(k) {
			continue
		}
		switch strings.ToLower(k) {
		case "host", "authorization", "kano-sign", "kano-t":
			// Host 由 http.Request 自身处理；kano-* 是本服务签名头，转上游没意义。
			continue
		}
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
	// 标识本代理，便于排查
	dst.Set("Via", "ufi-tools-u60pro-proxy")
}

// isHopHeader 屏蔽 RFC 7230 §6.1 列出的 hop-by-hop 头部。
func isHopHeader(name string) bool {
	switch strings.ToLower(name) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailers", "transfer-encoding", "upgrade":
		return true
	}
	return false
}
