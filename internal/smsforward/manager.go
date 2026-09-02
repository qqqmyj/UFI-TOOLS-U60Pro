// Package smsforward 把短信通过 SMTP / CURL / 钉钉 webhook 转发到外部。
//
// 与原 UFI-TOOLS [SmsPoll.kt] 行为一致：
//   - 黑名单（手机号、关键词）在 Forwarder 层判断；
//   - 转发方式由 Config.Method 决定（"SMTP" / "CURL" / "DINGTALK"）；
//   - 配置以 JSON 文件落地（{data_dir}/sms_forward.json）；
//   - Forward(test=true) 用来"测试发送"——前端 POST 配置时立即发一条测试消息。
//
// [SmsPoll.kt]: ../../UFI-TOOLS-http-server-version/app/src/main/java/com/minikano/f50_sms/utils/SmsPoll.kt
package smsforward

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// SMSForwardStore 是短信转发配置的存储接口。
type SMSForwardStore interface {
	SMSForwardLoad() (json.RawMessage, error)
	SMSForwardSave(data any) error
}

// Message 是一条要被转发的短信（或电源/设备类通知）。
type Message struct {
	From string    // 发送方号码
	Body string    // 短信正文 / 通知正文
	Time time.Time // 接收时间
	// Kind 见 dingtalk.go：""=短信，"device"=仅设备信息，"power"=电源状态
	Kind string
}

// Config 持久化全部短信转发设置。
//
// 字段命名（snake_case）与 UFI-TOOLS 前端 JSON 字段保持一致，
// 这样 GET 时直接 json.Marshal 即可；POST 也能直接 json.Unmarshal。
type Config struct {
	// 总开关 / 当前选择的转发方式（"SMTP"/"CURL"/"DINGTALK"，空串=未配置）
	Enabled string `json:"enabled"`         // "0" / "1"
	Method  string `json:"forward_method"`  // SMTP/CURL/DINGTALK

	// SMTP
	SMTPHost           string `json:"smtp_host"`
	SMTPPort           string `json:"smtp_port"`
	SMTPTo             string `json:"smtp_to"`
	SMTPUsername       string `json:"smtp_username"`
	SMTPPassword       string `json:"smtp_password"`
	SMTPForwardDevInfo string `json:"smtp_forward_device_info"` // "0"/"1"

	// CURL（占位符：{{sms-body}} {{sms-from}} {{sms-time}}）
	CurlText string `json:"curl_text"`

	// 钉钉 webhook（可选 secret 用于加签）
	DingtalkWebhook        string `json:"dingtalk_webhook"`
	DingtalkSecret         string `json:"dingtalk_secret"`
	DingtalkForwardDevInfo string `json:"dingtalk_forward_device_info"`

	// 转发到指定手机号(用设备自身发短信)：一行一个目标号码
	SMSToPhone        string `json:"sms_to_phone"`
	SMSForwardDevInfo string `json:"sms_forward_device_info"` // "0"/"1"

	// 黑名单：手机号一行一个，关键词一行一个
	BlacklistPhone    string `json:"blacklist_phone"`
	BlacklistKeywords string `json:"blacklist_keywords"`

	// 电量信息转发开关（不在本包发送；电池模块单独读这个字段）
	PowerStatusForwardEnabled string `json:"power_status_forward_enabled"` // "0"/"1"
}

// UBUS 是 ubus 客户端子集, 用于 SMS 转发时查询设备信息。
type UBUS interface {
	Call(service, method string, params map[string]any) map[string]any
}

// SMSSender 发送短信的接口(由 internal/sms.Client 实现), 供"转发到指定手机号"通道使用。
type SMSSender interface {
	Send(ctx context.Context, phone, body string) error
}

// DeviceInfoProvider 设备信息提供者接口。
type DeviceInfoProvider interface {
	GetDeviceInfo() map[string]any
	GetCPUUsage() float64
	GetMemUsage() float64
	GetCPUTemperature() float64
	GetBatteryTemperature() float64
	GetUptime() string
	GetAppVersion() string
}

// Manager 在内存中持有 Config 并负责落地。线程安全（RWMutex）。
type Manager struct {
	mu        sync.RWMutex
	cfg       Config
	store     SMSForwardStore
	ubus      UBUS
	devInfo   DeviceInfoProvider
	smsSender SMSSender // "转发到手机号"通道用; main 里注入 sms.Client
}

// SetSMSSender 注入短信发送器, 用于"转发到指定手机号"通道。
func (m *Manager) SetSMSSender(s SMSSender) {
	m.mu.Lock()
	m.smsSender = s
	m.mu.Unlock()
}

// NewManager 从 store 加载短信转发配置；不存在时返回零值。
func NewManager(store SMSForwardStore, ubus UBUS, devInfo DeviceInfoProvider) (*Manager, error) {
	m := &Manager{store: store, ubus: ubus, devInfo: devInfo}
	buf, err := store.SMSForwardLoad()
	if err != nil {
		return nil, fmt.Errorf("load sms forward config: %w", err)
	}
	if buf != nil {
		_ = json.Unmarshal(buf, &m.cfg) // 损坏 → 用零值，不致命
	}
	return m, nil
}

// Get 返回当前配置的副本。
func (m *Manager) Get() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

// Update 用 mutator 原子修改配置，返回错误时不写回磁盘。
func (m *Manager) Update(fn func(c *Config)) error {
	m.mu.Lock()
	fn(&m.cfg)
	cfg := m.cfg
	m.mu.Unlock()
	return m.persist(cfg)
}

func (m *Manager) persist(cfg Config) error {
	if m.store == nil {
		return errors.New("smsforward: store not configured")
	}
	return m.store.SMSForwardSave(cfg)
}

// 设备型号 -> 商品友好名映射
var deviceModelAlias = map[string]string{
	"MU5250": "U60Pro",
}

// friendlyModelName 将原始型号转换为友好名称
func friendlyModelName(model string) string {
	if model == "" {
		return ""
	}
	key := strings.ToUpper(strings.TrimSpace(model))
	if alias, ok := deviceModelAlias[key]; ok {
		return alias
	}
	return model
}

// getDeviceInfoMap 获取设备信息 map。
func (m *Manager) getDeviceInfoMap() map[string]string {
	result := make(map[string]string)
	if m.devInfo == nil {
		return result
	}
	info := m.devInfo.GetDeviceInfo()
	if len(info) == 0 {
		return result
	}

	// 设备型号（转换为友好名称）
	var model string
	if v, ok := info["common_model_name"].(string); ok && v != "" {
		model = v
	} else if v, ok := info["device_model"].(string); ok && v != "" {
		model = v
	}
	if model != "" {
		result["model"] = friendlyModelName(model)
	}

	// 固件版本
	if v, ok := info["wa_inner_version"].(string); ok && v != "" {
		result["firmware"] = v
	} else if v, ok := info["software_version"].(string); ok && v != "" {
		result["firmware"] = v
	}

	// 硬件版本
	if v, ok := info["hardware_version"].(string); ok && v != "" {
		result["hardware"] = v
	}

	// 序列号
	if v, ok := info["serial_number"].(string); ok && v != "" {
		result["serial"] = v
	}

	// IMEI
	if v, ok := info["imei"].(string); ok && v != "" {
		result["imei"] = v
	}

	// ICCID
	if v, ok := info["iccid"].(string); ok && v != "" {
		result["iccid"] = v
	}

	// IMSI
	if v, ok := info["imsi"].(string); ok && v != "" {
		result["imsi"] = v
	}

	// 手机号码
	if v, ok := info["msisdn"].(string); ok && v != "" {
		result["msisdn"] = v
	}

	// MAC 地址
	if v, ok := info["mac_address"].(string); ok && v != "" {
		result["mac"] = v
	}

	// 主机名
	if v, ok := info["hostname"].(string); ok && v != "" {
		result["hostname"] = v
	}

	// 昵称
	if v, ok := info["nickname"].(string); ok && v != "" {
		result["nickname"] = v
	}

	// 电池电量 / 电流 / 电压（sysfs，与原版 UFI-TOOLS 占位符一致）
	if v, ok := info["battery_percent"].(string); ok && v != "" {
		result["battery"] = strings.TrimSpace(v)
		if !strings.HasSuffix(result["battery"], "%") {
			result["battery"] += "%"
		}
		result["battery_level"] = result["battery"]
	}
	// 电池温度
	batteryTemp := m.devInfo.GetBatteryTemperature()
	if batteryTemp > 0 {
		result["battery_temp"] = fmt.Sprintf("%.1f°C", batteryTemp)
	}
	// 电流电压：由 DeviceInfoProvider 可选扩展；缺省时从 map 字段兜底
	if v, ok := info["battery_current_ma"].(string); ok && v != "" {
		result["battery_current"] = v
	}
	if v, ok := info["battery_voltage_v"].(string); ok && v != "" {
		result["battery_voltage"] = v
	}
	// 若适配器在 info 里塞了数值型
	if result["battery_current"] == "" {
		if ma := bytesFromAny(info["battery_current_ma_num"]); ma != 0 {
			result["battery_current"] = fmt.Sprintf("%dmA", ma)
		}
	}
	if result["battery_voltage"] == "" {
		if uv := bytesFromAny(info["battery_voltage_uv"]); uv > 0 {
			result["battery_voltage"] = fmt.Sprintf("%.2fV", float64(uv)/1_000_000.0)
		}
	}

	// CPU 温度
	cpuTemp := m.devInfo.GetCPUTemperature()
	if cpuTemp > 0 {
		result["cpu_temp"] = fmt.Sprintf("%.1f°C", cpuTemp)
	}

	// CPU 使用率
	cpuUsage := m.devInfo.GetCPUUsage()
	if cpuUsage >= 0 {
		result["cpu_usage"] = fmt.Sprintf("%.1f%%", cpuUsage)
	}

	// 内存使用率
	memUsage := m.devInfo.GetMemUsage()
	if memUsage >= 0 {
		result["mem_usage"] = fmt.Sprintf("%.1f%%", memUsage)
	}

	// 当日用量：rx+tx（更接近“用量”语义）
	dayBytes := bytesFromAny(info["day_rx_bytes"]) + bytesFromAny(info["day_tx_bytes"])
	if dayBytes > 0 {
		result["daily_flow"] = formatBytesInt(dayBytes)
	} else if v, ok := info["day_rx_bytes"].(string); ok && v != "" {
		result["daily_flow"] = formatBytes(v)
	}

	// 本月：高级统计≈本工具侧月累计(仅 rx 历史兼容)；官方= rx+tx
	monthRx := bytesFromAny(info["month_rx_bytes"])
	monthTx := bytesFromAny(info["month_tx_bytes"])
	if monthRx > 0 {
		result["monthly_flow"] = formatBytesInt(monthRx)
		result["monthly_flow_count"] = formatBytesInt(monthRx)
	}
	if monthRx+monthTx > 0 {
		result["monthly_flow_sum"] = formatBytesInt(monthRx + monthTx)
	} else if result["monthly_flow"] != "" {
		result["monthly_flow_sum"] = result["monthly_flow"]
	}

	// 开机时长
	uptime := m.devInfo.GetUptime()
	if uptime != "" {
		result["uptime"] = uptime
		result["boot_time"] = uptime
	}

	// 程序版本（本项目 AppVersion，不会是安卓 UFI-TOOLS 的 4.0.x）
	appVer := m.devInfo.GetAppVersion()
	if appVer != "" {
		result["app_ver"] = appVer
	}

	return ensureDevAliases(result)
}

// formatBytesInt 将字节整数格式化为可读字符串。
func formatBytesInt(bytes int64) string {
	return formatBytes(fmt.Sprintf("%d", bytes))
}

// formatBytes 将字节数转换为可读格式（KB/MB/GB/TB）。
func formatBytes(bytesStr string) string {
	var bytes int64
	fmt.Sscanf(bytesStr, "%d", &bytes)

	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
		TB = GB * 1024
	)

	switch {
	case bytes >= TB:
		return fmt.Sprintf("%.2f TB", float64(bytes)/float64(TB))
	case bytes >= GB:
		return fmt.Sprintf("%.2f GB", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.2f MB", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.2f KB", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// getDeviceInfo 获取设备信息字符串（兼容旧接口）。
func (m *Manager) getDeviceInfo() string {
	infoMap := m.getDeviceInfoMap()
	if len(infoMap) == 0 {
		return ""
	}
	var parts []string
	if v, ok := infoMap["model"]; ok && v != "" {
		parts = append(parts, "型号: "+v)
	}
	if v, ok := infoMap["firmware"]; ok && v != "" {
		parts = append(parts, "固件版本: "+v)
	}
	if v, ok := infoMap["hardware"]; ok && v != "" {
		parts = append(parts, "硬件版本: "+v)
	}
	if v, ok := infoMap["serial"]; ok && v != "" {
		parts = append(parts, "序列号: "+v)
	}
	if v, ok := infoMap["imei"]; ok && v != "" {
		parts = append(parts, "IMEI: "+v)
	}
	if v, ok := infoMap["iccid"]; ok && v != "" {
		parts = append(parts, "ICCID: "+v)
	}
	if v, ok := infoMap["imsi"]; ok && v != "" {
		parts = append(parts, "IMSI: "+v)
	}
	if v, ok := infoMap["msisdn"]; ok && v != "" {
		parts = append(parts, "手机号码: "+v)
	}
	if v, ok := infoMap["mac"]; ok && v != "" {
		parts = append(parts, "MAC: "+v)
	}
	if v, ok := infoMap["hostname"]; ok && v != "" {
		parts = append(parts, "主机名: "+v)
	}
	if v, ok := infoMap["nickname"]; ok && v != "" {
		parts = append(parts, "昵称: "+v)
	}
	return strings.Join(parts, "\n")
}

// Forward 按当前 Method 转发一条消息。
// 如果未启用 / 命中黑名单 / 未配置，直接返回 nil（视为 no-op）。
func (m *Manager) Forward(msg Message) error {
	cfg := m.Get()
	if cfg.Enabled != "1" || cfg.Method == "" {
		return nil
	}
	if isBlacklisted(msg, cfg) {
		log.Info("sms blacklisted, skip forward", "from", msg.From)
		return nil
	}
	devInfoMap := m.getDeviceInfoMap()
	return m.forwardWithConfig(msg, cfg, devInfoMap)
}

// ForwardTest 不看 enabled / 黑名单，强制按当前 Method 发一条测试消息。
// 给前端"保存配置"按钮使用——所见即所测。
func (m *Manager) ForwardTest(msg Message) error {
	cfg := m.Get()
	if cfg.Method == "" {
		return errors.New("smsforward: method not configured")
	}
	devInfoMap := m.getDeviceInfoMap()
	return m.forwardWithConfig(msg, cfg, devInfoMap)
}

// ForwardDeviceInfo 仅转发设备信息（计划任务「转发设备信息」），不包装成新短信。
// 仍要求总开关开启且 Method 已配置；不受黑名单影响（无短信号码/正文）。
func (m *Manager) ForwardDeviceInfo() error {
	cfg := m.Get()
	if cfg.Enabled != "1" || cfg.Method == "" {
		return errors.New("smsforward: 请先开启短信转发并配置转发方式")
	}
	devInfoMap := m.getDeviceInfoMap()
	// 设备信息任务强制附带设备块（即使用户没勾「同时转发设备信息」）
	cfgCopy := cfg
	cfgCopy.DingtalkForwardDevInfo = "1"
	cfgCopy.SMTPForwardDevInfo = "1"
	cfgCopy.SMSForwardDevInfo = "1"
	return m.forwardWithConfig(Message{
		From: "DeviceInfo",
		Body: "",
		Time: time.Now(),
		Kind: KindDevice,
	}, cfgCopy, devInfoMap)
}

func (m *Manager) forwardWithConfig(msg Message, cfg Config, devInfoMap map[string]string) error {
	devInfoMap = ensureDevAliases(devInfoMap)
	// 仅设备信息：三通道统一用同一套模板正文（KindDevice 时钉钉/邮件走专用排版，CURL 则把 body 当内容）
	if msg.Kind == KindDevice && strings.TrimSpace(msg.Body) == "" {
		msg.Body = BuildDeviceInfoText(devInfoMap)
	}
	switch strings.ToUpper(cfg.Method) {
	case "SMTP":
		return sendSMTP(msg, cfg, devInfoMap)
	case "CURL":
		return sendCurl(msg, cfg, devInfoMap)
	case "DINGTALK":
		return sendDingTalk(msg, cfg, devInfoMap)
	case "SMS":
		m.mu.RLock()
		sender := m.smsSender
		m.mu.RUnlock()
		return sendSMS(msg, cfg, sender, devInfoMap)
	default:
		return fmt.Errorf("smsforward: unknown method %q", cfg.Method)
	}
}

// isBlacklisted 与 SmsPoll.kt 行为一致：先看手机号、再看关键词。
func isBlacklisted(msg Message, cfg Config) bool {
	for _, p := range splitLines(cfg.BlacklistPhone) {
		if p == msg.From {
			return true
		}
	}
	for _, k := range splitLines(cfg.BlacklistKeywords) {
		if k != "" && strings.Contains(msg.Body, k) {
			return true
		}
	}
	return false
}

// splitLines trim 每行并丢空行。
func splitLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
