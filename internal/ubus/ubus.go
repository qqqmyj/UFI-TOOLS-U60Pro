// Package ubus 封装 OpenWrt `ubus call <service> <method> [params]` 命令调用。
//
// 接口设计：
//   - Call 把 ubus 返回的 JSON 反序列化为 map[string]any；
//   - 当 ubus 命令失败或非 Linux 环境下，Call **不**返回 Go error，
//     而是返回带 "error" 字段的 map（与原 G5ts 实现保持一致，方便上层链式判断）。
//   - 这样调用方 if _, hasErr := result["error"]; !hasErr { ... } 即可。
//   - CallBatch 使用 `ubus -` 批量模式在同一会话中执行多个调用。
package ubus

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/shell"
)

// DefaultTimeout 是单次 ubus call 的默认超时。
const DefaultTimeout = 10 * time.Second

// Client 是 ubus 客户端。所有 Call 共享同一个 timeout。
//
// 线程安全：无内部状态，可被多个 goroutine 共享。
type Client struct {
	Timeout time.Duration
}

// New 创建客户端。timeout<=0 时使用 DefaultTimeout。
func New(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Client{Timeout: timeout}
}

// Call 执行 `ubus call <service> <method> [params-json]`。
//
// params 为 nil 时省略 JSON 参数；非 nil 时序列化为 JSON 字符串传给 ubus。
// 返回值：
//   - 成功且输出是 JSON：解析后的 map；
//   - 成功但输出不是 JSON：{"result": "<原始输出>"}；
//   - 失败：{"error": "<错误信息>"}。
//
// 错误不会被记录到 log（避免噪音），由调用方决定是否要 warn。
func (c *Client) Call(service, method string, params map[string]any) map[string]any {
	if !shell.IsLinuxHost() {
		log.Debug("ubus skipped (non-linux)", "service", service, "method", method)
		return map[string]any{"error": "ubus not available on non-linux host"}
	}

	args := []string{"call", service, method}
	if params != nil {
		paramsJSON, err := json.Marshal(params)
		if err != nil {
			return map[string]any{"error": "marshal params: " + err.Error()}
		}
		args = append(args, string(paramsJSON))
	}

	out, err := shell.RunCombined(context.Background(), c.Timeout, "ubus", args...)
	if err != nil {
		// 把命令输出原样回传，便于调试
		body := strings.TrimSpace(string(out))
		if body == "" {
			body = err.Error()
		}
		return map[string]any{"error": body}
	}

	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		// 非 JSON 输出，原样包装
		return map[string]any{"result": strings.TrimSpace(string(out))}
	}
	return m
}

// BatchCall 描述一次 ubus 调用。
type BatchCall struct {
	ID      int
	Service string
	Method  string
	Params  map[string]any
}

// CallBatch 使用 `ubus -` 批量模式在同一会话中执行多个调用。
// 返回的 map 按 ID 索引，每个值为该调用的 ubus 返回结果。
func (c *Client) CallBatch(calls []BatchCall) map[int]map[string]any {
	result := make(map[int]map[string]any, len(calls))
	if !shell.IsLinuxHost() || len(calls) == 0 {
		return result
	}

	var buf bytes.Buffer
	for _, call := range calls {
		req := map[string]any{
			"jsonrpc": "2.0",
			"id":      call.ID,
			"method":  "call",
			"params":  []any{"00000000000000000000000000000000", call.Service, call.Method, call.Params},
		}
		if call.Params == nil {
			req["params"] = []any{"00000000000000000000000000000000", call.Service, call.Method}
		}
		line, _ := json.Marshal(req)
		buf.Write(line)
		buf.WriteByte('\n')
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(len(calls))*c.Timeout)
	defer cancel()

	out, err := shell.RunWithStdin(ctx, time.Duration(len(calls))*c.Timeout, buf.Bytes(), "ubus", "-")
	if err != nil {
		log.Warn("ubus batch failed", "err", err)
		return result
	}

	decoder := json.NewDecoder(bytes.NewReader(out))
	for decoder.More() {
		var resp struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if err := decoder.Decode(&resp); err != nil {
			break
		}
		var arr []json.RawMessage
		if err := json.Unmarshal(resp.Result, &arr); err != nil {
			continue
		}
		if len(arr) >= 2 {
			var m map[string]any
			if err := json.Unmarshal(arr[1], &m); err == nil {
				result[resp.ID] = m
			} else {
				result[resp.ID] = map[string]any{"raw": string(arr[1])}
			}
		}
	}
	return result
}

// HasError 是辅助判断 ubus 返回 map 是否带 "error" 字段。
func HasError(m map[string]any) bool {
	if m == nil {
		return true
	}
	_, ok := m["error"]
	return ok
}
