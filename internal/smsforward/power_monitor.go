package smsforward

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/device"
	"github.com/local/ufi-tools-u60pro/internal/log"
)

// BatteryInfo 电池信息接口。
type BatteryInfo interface {
	GetBatteryPercent() int
	// GetBatteryChargeState 返回充电状态码(见 device.Charge* 常量)。
	GetBatteryChargeState() int
	GetBatteryVoltage() int
	GetBatteryCurrent() int
}

// PowerMonitor 电源状态监控器：充电状态变化、或电量每变化 1% 都发送通知。
type PowerMonitor struct {
	manager   *Manager
	battery   BatteryInfo
	interval  time.Duration
	lastState powerState
}

type powerState struct {
	percent int
	state   int // device.Charge* 码
}

// NewPowerMonitor 创建电源状态监控器。
func NewPowerMonitor(manager *Manager, battery BatteryInfo, interval time.Duration) *PowerMonitor {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &PowerMonitor{
		manager:  manager,
		battery:  battery,
		interval: interval,
	}
}

// Start 启动电源状态监控。
func (pm *PowerMonitor) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(pm.interval)
		defer ticker.Stop()

		// 初始化状态(避免启动瞬间误报)
		pm.lastState = pm.getCurrentState()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pm.checkAndNotify()
			}
		}
	}()
}

func (pm *PowerMonitor) getCurrentState() powerState {
	if pm.battery == nil {
		return powerState{state: device.ChargeNA}
	}
	return powerState{
		percent: pm.battery.GetBatteryPercent(),
		state:   pm.battery.GetBatteryChargeState(),
	}
}

func (pm *PowerMonitor) checkAndNotify() {
	cfg := pm.manager.Get()
	if cfg.PowerStatusForwardEnabled != "1" {
		// 关闭期间也要更新基线, 重新开启后不会因为期间的累计变化一次性补发。
		pm.lastState = pm.getCurrentState()
		return
	}

	current := pm.getCurrentState()

	// 充电状态变化 → 通知(充电中/已充满/未在充/放电中/未知)
	if current.state != pm.lastState.state {
		pm.sendChargeStateNotification(current)
		pm.lastState = current
		return
	}

	// 电量每变化 1%(增或减) → 通知
	if current.percent != pm.lastState.percent {
		pm.sendBatteryLevelNotification(current, pm.lastState.percent)
	}

	pm.lastState = current
}

// chargeStateLabel 充电状态中文标签。
func chargeStateLabel(code int) string {
	switch code {
	case device.ChargeCharging:
		return "充电中"
	case device.ChargeFull:
		return "已充满"
	case device.ChargeNotCharging:
		return "未在充电"
	case device.ChargeDischarging:
		return "放电中"
	case device.ChargeUnknown:
		return "未知"
	default:
		return "N/A"
	}
}

// chargeStateEmoji 充电状态对应图标。
func chargeStateEmoji(code int) string {
	switch code {
	case device.ChargeCharging:
		return "🔌"
	case device.ChargeFull:
		return "✅"
	case device.ChargeNotCharging:
		return "⏸️"
	case device.ChargeDischarging:
		return "🔋"
	default:
		return "❓"
	}
}

func (pm *PowerMonitor) sendChargeStateNotification(current powerState) {
	var message strings.Builder
	message.WriteString("⚡ 电源状态变化通知\n\n")
	message.WriteString(fmt.Sprintf("%s 充电状态: %s\n", chargeStateEmoji(current.state), chargeStateLabel(current.state)))
	message.WriteString(fmt.Sprintf("📊 当前电量: %d%%\n", current.percent))

	pm.forward(message.String())
}

func (pm *PowerMonitor) sendBatteryLevelNotification(current powerState, prevPercent int) {
	delta := current.percent - prevPercent
	arrow := "🔼 上升"
	if delta < 0 {
		arrow = "🔽 下降"
	}

	var message strings.Builder
	message.WriteString("🔋 电量变化通知\n\n")
	message.WriteString(fmt.Sprintf("%s %+d%%（%d%% → %d%%）\n", arrow, delta, prevPercent, current.percent))
	message.WriteString(fmt.Sprintf("%s 充电状态: %s\n", chargeStateEmoji(current.state), chargeStateLabel(current.state)))

	pm.forward(message.String())
}

func (pm *PowerMonitor) forward(body string) {
	msg := Message{
		From: "PowerMonitor",
		Body: body,
		Time: time.Now(),
		Kind: KindPower, // 不要套「新短信通知」标题，避免和真短信混淆
	}
	if err := pm.manager.Forward(msg); err != nil {
		log.Warn("power monitor: forward failed", "err", err)
	}
}
