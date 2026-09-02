// Package api — settings_overlay.go: 把不属于 modem/uci 的"软设置"通过 KV 持久化。
//
// 这些功能在 U60Pro 内核侧没有真实的存储/执行通道:
//   - 定时重启 (RESTART_SCHEDULE_SETTING) — 没有 cron daemon hook
//   - 流量限额 (DATA_LIMIT_SETTING)       — 没有内核流控
//   - 流量校准 (FLOW_CALIBRATION_MANUAL)  — 没有 modem 统计写入
//
// 上游 zte-agent 同样没实现这三块, 全靠 ZTE 私有固件托底。我们这里折中: 持久化到 KV
// 让 UI 至少能记住用户设置; 定时重启再额外起一个后台 goroutine 每分钟轮询执行。
package api

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/device"
	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/store"
)

// KV key 命名约定: kano/<feature>/<field>。
const (
	kvRestartSwitch    = "kano/restart/switch"
	kvRestartTime      = "kano/restart/time"
	kvDataLimitPrefix  = "kano/datalimit/"
	kvFlowCalibPrefix  = "kano/flowcalib/"
)

// restartTimeRegex 校验 "HH:MM" (00:00 ~ 23:59)。
var restartTimeRegex = regexp.MustCompile(`^([01]\d|2[0-3]):([0-5]\d)$`)

// validRestartTime 检查用户输入的定时重启时间格式。
func validRestartTime(s string) bool {
	return restartTimeRegex.MatchString(strings.TrimSpace(s))
}

// overlayKVSettings 把 KV 里的"软设置"覆盖到 goform GET 响应 map 里, 让前端能读到
// 自己写过的设置 (即使内核侧没真实数据通道)。kv 为空时静默跳过。
func overlayKVSettings(mapped map[string]any, kv *store.DB) {
	if kv == nil {
		return
	}
	// 定时重启
	mapped["restart_schedule_switch"] = "0"
	mapped["restart_time"] = "00:00"
	if v, ok := kv.Get(kvRestartSwitch); ok {
		mapped["restart_schedule_switch"] = v
	}
	if v, ok := kv.Get(kvRestartTime); ok {
		mapped["restart_time"] = v
	}
	// 流量限额 + 校准: 遍历 KV 找前缀匹配的 key
	for _, k := range kv.Keys() {
		switch {
		case strings.HasPrefix(k, kvDataLimitPrefix):
			field := strings.TrimPrefix(k, kvDataLimitPrefix)
			if v, ok := kv.Get(k); ok {
				mapped[field] = v
			}
		case strings.HasPrefix(k, kvFlowCalibPrefix):
			field := strings.TrimPrefix(k, kvFlowCalibPrefix)
			if v, ok := kv.Get(k); ok {
				mapped[field] = v
			}
		}
	}
}

// overlayACLSettings 把 ACL 当前状态塞到 goform GET 响应里, 字段名与前端
// main.js initClientManagementModal 期望的一致:
//
//	AclMode        "0"/"1"/"2"
//	BlackMacList   ";" 分隔 MAC 串
//	WhiteMacList   同上
//	BlackNameList  ";" 分隔 hostname 串
//	WhiteNameList  同上
//
// mgr 为 nil 时静默跳过 (此时前端拿到空值, 模式按 0 处理)。
func overlayACLSettings(mapped map[string]any, c *device.Collector) {
	bl := c.GetBlackListWithNames()
	if len(bl) > 0 {
		macs := make([]string, 0, len(bl))
		names := make([]string, 0, len(bl))
		for _, e := range bl {
			macs = append(macs, e.Mac)
			names = append(names, e.HostName)
		}
		mapped["BlackMacList"] = strings.Join(macs, ";")
		mapped["BlackNameList"] = strings.Join(names, ";")
		mapped["AclMode"] = "1"
	} else {
		mapped["BlackMacList"] = ""
		mapped["BlackNameList"] = ""
		mapped["AclMode"] = "0"
	}
}

func overlayWiFiSettings(mapped map[string]any, c *device.Collector) {
	wifi := c.WiFiInfo()
	for k, v := range wifi {
		mapped[k] = v
	}
}

// overlayAPNSettings 把 Collector.APNInfo() 返回的 APN 字段注入 goform GET 响应,
// 让前端 getAPNData() 能拿到 APN_config0..19 / apn_mode / apn_wan_apn 等字段。
func overlayAPNSettings(mapped map[string]any, c *device.Collector) {
	if c == nil {
		return
	}
	for k, v := range c.APNInfo() {
		mapped[k] = v
	}
}

// rebootTrigger 是后台 reboot scheduler 调用 Collector.Reboot 的最小接口,
// 提取出来便于测试时注入 fake。
type rebootTrigger interface {
	Reboot() map[string]any
}

// StartRebootScheduler 启动后台 goroutine, 每分钟检查一次定时重启配置。
// 命中 HH:MM 后调 reboot.Reboot()。ctx 取消即停止。
//
// 防抖: 同一分钟只触发一次 (lastFired 记录上次触发的 "YYYY-MM-DD HH:MM")。
func StartRebootScheduler(ctx context.Context, kv *store.DB, reboot rebootTrigger) {
	if ctx == nil || kv == nil || reboot == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		var lastFired string
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				if !shouldFireReboot(kv, now) {
					continue
				}
				key := now.Format("2006-01-02 15:04")
				if key == lastFired {
					continue
				}
				lastFired = key
				log.Info("scheduled reboot fired", "at", key)
				_ = reboot.Reboot()
			}
		}
	}()
}

// shouldFireReboot 判断当前时刻是否到达用户配置的重启时间。
//   - switch 为 "1"
//   - restart_time 是合法的 "HH:MM"
//   - 当前本地时间 HH:MM == restart_time
func shouldFireReboot(kv *store.DB, now time.Time) bool {
	if kv == nil {
		return false
	}
	if kv.GetDefault(kvRestartSwitch, "0") != "1" {
		return false
	}
	target := strings.TrimSpace(kv.GetDefault(kvRestartTime, ""))
	if !validRestartTime(target) {
		return false
	}
	return now.Format("15:04") == target
}
