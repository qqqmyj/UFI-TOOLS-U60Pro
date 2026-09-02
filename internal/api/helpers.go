package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const maxPooledJSONBuffer = 64 << 10

type pooledJSONEncoder struct {
	buf     bytes.Buffer
	encoder *json.Encoder
}

var jsonEncoderPool = sync.Pool{
	New: func() any {
		pooled := new(pooledJSONEncoder)
		pooled.encoder = json.NewEncoder(&pooled.buf)
		return pooled
	},
}

// writeJSON 先在复用缓冲区中完成编码，再带 Content-Length 一次写出。
// 这既避免小响应反复分配编码缓冲，也避免略大于 net/http 自动缓冲阈值时切到 chunked。
func writeJSON(w http.ResponseWriter, status int, v any) {
	pooled := jsonEncoderPool.Get().(*pooledJSONEncoder)
	pooled.buf.Reset()
	if err := pooled.encoder.Encode(v); err != nil {
		if pooled.buf.Cap() <= maxPooledJSONBuffer {
			jsonEncoderPool.Put(pooled)
		}
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(pooled.buf.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(pooled.buf.Bytes())

	if pooled.buf.Cap() <= maxPooledJSONBuffer {
		jsonEncoderPool.Put(pooled)
	}
}

// writeOK 是常见 {"result":"success"} 响应。
func writeOK(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{"result": "success"})
}

// writeError 写 {result:failed, error:<msg>}，HTTP 状态由调用方控制（默认 200，与 UFI-TOOLS 行为一致）。
func writeError(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"result": "failed",
		"error":  msg,
	})
}

// firstNonEmpty 在 params 中按 keys 顺序取第一个非空 (TrimSpace 后)的值。
// 命名常见于 DHCP/DNS 等多别名字段 (dns1/lan_dns1 等)。
func firstNonEmpty(params map[string]string, keys ...string) string {
	for _, k := range keys {
		if v, ok := params[k]; ok {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// readJSON 解析请求体到 out。空 body 也算成功（out 不会被填充）。
func readJSON(r *http.Request, out any) error {
	if r.Body == nil {
		return nil
	}
	buf, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(buf) == 0 {
		return nil
	}
	return json.Unmarshal(buf, out)
}

// clientIP 从 r.RemoteAddr 提取去掉端口后的客户端 IP。
// 如果发现 X-Forwarded-For（虽然不推荐用），取第一个。
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i >= 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// atoiOrDefault 解析数字字符串,失败或为空时返回 def。
func atoiOrDefault(s string, def int) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// splitNonEmpty 按 sep 切分, 丢弃空段并 trim 每个非空段。
func splitNonEmpty(s, sep string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, sep)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func cmdWants(cmd string, targets ...string) bool {
	if cmd == "" {
		return true
	}
	for _, part := range strings.Split(cmd, ",") {
		part = strings.TrimSpace(part)
		for _, t := range targets {
			if part == t {
				return true
			}
		}
	}
	return false
}
