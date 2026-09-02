// handlers_ttyd.go - ttyd 终端管理接口.
//
// 这套接口替代原 UFI-TOOLS Android 项目里 /api/hasTTYD + iptables 控制端口的混合方案.
// U60Pro 直接由 Go 进程拉起 ttyd 子进程 (见 internal/ttyd/manager.go), 所以前端只需要:
//
//	GET  /api/hasTTYD?port=N  存活探测 (兼容旧前端, 直接 TCP Dial 本机端口)
//	GET  /api/ttyd/status     拉运行状态 + 上次错误原因
//	POST /api/ttyd/start      启动 (body: {port?: number})
//	POST /api/ttyd/stop       停止
package api

import (
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// handleHasTTYD: GET /api/hasTTYD?port=N
//
// 与原项目语义一致: 返回 {"code":"200","ip":"<host>:<port>"} 表示该端口可达.
// 不可达时 code 取 0 或具体的连接错误描述.
// 前端只用 code == "200" 这一条判断, 其它一律视为未启动.
func (h *Deps) handleHasTTYD(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("port")
	if q == "" {
		writeError(w, "missing port")
		return
	}
	port, err := strconv.Atoi(q)
	if err != nil || port <= 0 || port > 65535 {
		writeError(w, "invalid port")
		return
	}

	host := hostFromRequest(r)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	conn, dialErr := net.DialTimeout("tcp", addr, 800*time.Millisecond)
	if dialErr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"code":  "0",
			"ip":    host + ":" + strconv.Itoa(port),
			"error": dialErr.Error(),
		})
		return
	}
	_ = conn.Close()

	writeJSON(w, http.StatusOK, map[string]any{
		"code": "200",
		"ip":   host + ":" + strconv.Itoa(port),
	})
}

// handleTTYDStatus: GET /api/ttyd/status
func (h *Deps) handleTTYDStatus(w http.ResponseWriter, r *http.Request) {
	if h.TTYD == nil {
		writeError(w, "ttyd not initialized")
		return
	}
	s := h.TTYD.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"result":     "success",
		"running":    s.Running,
		"port":       s.Port,
		"pid":        s.PID,
		"started_at": s.StartedAt,
		"error":      s.Err,
	})
}

// handleTTYDStart: POST /api/ttyd/start
//
// body: {"port": 1146}  (port 缺省时复用 Manager.DefaultPort)
//
// 端口被占用 / 子进程立即崩溃 都会直接返回 error, 前端展示原因; 不做端口探测重试.
func (h *Deps) handleTTYDStart(w http.ResponseWriter, r *http.Request) {
	if h.TTYD == nil {
		writeError(w, "ttyd not initialized")
		return
	}
	var body struct {
		Port int `json:"port"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	// 永久启用: 先记住意图, 设备/程序重启后自动拉起(boot 读 ttyd_enabled)。
	if h.Store != nil {
		if err := h.Store.ConfigSet("ttyd_enabled", "1"); err != nil {
			log.Warn("save ttyd_enabled failed", "err", err)
		}
	}
	if err := h.TTYD.Start(body.Port); err != nil {
		log.Warn("ttyd start failed", "err", err, "port", body.Port)
		writeError(w, err.Error())
		return
	}
	writeOK(w)
}

// handleTTYDStop: POST /api/ttyd/stop
func (h *Deps) handleTTYDStop(w http.ResponseWriter, r *http.Request) {
	if h.TTYD == nil {
		writeError(w, "ttyd not initialized")
		return
	}
	// 永久禁用: 先记住意图(即使当前未运行/停止报错), 设备/程序重启后也不再自动拉起。
	if h.Store != nil {
		if err := h.Store.ConfigSet("ttyd_enabled", "0"); err != nil {
			log.Warn("save ttyd_enabled failed", "err", err)
		}
	}
	if err := h.TTYD.Stop(); err != nil {
		writeError(w, err.Error())
		return
	}
	writeOK(w)
}

// hostFromRequest 从 r.Host 截出主机名 (剥端口). 用作前端拼链接的 host 部分.
// X-Forwarded-Host 在反代场景下优先.
func hostFromRequest(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-Host"); v != "" {
		if h, _, err := net.SplitHostPort(v); err == nil {
			return h
		}
		return v
	}
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		return h
	}
	return r.Host
}
