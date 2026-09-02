package smsforward

import (
	"fmt"
	"strings"
	"time"
)

// ApplyStatusPlaceholders 替换 CURL/自定义模板中的短信与设备状态占位符。
// 与原版 UFI-TOOLS buildStatusSmsMsg + 短信三占位符对齐，避免 UI 列出了占位符后端却不替换。
//
// 短信：
//
//	{{sms-body}} {{sms-from}} {{sms-time}}
//
// 设备状态（UI curl 提示区同名）：
//
//	{{daily-flow}} {{monthly-flow-count}} {{monthly-flow-sum}}
//	{{cpu-temp}} {{cpu-usage}} {{mem-usage}} {{app-ver}}
//	{{battery-level}} {{battery-current}} {{battery-voltage}}
//	{{model}} {{nickname}} {{boot-time}}
func ApplyStatusPlaceholders(tmpl string, msg Message, dev map[string]string) string {
	if tmpl == "" {
		return tmpl
	}
	if dev == nil {
		dev = map[string]string{}
	}
	timeStr := msg.Time.Format("2006-01-02 15:04:05")
	if msg.Time.IsZero() {
		timeStr = time.Now().Format("2006-01-02 15:04:05")
	}
	// 注意：先替换更长的 key，避免前缀误伤（当前无嵌套前缀问题，按字面全量替换即可）
	repl := []string{
		"{{sms-body}}", msg.Body,
		"{{sms-from}}", msg.From,
		"{{sms-time}}", timeStr,
		"{{daily-flow}}", dev["daily_flow"],
		"{{monthly-flow-count}}", firstNonEmpty(dev["monthly_flow_count"], dev["monthly_flow"]),
		"{{monthly-flow-sum}}", firstNonEmpty(dev["monthly_flow_sum"], dev["monthly_flow"]),
		"{{cpu-temp}}", dev["cpu_temp"],
		"{{cpu-usage}}", dev["cpu_usage"],
		"{{mem-usage}}", dev["mem_usage"],
		"{{app-ver}}", dev["app_ver"],
		"{{battery-level}}", firstNonEmpty(dev["battery_level"], dev["battery"]),
		"{{battery-current}}", dev["battery_current"],
		"{{battery-voltage}}", dev["battery_voltage"],
		"{{model}}", dev["model"],
		"{{nickname}}", dev["nickname"],
		"{{boot-time}}", firstNonEmpty(dev["boot_time"], dev["uptime"]),
	}
	return strings.NewReplacer(repl...).Replace(tmpl)
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// DefaultDeviceInfoTemplate 计划任务「转发设备信息」及设备-only 推送用的统一正文模板。
// 字段名与原版 UFI-TOOLS 用户习惯对齐，但署名必须是本项目，便于区分来源。
func DefaultDeviceInfoTemplate() string {
	return strings.TrimSpace(`
设备信息

当日用量: {{daily-flow}}
月用量(高级后台统计): {{monthly-flow-count}}
月用量(官方后台统计): {{monthly-flow-sum}}
CPU温度: {{cpu-temp}}
CPU使用: {{cpu-usage}}
内存使用: {{mem-usage}}
电池信息: {{battery-level}} {{battery-current}} {{battery-voltage}}
开机时长: {{boot-time}}
设备名称: {{model}}({{nickname}})
APP版本: {{app-ver}}

Powered by UFI-TOOLS-U60Pro
`)
}

// BuildDeviceInfoText 用当前设备 map 渲染 DefaultDeviceInfoTemplate。
func BuildDeviceInfoText(dev map[string]string) string {
	return ApplyStatusPlaceholders(DefaultDeviceInfoTemplate(), Message{Time: time.Now()}, dev)
}

// formatBatteryLine 合成「80% -9mA 4.15V」一类展示（无电流/电压时只留有值的部分）。
func formatBatteryLine(level, current, voltage string) string {
	parts := make([]string, 0, 3)
	for _, p := range []string{level, current, voltage} {
		if strings.TrimSpace(p) != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " ")
}

// ensureDevAliases 为 CURL/模板补齐与原版同名的别名键。
func ensureDevAliases(dev map[string]string) map[string]string {
	if dev == nil {
		return map[string]string{}
	}
	// battery_level
	if dev["battery_level"] == "" && dev["battery"] != "" {
		dev["battery_level"] = dev["battery"]
	}
	// boot_time
	if dev["boot_time"] == "" && dev["uptime"] != "" {
		dev["boot_time"] = dev["uptime"]
	}
	// monthly aliases
	if dev["monthly_flow_count"] == "" && dev["monthly_flow"] != "" {
		dev["monthly_flow_count"] = dev["monthly_flow"]
	}
	if dev["monthly_flow_sum"] == "" && dev["monthly_flow"] != "" {
		dev["monthly_flow_sum"] = dev["monthly_flow"]
	}
	return dev
}

// bytesFromAny 尽量从 string/float/int 解析字节数。
func bytesFromAny(v any) int64 {
	switch n := v.(type) {
	case string:
		var x int64
		fmt.Sscanf(strings.TrimSpace(n), "%d", &x)
		return x
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	default:
		return 0
	}
}
