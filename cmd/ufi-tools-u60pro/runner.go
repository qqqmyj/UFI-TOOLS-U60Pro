// Package main runner: ActionRunner 实现，把 scheduler.Task.ActionMap 翻译为副作用。
//
// 与 UFI-TOOLS 前端 [main.js#fillAction] 中的内置动作集合对齐：
//
//	{ "goformId": "REBOOT_DEVICE" }                      → ubus call system reboot
//	{ "goformId": "SET_BEARER_PREFERENCE", "BearerPreference": "..." } → 网络模式切换
//	{ "goformId": "SEND_SMS", "Number": "...", "MessageBody": "..." }  → 通过 AT 发送短信
//	{ "kano_do_sms_forward_action": "1" }                → 触发一次"转发设备信息"测试
//
// 其余未识别的动作以 info 日志记录后忽略——避免误触发危险操作。
//
// [main.js#fillAction]: ../../UFI-TOOLS-http-server-version/app/frontEnd/public/script/main.js
package main

import (
	"context"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/device"
	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/sms"
	"github.com/local/ufi-tools-u60pro/internal/smsforward"
	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

// taskActionRunner 实现 scheduler.ActionRunner。
type taskActionRunner struct {
	collector *device.Collector
	sms       *sms.Client
	fwd       *smsforward.Manager // 计划任务「转发设备信息」
}

// Run 按 actionMap 的"goformId"键分发。
func (r *taskActionRunner) Run(ctx context.Context, action map[string]string) error {
	if len(action) == 0 {
		return nil
	}
	switch strings.TrimSpace(action["goformId"]) {
	case "REBOOT_DEVICE":
		res := r.collector.Reboot()
		if ubus.HasError(res) {
			log.Warn("scheduler reboot failed", "ubus", res["error"])
		}
		return nil

	case "SET_BEARER_PREFERENCE":
		res := r.collector.SetNetworkMode(action["BearerPreference"])
		if ubus.HasError(res) {
			log.Warn("scheduler set mode failed", "mode", action["BearerPreference"], "ubus", res["error"])
		}
		return nil

	case "USB_PORT_SETTING":
		// USB 调试(flash protect)开关: usb_port_switch=1 开启, 其余关闭。
		// 走 sysfs usb_op(与 /api/adb/mode 同一路径), 不依赖 B28 起已失效的 zwrt_bsp.usb。
		enable := strings.TrimSpace(action["usb_port_switch"]) == "1"
		if err := device.SetUSBDebug(enable); err != nil {
			log.Warn("scheduler USB_PORT_SETTING failed", "enable", enable, "err", err)
		}
		return nil

	case "SEND_SMS":
		phone := strings.TrimSpace(action["Number"])
		raw := strings.Trim(action["MessageBody"], `"`)
		if phone == "" || raw == "" {
			log.Warn("scheduler SEND_SMS missing fields")
			return nil
		}
		// 前端 gsmEncode 把文本编码为 UTF-16BE hex 后存入 actionMap;
		// sms.Client.Send 内部会再次 hex 编码,所以先解码避免 double encode。
		// 用 UCS-2 hex 专用解码: 纯数字短信(如 "123"→"003100320033")无 a-f, 不能走号码字段的启发式。
		body := sms.DecodeUCS2Hex(raw)
		sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return r.sms.Send(sctx, phone, body)

	case "":
		// 非 goformId 类动作：计划任务「转发设备信息」——只推送设备状态，不套新短信模板
		if action["kano_do_sms_forward_action"] == "1" {
			if r.fwd == nil {
				log.Warn("scheduler device-info forward: smsforward manager nil")
				return nil
			}
			if err := r.fwd.ForwardDeviceInfo(); err != nil {
				log.Warn("scheduler device-info forward failed", "err", err)
				return err
			}
			log.Info("scheduler device-info forward ok")
		}
		return nil

	default:
		log.Info("scheduler ignore unknown action", "goformId", action["goformId"])
		return nil
	}
}
