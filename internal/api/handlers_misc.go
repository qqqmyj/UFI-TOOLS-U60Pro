package api

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/util"
)

// 杂项接口集合：与设备版本、设备 ID、昵称、调试日志、屏幕常亮、资源服务器、协议同意等相关。

// handleVersionInfo: GET /api/version_info (公开)
//
// 前端启动时立即调用，用于显示 app 版本、设备型号、昵称、是否已同意用户协议。
func (h *Deps) handleVersionInfo(w http.ResponseWriter, r *http.Request) {
	accept := h.Store.GetDefault("accept_terms", "false")
	writeJSON(w, http.StatusOK, map[string]any{
		"app_ver":      AppVersion,
		"app_ver_code": AppVersionCode,
		"model":        h.deviceModel(),
		"nickname":     h.Cfg.Nickname,
		"accept_terms": accept,
	})
}

// handleServiceWorker: GET /service-worker.js (公开)
//
// 把 SW 里的 __SW_VERSION__ 占位符替换成构建注入的 AppVersionCode，
// 使缓存名(CACHE_NAME)随每次构建自动变化 —— 发版无需手动改版本号，
// 新二进制上线即触发浏览器更新 SW 并清理旧缓存。
func (h *Deps) handleServiceWorker(w http.ResponseWriter, r *http.Request) {
	if h.WebFS == nil {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(h.WebFS, "service-worker.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	out := strings.ReplaceAll(string(data), "__SW_VERSION__", AppVersionCode)
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	// SW 文件本身不走缓存，保证每次都拿到最新版本号（浏览器默认也会重新校验）。
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Service-Worker-Allowed", "/")
	_, _ = w.Write([]byte(out))
}

// handleSELinux: GET /api/SELinux (公开)
//
// UFI-TOOLS 原项目用 `getenforce` 输出（Enforcing / Permissive / Disabled）。
// OpenWrt（U60Pro）默认没有 SELinux，返回 Disabled。
func (h *Deps) handleSELinux(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"selinux": "Disabled",
	})
}

// handleAcceptTerms: POST /api/accept_terms (需鉴权)
//
// 把"已同意"标记落地，前端再调 version_info 时返回 accept_terms=true。
func (h *Deps) handleAcceptTerms(w http.ResponseWriter, r *http.Request) {
	if err := h.Store.Set("accept_terms", "true"); err != nil {
		writeError(w, "save failed")
		return
	}
	writeOK(w)
}

// handleDeviceID: GET /api/device_id (需鉴权)
//
// 返回设备唯一 ID（UUID v4），首次访问时生成并落地。
func (h *Deps) handleDeviceID(w http.ResponseWriter, r *http.Request) {
	id, ok := h.Store.Get("device_id")
	if !ok || strings.TrimSpace(id) == "" {
		id = util.NewUUID()
		if err := h.Store.Set("device_id", id); err != nil {
			log.Warn("save device_id failed", "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"device_id": id,
	})
}

// handleSetNickname: POST /api/set_nickname (需鉴权)
//
// 请求体：{"nickname":"..."}（≤255 字符）
func (h *Deps) handleSetNickname(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Nickname string `json:"nickname"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	nick := strings.TrimSpace(body.Nickname)
	if nick == "" {
		writeError(w, "empty nickname")
		return
	}
	if len(nick) > 255 {
		writeError(w, "nickname too long")
		return
	}
	h.Cfg.Nickname = nick
	if err := h.Cfg.Save(); err != nil {
		writeError(w, "save failed")
		return
	}
	writeOK(w)
}

// handleGetLogStatus: GET /api/get_log_status (需鉴权)
//
// 响应：{"result":"0"/"1"} 与 UFI-TOOLS 习惯保持一致。
func (h *Deps) handleGetLogStatus(w http.ResponseWriter, r *http.Request) {
	v := h.Store.GetDefault("log_status", "0")
	writeJSON(w, http.StatusOK, map[string]any{
		"result": v,
	})
}

// handleSetLogStatus: POST /api/set_log_status (需鉴权)
//
// 切换 Go 进程的 slog 输出级别 (debug <-> info), 即时生效。
// 字段名 debug_log_enabled 与原 UFI-TOOLS Android 项目保持一致 (configModule.kt::set_log_status)，
// 同时兼容历史的 {"status":"0"/"1"} 形式。
//
// 持久化到 SQLite key log_status ("0"|"1"), 进程重启后由 main 还原级别。
func (h *Deps) handleSetLogStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DebugLogEnabled *bool   `json:"debug_log_enabled"`
		Status          *string `json:"status"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}

	var enabled bool
	switch {
	case body.DebugLogEnabled != nil:
		enabled = *body.DebugLogEnabled
	case body.Status != nil:
		s := strings.TrimSpace(*body.Status)
		if s != "0" && s != "1" {
			writeError(w, "status must be 0 or 1")
			return
		}
		enabled = s == "1"
	default:
		writeError(w, "missing debug_log_enabled or status")
		return
	}

	s := "0"
	if enabled {
		s = "1"
	}
	if err := h.Store.Set("log_status", s); err != nil {
		writeError(w, "save failed")
		return
	}
	if enabled {
		log.SetLevel("debug")
		log.Info("debug logging enabled via /api/set_log_status", "ip", clientIP(r))
	} else {
		log.Info("debug logging disabled via /api/set_log_status", "ip", clientIP(r))
		log.SetLevel("info")
	}
	writeOK(w)
}

// handleSetWakelockStatus: POST /api/set_wakelock_status (需鉴权)
//
// UFI-TOOLS 在 Android 上用 WakeLock 保持屏幕亮起；OpenWrt 上无对应概念。
// 这里只把字段持久化（"lock"/"unlock"），实际不做任何事。
func (h *Deps) handleSetWakelockStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	s := strings.TrimSpace(body.Status)
	if s != "lock" && s != "unlock" {
		writeError(w, "status must be lock or unlock")
		return
	}
	if err := h.Store.Set("wakelock_status", s); err != nil {
		writeError(w, "save failed")
		return
	}
	writeOK(w)
}

// handleGetResServer: GET /api/get_res_server (需鉴权)
func (h *Deps) handleGetResServer(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"res_server": h.Cfg.ResServerURL,
	})
}

// handleSetResServer: POST /api/set_res_server (需鉴权)
//
// 请求体：{"res_server":"https://..."}
func (h *Deps) handleSetResServer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ResServer string `json:"res_server"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	u := strings.TrimSpace(body.ResServer)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		writeError(w, "res_server must start with http:// or https://")
		return
	}
	h.Cfg.ResServerURL = u
	if err := h.Cfg.Save(); err != nil {
		writeError(w, "save failed")
		return
	}
	writeOK(w)
}

// modelAlias 把 SoC 内部代号映射成用户感知的商品友好名。
// 与前端 requests.js 的 DEVICE_MODEL_ALIAS 保持一致；后端直接返回友好名，
// 只有在没有对应映射时才原样返回原始型号。键统一用大写匹配。
var modelAlias = map[string]string{
	"MU5250": "U60Pro",
}

// friendlyModel 把原始型号（如 "MU5250"）转成友好名（如 "U60Pro"）；无映射原样返回。
func friendlyModel(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	if f, ok := modelAlias[strings.ToUpper(raw)]; ok {
		return f
	}
	return raw
}

// deviceModel 返回当前设备型号（已映射成商品友好名，无映射则原始型号）。
//
// 原始型号优先级：
//  1. store 中用户/进程显式设置的 device_model（如果有）；
//  2. uci `zwrt_tr069.DeviceInfo.ModelName`（通过 collector.UCIDeviceInfo 读取）；
//  3. DeviceModelDefault 占位（"U60Pro"）。
//
// 最终统一过 friendlyModel：后端直接返回 "U60Pro"，不再完全依赖前端替换显示。
func (h *Deps) deviceModel() string {
	raw := DeviceModelDefault
	if m := strings.TrimSpace(h.Store.GetDefault("device_model", "")); m != "" {
		raw = m
	} else if h.Collector != nil {
		if uciInfo := h.Collector.UCIDeviceInfo(); uciInfo != nil {
			if v, ok := uciInfo["device_model"]; ok {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					raw = strings.TrimSpace(s)
				}
			}
		}
	}
	return friendlyModel(raw)
}
