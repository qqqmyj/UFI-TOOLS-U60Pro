package api

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/device"
)

// 日志定时清除: 按配置的间隔(小时)清空 daemon 日志文件。默认关闭。
const (
	logClearEnabledKey  = "log_clear_enabled"
	logClearIntervalKey = "log_clear_interval_hours"
	daemonLogPath       = "/data/ufi-tools/ufi-tools-u60pro.log"
	defaultLogClearHour = 6
)

func (h *Deps) logClearEnabled() bool {
	if h.Store != nil {
		return h.Store.ConfigGetDefault(logClearEnabledKey, "0") == "1"
	}
	return false
}

func (h *Deps) logClearIntervalHours() int {
	if h.Store != nil {
		if v, err := strconv.Atoi(h.Store.ConfigGetDefault(logClearIntervalKey, "")); err == nil && v > 0 {
			return v
		}
	}
	return defaultLogClearHour
}

// StartLogCleaner 后台定时清空 daemon 日志。
//
// 每 1 小时 tick 一次并累加计数(tick 走单调时钟, 不受校时拨钟影响); 累计小时 >= 配置间隔就清空并
// 归零。关闭时计数清零。os.Truncate 把文件截断为 0, daemon 的 append 句柄会从头继续写, 不受影响。
func (h *Deps) StartLogCleaner(ctx context.Context) {
	go func() {
		t := time.NewTicker(1 * time.Hour)
		defer t.Stop()
		hours := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !h.logClearEnabled() {
					hours = 0
					continue
				}
				hours++
				if hours >= h.logClearIntervalHours() {
					_ = os.Truncate(daemonLogPath, 0)
					hours = 0
				}
			}
		}
	}()
}

// handleLogClearGet: GET /api/log_clear —— 返回开关与间隔。
func (h *Deps) handleLogClearGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"success":        true,
		"enabled":        h.logClearEnabled(),
		"interval_hours": h.logClearIntervalHours(),
	})
}

// handleLogClearPost: POST /api/log_clear
// body: {"enabled":bool, "interval_hours":int, "clear_now":bool,
// "clear_qci_ambr":bool} —— 全部可选。
func (h *Deps) handleLogClearPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled       *bool `json:"enabled"`
		IntervalHours *int  `json:"interval_hours"`
		ClearNow      bool  `json:"clear_now"`
		ClearQCIAMBR  bool  `json:"clear_qci_ambr"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "invalid request body"})
		return
	}
	if h.Store != nil {
		if body.Enabled != nil {
			v := "0"
			if *body.Enabled {
				v = "1"
			}
			if e := h.Store.ConfigSet(logClearEnabledKey, v); e != nil {
				writeJSON(w, http.StatusOK, map[string]any{"success": false, "error": e.Error()})
				return
			}
		}
		if body.IntervalHours != nil && *body.IntervalHours > 0 {
			_ = h.Store.ConfigSet(logClearIntervalKey, strconv.Itoa(*body.IntervalHours))
		}
	}
	if body.ClearNow {
		_ = os.Truncate(daemonLogPath, 0)
	}
	response := map[string]any{
		"success":        true,
		"enabled":        h.logClearEnabled(),
		"interval_hours": h.logClearIntervalHours(),
	}
	if body.ClearQCIAMBR {
		result, err := device.ClearKeyLogCache()
		if h.Collector != nil {
			h.Collector.InvalidateKeyLogMetrics()
		}
		response["cleared_files"] = result.Files
		response["cleared_bytes"] = result.Bytes
		if err != nil {
			response["success"] = false
			response["error"] = err.Error()
		}
	}
	writeJSON(w, http.StatusOK, response)
}
