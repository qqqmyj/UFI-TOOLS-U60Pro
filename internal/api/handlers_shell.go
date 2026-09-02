package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/shell"
)

// handleRunShell: POST /api/run_shell (需鉴权)
//
// 兼容 minikano 生态浏览器插件的 runShellWithRoot(cmd, timeoutMs) 协议。
// 请求 body: {"cmd": "...", "timeout": <ms>}
// 响应 body: {"success": bool, "content": "<stdout+stderr>"}
//
// 说明：U60Pro 后端在 OpenWrt 上以 root 运行，要走到这里必须先过 auth 中间件
// (kano-t / kano-sign / X-Device-Token / Authorization)；未登录的访问根本进不来。
// 因此本接口不再二次限制可执行命令，由调用方（已登录的运维场景）负责传入安全的脚本。
// 仍保留 10 分钟硬上限，避免单次调用把 handler 卡死。
func (h *Deps) handleRunShell(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cmd     string `json:"cmd"`
		Timeout int    `json:"timeout"` // 毫秒, 0 走默认 30s
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"content": "bad request: " + err.Error(),
		})
		return
	}
	cmd := strings.TrimSpace(req.Cmd)
	if cmd == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"content": "empty cmd",
		})
		return
	}
	timeout := time.Duration(req.Timeout) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 10*time.Minute {
		timeout = 10 * time.Minute
	}

	out, err := shell.RunCombined(r.Context(), timeout, "sh", "-c", cmd)
	if err != nil {
		log.Debug("run_shell failed", "err", err)
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"content": string(out),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"content": string(out),
	})
}
