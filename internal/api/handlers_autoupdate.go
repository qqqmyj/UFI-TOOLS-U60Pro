package api

import (
	"net/http"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/activity"
)

// 后台静默自动升级的配置接口.
//
//	GET  /api/auto_update/config
//	  → {enabled, idle_window_min, last_attempted, last_installed,
//	     idle_seconds, idle_threshold_seconds}
//	POST /api/auto_update/config   body 字段可选: enabled / idle_window_min
//	  → 写入持久化, 返回更新后的 config
//
// 设计上是 "开发者菜单" 入口, 普通用户不需要看. 但接口本身仍走 auth 中间件.

// handleAutoUpdateCheckNow: POST /api/auto_update/check_now
//
// 立即向中央服务器查一次更新(手动触发 + 诊断), 返回当前/最新版本、是否可更新、
// 服务器是否可达、错误。若发现新版本则后台触发安装(跳过启动冷却/去重, 仍尊重开关与空闲窗口)。
func (h *Deps) handleAutoUpdateCheckNow(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeError(w, "plugin manager unavailable")
		return
	}
	res := h.Plugin.CheckUpdateNow()
	res["result"] = "success"
	writeJSON(w, http.StatusOK, res)
}

// handleAutoUpdateConfigGet 返回当前配置 + 状态.
// idle_seconds / idle_threshold_seconds 给前端方便地展示
// "再过多少秒就能装" 的进度提示.
func (h *Deps) handleAutoUpdateConfigGet(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeError(w, "plugin manager unavailable")
		return
	}
	idleMin := h.Plugin.AutoUpdateIdleMin()
	writeJSON(w, http.StatusOK, map[string]any{
		"result":                 "success",
		"enabled":                h.Plugin.AutoUpdateEnabled(),
		"idle_window_min":        idleMin,
		"last_attempted":         h.Plugin.LastAttemptedVersion(),
		"last_installed":         h.Plugin.LastInstalledVersion(),
		"idle_seconds":           int(activity.IdleDuration().Seconds()),
		"idle_threshold_seconds": idleMin * 60,
	})
}

// handleAutoUpdateConfigPost 部分更新配置.
// 仅显式出现的字段会被写入; 其它字段维持原值. 这样前端可以只发想改的部分.
func (h *Deps) handleAutoUpdateConfigPost(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeError(w, "plugin manager unavailable")
		return
	}
	// 用指针字段区分"未传"与"传了 false/0".
	var body struct {
		Enabled       *bool `json:"enabled"`
		IdleWindowMin *int  `json:"idle_window_min"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}

	if body.Enabled != nil {
		if err := h.Plugin.SetAutoUpdateEnabled(*body.Enabled); err != nil {
			writeError(w, "save enabled: "+err.Error())
			return
		}
	}
	if body.IdleWindowMin != nil {
		// 限定合理范围, 避免有人设成 0 或几千分钟造成奇怪行为.
		n := *body.IdleWindowMin
		if n < 1 {
			n = 1
		}
		if n > 24*60 {
			n = 24 * 60
		}
		if err := h.Plugin.SetAutoUpdateIdleMin(n); err != nil {
			writeError(w, "save idle_window_min: "+err.Error())
			return
		}
	}

	// 返回写后的最新值, 前端不需要再 GET 一次.
	idleMin := h.Plugin.AutoUpdateIdleMin()
	writeJSON(w, http.StatusOK, map[string]any{
		"result":                 "success",
		"enabled":                h.Plugin.AutoUpdateEnabled(),
		"idle_window_min":        idleMin,
		"last_attempted":         h.Plugin.LastAttemptedVersion(),
		"last_installed":         h.Plugin.LastInstalledVersion(),
		"idle_seconds":           int(activity.IdleDuration().Seconds()),
		"idle_threshold_seconds": idleMin * 60,
		"saved_at":               time.Now().Unix(),
	})
}
