package api

import (
	"net/http"
	"strconv"
	"time"
)

// handleCellularUsage: GET /api/cellularUsage?startTime=&endTime=&method= (需鉴权)
//
// 优先用 Sampler 的历史数据 (后台 5min 采样 modem total_*_bytes 落盘):
//
//   method="date-range"  → Sampler.DailyUsage 算每日差分, 跨日合规返回。
//   method="mills-range" → Sampler.RangeUsage 算区间差分; 若样本不足则回退到当前累计值。
//
// Sampler 不可用 (init 失败) 时退回到旧的"单点占位"实现, 保证 UI 不挂。
func (h *Deps) handleCellularUsage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	startMs, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
	endMs, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
	method := q.Get("method")
	if method == "" {
		method = "date-range"
	}
	if startMs <= 0 || endMs <= 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"error": "缺少参数 startTime/endTime",
		})
		return
	}

	start := time.UnixMilli(startMs).Local()
	end := time.UnixMilli(endMs).Local()

	if method == "mills-range" {
		var bytes int64
		if h.Sampler != nil {
			bytes = h.Sampler.RangeUsage(start, end)
		}
		if bytes == 0 {
			bytes = currentCellularBytes(h)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"result": "success",
			"usage":  strconv.FormatInt(bytes, 10),
		})
		return
	}

	if h.Sampler != nil {
		days := h.Sampler.DailyUsage(start, end)
		usage := make([]map[string]any, 0, len(days))
		for _, d := range days {
			usage = append(usage, map[string]any{
				"date":  d.Date,
				"bytes": d.Bytes,
			})
		}
		// 当日补丁: Sampler 的"今日"用差分必为 0 (今天还没结算到次日),
		// 把 daily_*_bytes 当前值塞回今日记录。
		today := time.Now().Format("2006-01-02")
		for i := range usage {
			if usage[i]["date"] == today {
				daily, _ := readCellularBytes(h)
				if daily > 0 {
					usage[i]["bytes"] = daily
				}
				break
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"result": "success",
			"usage":  usage,
		})
		return
	}

	// Fallback: Sampler 不可用, 走旧占位逻辑 (累计值挂在 endTime 当天)。
	current := currentCellularBytes(h)
	if end.Before(start) {
		start, end = end, start
	}
	usage := make([]map[string]any, 0)
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	for !day.After(end) {
		bytes := int64(0)
		if isSameDay(day, end) {
			bytes = current
		}
		usage = append(usage, map[string]any{
			"date":  day.Format("2006-01-02"),
			"bytes": bytes,
		})
		day = day.AddDate(0, 0, 1)
		if len(usage) > 366 {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
		"usage":  usage,
	})
}

// currentCellularBytes 取设备本月累计流量（rx+tx,字节）。
//
// 数据来源 ubus zwrt_data.get_wwandst 返回结构,字段可能叫 monthly_rx_bytes/
// monthly_tx_bytes 或嵌套在 wan_data_stats.usage 中。两个都尝试。
func currentCellularBytes(h *Deps) int64 {
	_, monthly := readCellularBytes(h)
	return monthly
}

// readCellularBytes 同时取本日 & 本月累计流量（rx+tx,字节）。
//
// 取值优先级：
//  1. DataUsage 顶层提升后的真实字段 day_*_bytes / month_*_bytes
//     (ubus zwrt_data.get_wwandst, 与 WebSSH-u60pro 一致)
//  2. 嵌套 wan_data_stats.* 兜底
//  3. UCI zwrt_data_commit.wwancid1dst.day_*/month_*（zte-agent /api/data-usage 同路径）
func readCellularBytes(h *Deps) (daily, monthly int64) {
	usage := h.Collector.DataUsage()
	if usage != nil {
		monthly = readInt64(usage, "month_rx_bytes") + readInt64(usage, "month_tx_bytes")
		daily = readInt64(usage, "day_rx_bytes") + readInt64(usage, "day_tx_bytes")

		if monthly == 0 || daily == 0 {
			if inner, ok := usage["wan_data_stats"].(map[string]any); ok {
				if monthly == 0 {
					monthly = readInt64(inner, "month_rx_bytes") + readInt64(inner, "month_tx_bytes")
				}
				if daily == 0 {
					daily = readInt64(inner, "day_rx_bytes") + readInt64(inner, "day_tx_bytes")
				}
			}
		}
	}

	if monthly > 0 && daily > 0 {
		return
	}

	uciInfo := h.Collector.UCIDeviceInfo()
	if monthly == 0 {
		monthly = readInt64(uciInfo, "month_rx_bytes") + readInt64(uciInfo, "month_tx_bytes")
	}
	if daily == 0 {
		daily = readInt64(uciInfo, "day_rx_bytes") + readInt64(uciInfo, "day_tx_bytes")
	}
	return
}

func readInt64(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case int:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	return 0
}

func isSameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}
