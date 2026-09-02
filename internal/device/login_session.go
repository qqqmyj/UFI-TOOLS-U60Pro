package device

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const loginSessionProbeTimeout = 2 * time.Second

// probeLoginSession 使用设备实际签发的 ubus_rpc_session 发起只读权限查询。
// RPC 返回明确的状态码时才判断有效/失效；网络或格式异常交给上层按未知状态处理。
func probeLoginSession(session string) (bool, error) {
	body, err := json.Marshal([]any{map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "call",
		"params": []any{
			session,
			"session",
			"access",
			map[string]any{
				"scope":    "ubus",
				"object":   "zwrt_web",
				"function": "webfunction_check",
			},
		},
	}})
	if err != nil {
		return false, fmt.Errorf("marshal login session probe: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), loginSessionProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1/ubus/", bytes.NewReader(body))
	if err != nil {
		return false, fmt.Errorf("build login session probe: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1")
	req.Header.Set("Referer", "http://127.0.0.1/")
	req.Header.Set("Z-Mode", "1")

	resp, err := (&http.Client{Timeout: loginSessionProbeTimeout}).Do(req)
	if err != nil {
		return false, fmt.Errorf("login session probe failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("login session probe status: %d", resp.StatusCode)
	}
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return false, fmt.Errorf("read login session probe: %w", err)
	}
	valid, known := parseLoginSessionProbe(responseBody)
	if !known {
		return false, fmt.Errorf("unrecognized login session probe response")
	}
	return valid, nil
}

func parseLoginSessionProbe(body []byte) (bool, bool) {
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return false, false
	}
	return loginSessionProbeResult(value)
}

func loginSessionProbeResult(value any) (bool, bool) {
	switch v := value.(type) {
	case map[string]any:
		if _, failed := v["error"]; failed {
			// ZTE 的 Web 角色可能无权调用 session.access，即使该会话本身仍有效。
			// JSON-RPC error 因此只能视为未知；明确的 ubus result 状态码才可判定。
			return false, false
		}
		if result, ok := v["result"]; ok {
			return loginSessionProbeResult(result)
		}
	case []any:
		if len(v) == 0 {
			return false, false
		}
		if code, ok := loginResultCode(v[0]); ok {
			return code == 0, true
		}
		for _, item := range v {
			if valid, known := loginSessionProbeResult(item); known {
				return valid, true
			}
		}
	}
	return false, false
}
