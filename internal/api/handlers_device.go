package api

import (
	"net/http"
	"runtime"
	"strconv"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/device"
)

type cpuCoreFrequencyResponse struct {
	Cur uint64 `json:"cur"`
	Max uint64 `json:"max"`
}

type memoryInfoResponse struct {
	MemTotalKB      uint64  `json:"mem_total_kb"`
	MemFreeKB       uint64  `json:"mem_free_kb"`
	MemAvailableKB  uint64  `json:"mem_available_kb"`
	MemBuffersKB    uint64  `json:"mem_buffers_kb"`
	MemCachedKB     uint64  `json:"mem_cached_kb"`
	MemUsedKB       uint64  `json:"mem_used_kb"`
	MemUsagePercent float64 `json:"mem_usage_percent"`
	SwapTotalKB     uint64  `json:"swap_total_kb"`
	SwapFreeKB      uint64  `json:"swap_free_kb"`
	SwapUsedKB      uint64  `json:"swap_used_kb"`
	SwapUsagePct    float64 `json:"swap_usage_percent"`
}

// handleDeviceUUID: GET /api/device_uuid (需鉴权)
//
// 供开发者菜单显示/复制设备 UUID:
//   - uuid:       当前设备 UUID(持久化在 DB config device_uuid)
//   - registered: 是否已拿到中央服务器令牌(false 说明注册/上报没成功)
func (h *Deps) handleDeviceUUID(w http.ResponseWriter, r *http.Request) {
	uuid := ""
	if h.Store != nil {
		uuid, _ = h.Store.ConfigGet("device_uuid")
	}
	registered := false
	if h.Plugin != nil {
		registered = h.Plugin.IsRegistered()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result":     "success",
		"uuid":       uuid,
		"registered": registered,
	})
}

// handleBaseDeviceInfo: GET /api/baseDeviceInfo (需鉴权)
//
// 与 UFI-TOOLS 前端 [requests.js#baseDeviceInfo] 对齐，返回综合系统信息。
// 缺失字段返回 0 / 空串而非省略，前端 JS 容忍 null/0。
//
// 字段来源：
//   - app_ver / app_ver_code / model         → 编译期 + uci
//   - client_ip                              → r.RemoteAddr
//   - cpu_temp / cpu_temp_list               → /sys/class/thermal + ubus `zwrt_bsp.thermal`
//   - cpu_usage / mem_usage                  → /proc/stat & /proc/meminfo
//   - cpuFreqInfo                            → /sys/devices/system/cpu/cpuN/cpufreq
//   - internal_*_storage                     → df -h /
//   - battery / current_now / voltage_now    → /sys/class/power_supply/* 或 uci battery_percent
//
// [requests.js#baseDeviceInfo]: ../../UFI-TOOLS-http-server-version/app/frontEnd/public/script/requests.js
func (h *Deps) handleBaseDeviceInfo(w http.ResponseWriter, r *http.Request) {
	resp := make(map[string]any, 28)
	resp["app_ver"] = AppVersion
	resp["app_ver_code"] = AppVersionCode
	resp["model"] = h.deviceModel()
	resp["client_ip"] = clientIP(r)
	resp["nickname"] = h.Cfg.Nickname

	// CPU 占用率读取当前 /proc/stat，与上一次请求保存的原始计数做差。
	// 这里只保存计算所需的前一份计数，不缓存占用率结果，也不在请求中同步 sleep。
	// 网速另走后台采样器(device.NetThroughput),即时读取最近 16s 滚动均值,
	// 不需要在这里 sleep —— SDX75 的 IPA 硬件加速让计数器批量异步刷新,
	// 短间隔同步采样得不到稳定数字(用户曾看到下载几百 KB/s 但页面显示几 B/s)。
	totalCPU, perCoreCPU := device.CPUUsageSinceLastSample()
	netRxBps, netTxBps := device.NetThroughput(0)

	resp["cpu_usage"] = round1(totalCPU)
	resp["mem_usage"] = round1(device.MemUsagePercent())

	cpuUsageInfo := make(map[string]float64, len(perCoreCPU))
	for i, p := range perCoreCPU {
		cpuUsageInfo["cpu"+strconv.Itoa(i)] = round1(p)
	}
	resp["cpuUsageInfo"] = cpuUsageInfo

	// 实时上下行速率(bytes/秒)。U60Pro 上 ubus `zwrt_data.get_wwandst` 不返回这两个字段,
	// 直接从 rmnet 接口的 sysfs 统计差速得到。前端 chartUpdater 监听 realtime_rx_thrpt
	// 触发 updateNetworkChart;主面板 main.js 也直接 `formatBytes(...)/S` 展示。
	resp["realtime_rx_thrpt"] = uint64(netRxBps)
	resp["realtime_tx_thrpt"] = uint64(netTxBps)

	// CPU 频率(MHz):格式必须是 {cpu0:{cur,max}, cpu1:{cur,max}, ...} —
	// 与前端 charts.js cpuFreqInfo 分支期望对齐(原 Kotlin DeviceInfo.kt 一样)。
	// 旧的 {freqs:[{core,freq_khz,freq_mhz}]} 格式前端解析不到,导致 cpuFreqList 一直为空。
	freqInfo := device.CPUFreqInfo()
	freqMap := make(map[string]cpuCoreFrequencyResponse, len(freqInfo))
	for i, f := range freqInfo {
		freqMap["cpu"+strconv.Itoa(i)] = cpuCoreFrequencyResponse{
			Cur: f.Cur,
			Max: f.Max,
		}
	}
	resp["cpuFreqInfo"] = freqMap

	// 详细 cpu/mem 信息（与原 UFI-TOOLS 字段名对齐）。
	//
	// 前端 charts.js 期望的内存面板字段:mem_total/used/available/buffers/cached/usage_percent
	// 以及 swap_total/used/free/usage_percent。这里一次性按 KB 整数 + 浮点百分比
	// 补齐,与 Kotlin 老版 DeviceInfo.kt 行为一致;否则前端模板里的 "已用 / SWAP" 全是 NaN。
	if mem, err := device.ReadMemInfo(); err == nil {
		var memUsedKB, memUsagePct float64
		if mem.Total > 0 {
			memUsedKB = float64(mem.Total - mem.Available)
			memUsagePct = memUsedKB * 100.0 / float64(mem.Total)
		}
		var swapUsedKB, swapUsagePct float64
		if mem.SwapTotal > 0 {
			swapUsedKB = float64(mem.SwapTotal - mem.SwapFree)
			swapUsagePct = swapUsedKB * 100.0 / float64(mem.SwapTotal)
		}
		resp["memInfo"] = memoryInfoResponse{
			MemTotalKB:      mem.Total,
			MemFreeKB:       mem.Free,
			MemAvailableKB:  mem.Available,
			MemBuffersKB:    mem.Buffers,
			MemCachedKB:     mem.Cached,
			MemUsedKB:       uint64(memUsedKB),
			MemUsagePercent: round1(memUsagePct),
			SwapTotalKB:     mem.SwapTotal,
			SwapFreeKB:      mem.SwapFree,
			SwapUsedKB:      uint64(swapUsedKB),
			SwapUsagePct:    round1(swapUsagePct),
		}
	}

	// 热区：优先 sysfs，回退到 ubus `zwrt_bsp.thermal get_cpu_temp`。
	//
	// **单位契约**：sysfs `/sys/class/thermal/thermal_zoneX/temp` 是**毫摄氏度**(m℃),
	// 前端 main.js 与 charts.js 统一 `temp / 1000` 显示。
	// 这里直接把原始 m℃ 整数透传给前端,不要做单位换算,否则前端会再除一次 1000
	// 导致显示 0.0X ℃。与 Kotlin 老版 baseDeviceInfoModule 行为一致。
	zones, maxT := device.ReadThermalZones()
	resp["cpu_temp_list"] = zones
	cpuTemp := ""
	if maxT > 0 {
		cpuTemp = strconv.FormatInt(maxT, 10)
	}
	if cpuTemp == "" {
		if t := bspThermalCPUTemp(h); t != "" {
			cpuTemp = t
		}
	}
	resp["cpu_temp"] = cpuTemp

	// 电池温度：从 thermal zones 中查找 type=battery 的热区
	for _, z := range zones {
		if strings.EqualFold(z.Type, "battery") && z.TempMilli > 0 {
			resp["battery_temperature"] = z.TempMilli
			break
		}
	}

	// 存储:df -k / 转字节数(ReadDiskUsage 已经做了 KB→字节)。
	// 前端 main.js 用 formatBytes(res.internal_*) 渲染,字节整数才能算出正确单位。
	disk := device.ReadDiskUsage()
	resp["internal_total_storage"] = disk.Total
	resp["internal_used_storage"] = disk.Used
	resp["internal_available_storage"] = disk.Available
	// U60Pro 没有 SD 卡硬件:不输出 external_*_storage 字段,前端
	// notNullOrundefinedOrIsShow 会判 false → 整个"SD卡"行不渲染。
	// 老 ZTE 设备(有 SD 槽)可在此处按 ReadSDCardUsage()/sysfs 探测后写入。

	// 蜂窝流量：优先 ubus zwrt_data,回落到 uci zwrt_data_commit。
	dailyBytes, monthlyBytes := readCellularBytes(h)
	resp["daily_data"] = dailyBytes
	resp["monthly_data"] = monthlyBytes

	// 电池（U60Pro 没有电池时全部 0）
	battery := device.ReadBattery()
	resp["battery"] = battery.Capacity
	resp["current_now"] = battery.CurrentUA
	resp["voltage_now"] = battery.VoltageUV

	// uci 中如果存在 battery_percent，覆盖一下
	uciInfo := h.Collector.UCIDeviceInfo()
	if v, ok := uciInfo["battery_percent"]; ok {
		if s, ok := v.(string); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				resp["battery"] = n
			}
		}
	}

	// ubus 兜底：sysfs/uci 都拿不到时,从 zwrt_bsp.battery.list 读取。
	if !batteryHasData(resp) {
		if bat := h.Collector.BatteryUbus(); len(bat) > 0 {
			if cap := readBspInt(bat, "capacity", "bat_capacity"); cap > 0 {
				resp["battery"] = cap
			}
			if cur := readBspInt(bat, "current_now", "bat_current"); cur != 0 {
				resp["current_now"] = cur
			}
			if volt := readBspInt(bat, "voltage_now", "bat_voltage"); volt != 0 {
				resp["voltage_now"] = volt
			}
		}
	}

	resp["go_version"] = runtime.Version()
	writeJSON(w, http.StatusOK, resp)
}

// bspThermalCPUTemp 用 ubus zwrt_bsp.thermal 拉一次温度。
// 仅在 sysfs 热区为空时作为回退；返回度数字符串（无小数）。
//
// 兼容字段：cpu_temp / temp / temperature（顶层）
//
//	或嵌套 thermal_zones[].temp 中找 type=cpu_thermal_zone 的项。
func bspThermalCPUTemp(h *Deps) string {
	info := h.Collector.ThermalInfo()
	if len(info) == 0 {
		return ""
	}
	// 直读顶层
	for _, key := range []string{"cpu_temp", "temp", "temperature"} {
		switch v := info[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case float64:
			return strconv.Itoa(int(v))
		}
	}
	// 嵌套 thermal_zones 数组
	if zones, ok := info["thermal_zones"].([]any); ok {
		for _, z := range zones {
			zm, ok := z.(map[string]any)
			if !ok {
				continue
			}
			t, _ := zm["type"].(string)
			if strings.Contains(strings.ToLower(t), "cpu") {
				switch v := zm["temp"].(type) {
				case float64:
					return strconv.Itoa(int(v))
				case string:
					if s := strings.TrimSpace(v); s != "" {
						return s
					}
				}
			}
		}
	}
	return ""
}

// handleConnInfo: GET /api/connInfo (需鉴权)
//
// 响应：{"result":"success","data":{tcp,tcp_active,tcp_other,tcp6,udp,udp6,unix}}
func (h *Deps) handleConnInfo(w http.ResponseWriter, r *http.Request) {
	c := device.ReadNetConnCount()
	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
		"data": map[string]any{
			"tcp":        strconv.Itoa(c.TCP),
			"tcp_active": strconv.Itoa(c.TCPActive),
			"tcp_other":  strconv.Itoa(c.TCPOther),
			"tcp6":       strconv.Itoa(c.TCP6),
			"udp":        strconv.Itoa(c.UDP),
			"udp6":       strconv.Itoa(c.UDP6),
			"unix":       strconv.Itoa(c.Unix),
		},
	})
}

// handleUsbStatus: GET /api/usb_status (需鉴权)
//
// 通过 ubus zwrt_bsp.typec list + zwrt_bsp.usb list 拉取 USB/Type-C 状态。
func (h *Deps) handleUsbStatus(w http.ResponseWriter, r *http.Request) {
	details := h.Collector.USBStatus()
	writeJSON(w, http.StatusOK, details)
}

func round1(f float64) float64 {
	return float64(int(f*10+0.5)) / 10.0
}

// batteryHasData 报告 resp 中的电池字段是否已经被 sysfs/uci 填好。
// 三项任意一项非零即认为有效,无需 ubus 兜底。
func batteryHasData(resp map[string]any) bool {
	for _, k := range []string{"battery", "current_now", "voltage_now"} {
		v, ok := resp[k]
		if !ok {
			continue
		}
		switch x := v.(type) {
		case int:
			if x != 0 {
				return true
			}
		case int64:
			if x != 0 {
				return true
			}
		case float64:
			if x != 0 {
				return true
			}
		case string:
			s := strings.TrimSpace(x)
			if s != "" && s != "0" {
				return true
			}
		}
	}
	return false
}

// readBspInt 在 ubus zwrt_bsp.* 响应中按 keys 依次找一个非零整数。
// 字段值可能是 number 或 string,都尝试解析。
func readBspInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		v, ok := m[k]
		if !ok {
			continue
		}
		switch x := v.(type) {
		case float64:
			return int(x)
		case int:
			return x
		case int64:
			return int(x)
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				return n
			}
		}
	}
	return 0
}

// readBatteryTemperature 从 UCI、ubus 或 thermal zones 读取电池温度（毫摄氏度）。
func readBatteryTemperature(h *Deps) int64 {
	// 优先从 UCI 读取
	uciInfo := h.Collector.UCIDeviceInfo()
	if v, ok := uciInfo["battery_temperature"]; ok {
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}

	// 回退到 ubus
	if bat := h.Collector.BatteryUbus(); len(bat) > 0 {
		for _, key := range []string{"bat_temperature", "temperature"} {
			if v, ok := bat[key]; ok {
				switch x := v.(type) {
				case float64:
					if x > 0 {
						return int64(x)
					}
				case int64:
					if x > 0 {
						return x
					}
				case string:
					if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil && n > 0 {
						return n
					}
				}
			}
		}
	}

	// 回退到 thermal zones（查找 type=battery 的热区）
	zones, _ := device.ReadThermalZones()
	for _, z := range zones {
		if strings.EqualFold(z.Type, "battery") && z.TempMilli > 0 {
			return z.TempMilli
		}
	}

	return 0
}
