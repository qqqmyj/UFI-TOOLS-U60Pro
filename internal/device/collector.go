// Package device 把所有设备侧 ubus / uci / sys 命令聚合成一个 Collector，
// 给 HTTP handler（特别是 goform 合成接口）调用。
//
// 字段映射不在这里做；本包只负责"拿数据"，归一化交给 internal/mapper。
package device

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/shell"
	"github.com/local/ufi-tools-u60pro/internal/ubus"
	"github.com/local/ufi-tools-u60pro/internal/uci"
)

// Collector 同时持有 ubus 与 uci 客户端，并提供高层接口。
type Collector struct {
	ubus *ubus.Client
	uci  *uci.Client

	sessionKey    string
	lastEnstr     string
	sessionMu     sync.Mutex

	lastLoginHash string // SHA256(SHA256(pwd)+salt) 大写 hex，用于 HTTP ubus 认证
	lastLoginSession string // zwrt_web.web_login 返回的 ubus_rpc_session
	loginSessionValid bool
	loginSessionCheckedAt time.Time

	callCache   map[string]*callCacheEntry
	callCacheMu sync.RWMutex
	keyLogGeneration uint64

	deviceStatusMu sync.Mutex
	cachedDeviceStatus map[string]any
	deviceStatusCachedAt time.Time
	deviceStatusRefreshing bool
}

type callCacheEntry struct {
	data    any
	expires time.Time
}

// New 构建 Collector。ubus / uci 客户端为可选，nil 时使用默认实例。
func New(u *ubus.Client, c *uci.Client) *Collector {
	if u == nil {
		u = ubus.New(0)
	}
	if c == nil {
		c = uci.New(0)
	}
	return &Collector{ubus: u, uci: c, callCache: make(map[string]*callCacheEntry)}
}

func (c *Collector) cachedMap(key string, ttl time.Duration, fn func() map[string]any) map[string]any {
	c.callCacheMu.RLock()
	if e, ok := c.callCache[key]; ok && time.Now().Before(e.expires) {
		v, _ := e.data.(map[string]any)
		c.callCacheMu.RUnlock()
		return v
	}
	c.callCacheMu.RUnlock()

	result := fn()

	c.callCacheMu.Lock()
	c.callCache[key] = &callCacheEntry{data: result, expires: time.Now().Add(ttl)}
	c.callCacheMu.Unlock()
	return result
}

func (c *Collector) cachedString(key string, ttl time.Duration, fn func() string) string {
	c.callCacheMu.RLock()
	if e, ok := c.callCache[key]; ok && time.Now().Before(e.expires) {
		v, _ := e.data.(string)
		c.callCacheMu.RUnlock()
		return v
	}
	c.callCacheMu.RUnlock()

	result := fn()

	c.callCacheMu.Lock()
	c.callCache[key] = &callCacheEntry{data: result, expires: time.Now().Add(ttl)}
	c.callCacheMu.Unlock()
	return result
}

func (c *Collector) cachedKeyLogMetrics(key string, ttl time.Duration, fn func() KeyLogMetrics) KeyLogMetrics {
	c.callCacheMu.RLock()
	if e, ok := c.callCache[key]; ok && time.Now().Before(e.expires) {
		v, _ := e.data.(KeyLogMetrics)
		c.callCacheMu.RUnlock()
		return v
	}
	generation := c.keyLogGeneration
	c.callCacheMu.RUnlock()

	result := fn()
	c.callCacheMu.Lock()
	if c.keyLogGeneration != generation {
		c.callCacheMu.Unlock()
		return KeyLogMetrics{}
	}
	c.callCache[key] = &callCacheEntry{data: result, expires: time.Now().Add(ttl)}
	c.callCacheMu.Unlock()
	return result
}

// InvalidateKeyLogMetrics drops parsed QCI/AMBR data after their source logs
// are cleared and marks the aggregate status stale for the next refresh.
func (c *Collector) InvalidateKeyLogMetrics() {
	c.callCacheMu.Lock()
	c.keyLogGeneration++
	delete(c.callCache, "keylog_metrics")
	delete(c.callCache, "qci")
	delete(c.callCache, "ambr")
	c.callCacheMu.Unlock()

	c.deviceStatusMu.Lock()
	c.deviceStatusCachedAt = time.Time{}
	c.deviceStatusMu.Unlock()
}

func (c *Collector) cachedBool(key string, ttl time.Duration, fn func() bool) bool {
	c.callCacheMu.RLock()
	if e, ok := c.callCache[key]; ok && time.Now().Before(e.expires) {
		v, _ := e.data.(bool)
		c.callCacheMu.RUnlock()
		return v
	}
	c.callCacheMu.RUnlock()

	result := fn()

	c.callCacheMu.Lock()
	c.callCache[key] = &callCacheEntry{data: result, expires: time.Now().Add(ttl)}
	c.callCacheMu.Unlock()
	return result
}

// NetworkInfo 拉取 ZTE 网络信息和接口状态。失败的子项会被跳过。
//
// 注意返回值是异构 map：顶层有 zte_nwinfo_api 的所有字段，
// 同时 lan_interface / zte_wan_interface / zte_wan6_interface / wireless_status
// 作为嵌套 map 存在（保持与原 G5ts 行为一致）。
func (c *Collector) NetworkInfo() map[string]any {
	info := make(map[string]any)
	var mu sync.Mutex
	var wg sync.WaitGroup

	wg.Add(5)
	go func() {
		defer wg.Done()
		if zte := c.ubus.Call("zte_nwinfo_api", "nwinfo_get_netinfo", nil); !ubus.HasError(zte) {
			mu.Lock()
			for k, v := range zte { info[k] = v }
			mu.Unlock()
		}
	}()
	for _, iface := range []string{"lan", "zte_wan", "zte_wan6"} {
		go func(name string) {
			defer wg.Done()
			st := c.ubus.Call(fmt.Sprintf("network.interface.%s", name), "status", nil)
			if !ubus.HasError(st) {
				mu.Lock()
				info[fmt.Sprintf("%s_interface", name)] = st
				mu.Unlock()
			}
		}(iface)
	}
	go func() {
		defer wg.Done()
		if w := c.ubus.Call("network.wireless", "status", nil); !ubus.HasError(w) {
			mu.Lock()
			info["wireless_status"] = w
			mu.Unlock()
		}
	}()
	wg.Wait()

	return info
}

// SystemInfo 拉取系统板信息与 uptime/load 等。
func (c *Collector) SystemInfo() map[string]any {
	info := make(map[string]any)
	if b := c.ubus.Call("system", "board", nil); !ubus.HasError(b) {
		info["system_board"] = b
	}
	if s := c.ubus.Call("system", "info", nil); !ubus.HasError(s) {
		info["system_info"] = s
	}
	return info
}

// ClientsInfo 拉接入设备列表(只含**当前在线**),供 goform_get cmd=
// `station_list,lan_station_list,queryDeviceAccessControlList,hostNameList` 消费。
//
// 数据来源优先级:
//
//	(P0) ZTE 原生 router_lan_access_list / router_wireless_access_list / router_get_user_list_num,
//	     与 ZTE Web 原生 service_rpc.js 一致, 是固件层级权威数据(自带 online/signal 字段),
//	     且不会包含已过期的 ARP 残留;
//	(P1) iw + ubus luci-rpc.getDHCPLeases + getHostHints 兜底,
//	     在 ZTE 私有 ubus 不可用 / 返回空时仍能给出基本列表。
//
// 两条路径都会回填 wifi_access_sta_num (前端 WiFi 接入设备数显示)。
func (c *Collector) ClientsInfo(ctx context.Context) map[string]any {
	info := map[string]any{
		"station_list":     []map[string]any{},
		"lan_station_list": []map[string]any{},
		"hostNameList":     []map[string]any{},
	}

	wifiList := c.GetWirelessAccessList()
	lanList := c.GetLanAccessList()
	pctrlMACs := c.GetMacsSettedPctrl()
	blackSet := make(map[string]bool, len(pctrlMACs))
	for _, mac := range pctrlMACs {
		blackSet[mac] = true
	}

	wifiCount := 0
	stations := make([]map[string]any, 0, len(wifiList))
	lans := make([]map[string]any, 0, len(lanList))
	hosts := make([]map[string]any, 0, len(wifiList)+len(lanList))

	for _, dev := range wifiList {
		mac := strings.ToLower(dev.MacAddr)
		m := map[string]any{
			"mac_addr":  mac,
			"ip_addr":   dev.IPAddr,
			"hostname":  dev.HostName,
			"conn_type": dev.ConnType,
			"vendor":    dev.Vendor,
			"devtype":   dev.DevType,
		}
		if blackSet[mac] || dev.IsBlocked {
			m["blocked"] = "true"
		}
		stations = append(stations, m)
		wifiCount++
		if dev.HostName != "" {
			hosts = append(hosts, m)
		}
	}

	for _, dev := range lanList {
		mac := strings.ToLower(dev.MacAddr)
		m := map[string]any{
			"mac_addr":  mac,
			"ip_addr":   dev.IPAddr,
			"hostname":  dev.HostName,
			"conn_type": dev.ConnType,
			"vendor":    dev.Vendor,
			"devtype":   dev.DevType,
		}
		if blackSet[mac] || dev.IsBlocked {
			m["blocked"] = "true"
		}
		lans = append(lans, m)
		if dev.HostName != "" {
			hosts = append(hosts, m)
		}
	}

	info["station_list"] = stations
	info["lan_station_list"] = lans
	info["hostNameList"] = hosts
	info["wifi_access_sta_num"] = strconv.Itoa(wifiCount)
	return info
}

// firstNonEmptyString 在 m 中按 keys 顺序找第一个非空字符串值。
func firstNonEmptyString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				if t := strings.TrimSpace(s); t != "" {
					return t
				}
			}
		}
	}
	return ""
}

// LuciInfo 拉取 USB / Block / Process。
func (c *Collector) LuciInfo() map[string]any {
	info := make(map[string]any)
	if u := c.ubus.Call("luci", "getUSBDevices", nil); !ubus.HasError(u) {
		info["usb_devices"] = u
	}
	if b := c.ubus.Call("luci", "getBlockDevices", nil); !ubus.HasError(b) {
		info["block_devices"] = b
	}
	if p := c.ubus.Call("luci", "getProcessList", nil); !ubus.HasError(p) {
		info["process_list"] = p
	}
	return info
}

// usbSpeedNameToMbps 把内核 USB 速度名(super-speed-plus / high-speed ...)转成 Mbps 数值。
// 前端 formatSpeed 把该数值当 Mbps 处理(10000 -> 10 Gbps)。无法识别返回 0。
func usbSpeedNameToMbps(s string) int {
	switch {
	case strings.Contains(s, "super-speed-plus"):
		return 10000
	case strings.Contains(s, "super-speed"):
		return 5000
	case strings.Contains(s, "high-speed"):
		return 480
	case strings.Contains(s, "full-speed"):
		return 12
	case strings.Contains(s, "low-speed"):
		return 1
	}
	return 0
}

// readUDCSpeed 读取 USB 设备控制器(UDC) sysfs 速度文件(current_speed / maximum_speed)。
func readUDCSpeed(file string) string {
	out, _ := shell.RunCombined(context.Background(), 3*time.Second, "sh", "-c", "cat /sys/class/udc/*/"+file+" 2>/dev/null | head -1")
	return strings.TrimSpace(string(out))
}

// USBStatus 读取 USB/Type-C 状态。
// 数据来源: zwrt_bsp.typec list + zwrt_bsp.usb list + sysfs UDC 速度。
// 返回格式适配前端 fetchUSBStatusList: {details: {typec_mode, usb_mode, typec_cc, connected, usb2rj45, devices[]}}
func (c *Collector) USBStatus() map[string]any {
	typec := c.ubus.Call("zwrt_bsp.typec", "list", nil)
	usb := c.ubus.Call("zwrt_bsp.usb", "list", nil)

	// Type-C 角色: data_role=device 即 gadget(连电脑), 否则 host(接外设)。
	// ubus 调用失败时标记为 ""(未知), 不再默认假装成 host 误导用户。
	typecMode := ""
	if !ubus.HasError(typec) {
		if v, ok := typec["data_role"].(string); ok && v == "device" {
			typecMode = "gadget"
		} else {
			typecMode = "host"
		}
	}

	usbMode := ""
	if v, ok := usb["mode"].(string); ok {
		usbMode = v
	}

	typecCC := ""
	if v, ok := usb["typec_cc"].(string); ok {
		typecCC = v
	}

	connected := 0
	if v, ok := usb["connect"]; ok {
		if n, ok := v.(float64); ok {
			connected = int(n)
		} else if n, ok := v.(int); ok {
			connected = n
		}
	}

	usb2rj45 := 0
	if v, ok := usb["usb2rj45"]; ok {
		if n, ok := v.(float64); ok {
			usb2rj45 = int(n)
		} else if n, ok := v.(int); ok {
			usb2rj45 = n
		}
	}

	devices := []map[string]any{}

	switch typecMode {
	case "gadget":
		if connected == 1 {
			// 设备"速度"用实际协商速率(current_speed); 取不到再退回最大能力(maximum_speed),
			// 避免插在 USB2.0 口上仍显示 10 Gbps。仅设备模式才需要读 UDC 速度。
			devSpeed := usbSpeedNameToMbps(readUDCSpeed("current_speed"))
			if devSpeed == 0 {
				devSpeed = usbSpeedNameToMbps(readUDCSpeed("maximum_speed"))
			}
			// USB 功能模式(usb_mode)通过 details.usb_mode 单独展示, 不塞进设备名。
			devices = append(devices, map[string]any{
				"path":    "gadget",
				"product": "USB Gadget",
				"speed":   devSpeed,
			})
		}
	case "host":
		raw, _ := shell.RunCombined(context.Background(), 3*time.Second, "sh", "-c",
			"for dev in /sys/bus/usb/devices/*/idVendor; do "+
				"d=$(dirname $dev); "+
				"p=$(cat $d/product 2>/dev/null); "+
				"case \"$p\" in *Host*Controller*|*Root*Hub*|*Hub*) continue;; esac; "+
				"echo \"$(cat $dev)|$(cat $d/idProduct 2>/dev/null)|$p|"+
				"$(cat $d/manufacturer 2>/dev/null)|$(cat $d/speed 2>/dev/null)|$(basename $d)\"; "+
				"done")
		if len(raw) > 0 {
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				parts := strings.SplitN(strings.TrimSpace(line), "|", 6)
				if len(parts) >= 6 && parts[0] != "" {
					devices = append(devices, map[string]any{
						"vid":          parts[0],
						"pid":          parts[1],
						"product":      parts[2],
						"manufacturer": parts[3],
						"speed":        parts[4],
						"path":         parts[5],
					})
				}
			}
		}
	}
	// typecMode 为 ""(未知): devices 空, 前端按"未知"展示。

	return map[string]any{
		"details": map[string]any{
			"typec_mode": typecMode,
			"usb_mode":   usbMode,
			"typec_cc":   typecCC,
			"connected":  connected,
			"usb2rj45":   usb2rj45,
			"devices":    devices,
		},
	}
}

// uciTargets 把 uci 字段的逻辑名映射到 uci 命名空间路径，
// 用 BatchGet 一次性拿到，避免 ~40 次 fork。
//
// 键 = 程序内字段名；值 = uci 完整路径。
var uciTargets = map[string]string{
	// SIM / 设备
	"iccid":            "zwrt_zte_mdm.sim_info.sim_iccid",
	"imei":             "zwrt_zte_mdm.device_info.imei",
	"imsi":             "zwrt_zte_mdm.sim_info.sim_imsi",
	"msisdn":           "zwrt_zte_mdm.sim_info.msisdn",
	"mac_address":      "zwrt_zte_mdm.device_info.wlan_mac_address",
	"modem_msn":        "zwrt_zte_mdm.device_info.modem_msn",
	"sim_slot":         "zwrt_zte_mdm.sim_info.sim_slot",
	"operator":         "zwrt_zte_mdm.sim_info.Operator",
	"sim_states":       "zwrt_zte_mdm.sim_info.sim_states",
	"modem_main_state": "zwrt_zte_mdm.sim_info.modem_main_state",
	"pin_status":       "zwrt_zte_mdm.sim_info.pin_status",
	"mcc":              "zwrt_zte_mdm.sim_info.mdm_mcc",
	"mnc":              "zwrt_zte_mdm.sim_info.mdm_mnc",

	// 电池
	"battery_percent":     "zwrt_zte_mc_tmp.battery.bat_percent",
	"battery_level":       "zwrt_zte_mc_tmp.battery.bat_level",
	"battery_voltage":     "zwrt_zte_mc_tmp.battery.bat_voltage",
	"battery_temperature": "zwrt_zte_mc_tmp.battery.bat_temperature",
	"battery_charging":    "zwrt_zte_mc_tmp.battery.bat_charging",
	"battery_enable":      "zwrt_zte_mc_tmp.battery.bat_enable",
	"power_adapter":       "zwrt_zte_mc_tmp.battery.power_adapter",

	// 网络
	"lan_ipaddr":   "network.lan.ipaddr",
	"lan_netmask":  "network.lan.netmask",
	"wan_ipaddr":   "network.zte_wan.ipaddr",
	"wan_netmask":  "network.zte_wan.netmask",
	"wan_gateway":  "network.zte_wan.gateway",
	"wan_dns":      "network.zte_wan.dns",
	"wan6_addr":    "network.zte_wan6.ip6addr",
	"wan6_gateway": "network.zte_wan6.ip6gw",
	"wan6_dns":     "network.zte_wan6.dns",

	// DHCP
	"dhcpEnabled":    "dhcp.lan.ignore",
	"dhcpStart":      "dhcp.lan.zte_start",
	"dhcpEnd":        "dhcp.lan.zte_end",
	"dhcpLease_hour": "dhcp.lan.leasetime",

	// 蜂窝流量（zwrt_data_commit）— 与 zte-agent /api/data-usage 对齐
	"day_tx_bytes":     "zwrt_data_commit.wwancid1dst.day_tx_bytes",
	"day_rx_bytes":     "zwrt_data_commit.wwancid1dst.day_rx_bytes",
	"day_time":         "zwrt_data_commit.wwancid1dst.day_time",
	"month_tx_bytes":   "zwrt_data_commit.wwancid1dst.month_tx_bytes",
	"month_rx_bytes":   "zwrt_data_commit.wwancid1dst.month_rx_bytes",
	"month_time":       "zwrt_data_commit.wwancid1dst.month_time",
	"total_tx_bytes":   "zwrt_data_commit.wwancid1dst.total_tx_bytes",
	"total_rx_bytes":   "zwrt_data_commit.wwancid1dst.total_rx_bytes",
	"total_time":       "zwrt_data_commit.wwancid1dst.total_time",
	"data_limit_size":  "zwrt_data_commit.wwancid1dst.data_volume_limit_size",
	"data_limit_unit":  "zwrt_data_commit.wwancid1dst.data_volume_limit_unit",
	"data_limit_alert": "zwrt_data_commit.wwancid1dst.data_volume_alert_percent",

	// 系统
	"hostname": "system.@system[0].hostname",
	"timezone": "system.@system[0].timezone",

	// Web 后台
	"web_language":            "zwrt_web.setting.web_language",
	"login_timeout":           "zwrt_web.config.login_timeout",
	"login_fail_num":          "zwrt_web.config.login_fail_num",
	"login_fail_lock_timeout": "zwrt_web.config.login_fail_lock_timeout",

	// TR-069 设备信息
	"device_model":        "zwrt_tr069.DeviceInfo.ModelName",
	"device_manufacturer": "zwrt_tr069.DeviceInfo.Manufacturer",
	"hardware_version":    "zwrt_tr069.DeviceInfo.HardwareVersion",
	"software_version":    "zwrt_tr069.DeviceInfo.SoftwareVersion",
	"serial_number":       "zwrt_tr069.DeviceInfo.SerialNumber",

	// ZTE 私有 common_info(参考 WebSSH-u60pro Main.vue sysVersionRequest)。
	// 这是 U60Pro 上**真实系统版本号**的权威来源:
	//   - wa_inner_version    = BD_CNMU5250V1.0.0B28 (用户期望显示的"系统版本")
	//   - hardware_version_ci = 硬件版本(与 tr069 的 HardwareVersion 不同来源,通常更准)
	//   - integrate_version   = 集成版本号
	//   - model_name          = 设备型号(如 MU5250)
	//
	// 重要:这里 wa_inner_version 会**覆盖**前面 software_version 那条映射的值
	// (mapper signalRules 把 software_version 映射成 wa_inner_version),
	// 让前端面板的"版本号"显示成期望的 BD_CN... 而不是 MU5250_SWV01。
	"wa_inner_version":    "zwrt_common_info.common_config.wa_inner_version",
	"hardware_version_ci": "zwrt_common_info.common_config.hardware_version",
	"integrate_version":   "zwrt_common_info.common_config.integrate_version",
	"common_model_name":   "zwrt_common_info.common_config.model_name",
}

// UCIDeviceInfo 一次性把 ~40 个 uci 字段读出，存成 map[string]any。
//
// 实现策略：分 namespace 调用 `uci show <ns>`，避免 N 次 fork；
// 然后按 uciTargets 的 path 提取对应字段。
func (c *Collector) UCIDeviceInfo() map[string]any {
	out := make(map[string]any, len(uciTargets))

	// 按 namespace 聚合需要读的路径，便于一次性 `uci show`。
	type pathInfo struct {
		key  string // 程序内字段名
		full string // 完整 uci path
	}
	byNS := make(map[string][]pathInfo)
	for k, full := range uciTargets {
		ns := full
		if idx := strings.IndexByte(full, '.'); idx > 0 {
			ns = full[:idx]
		}
		byNS[ns] = append(byNS[ns], pathInfo{key: k, full: full})
	}

	for ns, items := range byNS {
		all, err := c.uci.Show(ns)
		if err != nil || len(all) == 0 {
			// fallback: 单点 get（开发环境/部分 namespace 不存在时）
			for _, it := range items {
				v, err := c.uci.Get(it.full)
				if err == nil && v != "" {
					out[it.key] = v
				}
			}
			continue
		}
		for _, it := range items {
			if v, ok := all[it.full]; ok && v != "" {
				out[it.key] = v
			}
		}
	}
	return out
}

// DataUsage 拉取实时与月流量。
//
// ubus `zwrt_data.get_wwandst` 参数 source_module=web, cid=1, type=4(全部数据)、
// 与 WebSSH-u60pro Main.vue trafficRequest 保持一致。
//
// 真实返回字段(单位均为字节 / 字节每秒):
//
//	real_tx_speed / real_rx_speed         实时上下行速率
//	real_max_tx_speed / real_max_rx_speed 历史最大速率
//	real_tx_bytes / real_rx_bytes         本次会话累计
//	day_tx_bytes / day_rx_bytes           当日累计 (0 点重置)
//	month_tx_bytes / month_rx_bytes       本月累计 (1 日重置)
//	total_tx_bytes / total_rx_bytes       设备生命周期累计
//
// 这些字段会被同时提升到顶层 + 保留嵌套 wan_data_stats; 兼容字段名
// (monthly_/daily_/realtime_) 由 mapper 在归一化阶段补齐。
func (c *Collector) DataUsage() map[string]any {
	info := make(map[string]any)

	if w := c.ubus.Call("zwrt_data", "get_wwandst", map[string]any{
		"source_module": "web",
		"cid":           1,
		"type":          4,
	}); !ubus.HasError(w) {
		info["wan_data_stats"] = w
		// 把真实字段提升到顶层 (来自 WebSSH-u60pro OPENWRT_TRAFFIC_REFERENCE.md)。
		for _, k := range []string{
			"real_tx_speed", "real_rx_speed",
			"real_max_tx_speed", "real_max_rx_speed",
			"real_tx_bytes", "real_rx_bytes",
			"day_tx_bytes", "day_rx_bytes", "day_time",
			"month_tx_bytes", "month_rx_bytes", "month_time",
			"total_tx_bytes", "total_rx_bytes", "total_time",
			"realtime_time",
		} {
			if v, ok := w[k]; ok {
				info[k] = v
			}
		}
	}

	if l := c.ubus.Call("zwrt_data", "get_wwandst_monthlimit", map[string]any{
		"source_module": "web",
		"cid":           1,
	}); !ubus.HasError(l) {
		info["data_limit_settings"] = l
		if v, ok := l["enable"].(float64); ok {
			if v == 1 {
				info["data_volume_limit_switch"] = "1"
				info["flux_data_volume_limit_switch"] = "1"
			} else {
				info["data_volume_limit_switch"] = "0"
				info["flux_data_volume_limit_switch"] = "0"
			}
		}
		if v, ok := l["value"].(string); ok && v != "" {
			var bytesVal float64
			fmt.Sscanf(v, "%f", &bytesVal)
			limitType := 1
			if tv, ok := l["type"].(float64); ok {
				limitType = int(tv)
			}
			divisor := float64(int64(1) << (10 * uint(limitType+1)))
			displayVal := bytesVal / divisor
			multiplier := int64(1) << (10 * uint(limitType-1))
			info["data_volume_limit_size"] = fmt.Sprintf("%.0f_%d", displayVal, multiplier)
		}
		info["data_volume_limit_unit"] = "data"
		if v, ok := l["ratio"].(float64); ok {
			info["data_volume_alert_percent"] = fmt.Sprintf("%d", int(v))
		}
	}

	if cd := c.ubus.Call("zwrt_data", "get_wwandst_clearday", map[string]any{
		"source_module": "web",
		"cid":           1,
	}); !ubus.HasError(cd) {
		if v, ok := cd["clearday"].(float64); ok {
			info["traffic_clear_date"] = fmt.Sprintf("%d", int(v))
		}
		if v, ok := cd["enable"].(float64); ok {
			if v == 1 {
				info["wan_auto_clear_flow_data_switch"] = "on"
			}
		}
	}
	return info
}

// ThermalInfo 拉取热区列表（含 cpu_temp）。
func (c *Collector) ThermalInfo() map[string]any {
	t := c.ubus.Call("zwrt_bsp.thermal", "list", nil)
	if ubus.HasError(t) {
		return map[string]any{}
	}
	return t
}

// SimInfoUbus 通过 ubus zwrt_zte_mdm.api.get_sim_info 拉取 SIM 完整信息。
// 与 zte-agent /api/sim/info 路径一致;作为 UCI zwrt_zte_mdm.sim_info.* 的实时兜底。
func (c *Collector) SimInfoUbus() map[string]any {
	res := c.ubus.Call("zwrt_zte_mdm.api", "get_sim_info", map[string]any{})
	if ubus.HasError(res) {
		return map[string]any{}
	}
	return res
}

// IMEIUbus 通过 ubus zwrt_zte_mdm.api.get_imei 拉取 IMEI。
// 返回去掉外层 wrapper 后的 map(通常含 imei 字段);失败返回空 map。
func (c *Collector) IMEIUbus() map[string]any {
	res := c.ubus.Call("zwrt_zte_mdm.api", "get_imei", map[string]any{})
	if ubus.HasError(res) {
		return map[string]any{}
	}
	return res
}

// ModemMSN 直接读取调制解调器序列号 modem_msn 的 uci 值(去空白); 失败/空返回 ""。
// 比走整张 UCIDeviceInfo 轻量, 供设备 UUID 的稳定派生使用(main 启动时带重试读取)。
func (c *Collector) ModemMSN() string {
	v, err := c.uci.Get("zwrt_zte_mdm.device_info.modem_msn")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// BatteryUbus 通过 ubus zwrt_bsp.battery.list 拉取电池信息。
// 与 zte-agent /api/device/battery-info 路径一致。
func (c *Collector) BatteryUbus() map[string]any {
	res := c.ubus.Call("zwrt_bsp.battery", "list", map[string]any{})
	if ubus.HasError(res) {
		return map[string]any{}
	}
	return res
}

// ChargerUbus 通过 ubus zwrt_bsp.charger.list 拉取充电器/适配器信息。
func (c *Collector) ChargerUbus() map[string]any {
	res := c.ubus.Call("zwrt_bsp.charger", "list", map[string]any{})
	if ubus.HasError(res) {
		return map[string]any{}
	}
	return res
}

// StorageInfo 拉取块设备 + df -h 根分区占用。
func (c *Collector) StorageInfo() map[string]any {
	info := make(map[string]any)
	if b := c.ubus.Call("luci", "getBlockDevices", nil); !ubus.HasError(b) {
		info["block_devices"] = b
	}

	if shell.IsLinuxHost() {
		out, err := shell.Run(context.Background(), 5*time.Second, "df", "-h", "/")
		if err == nil {
			lines := strings.Split(string(out), "\n")
			if len(lines) >= 2 {
				fields := strings.Fields(lines[1])
				if len(fields) >= 4 {
					info["internal_total_storage"] = fields[1]
					info["internal_used_storage"] = fields[2]
					info["internal_available_storage"] = fields[3]
				}
			}
		}
	}
	if _, ok := info["internal_total_storage"]; !ok {
		info["internal_total_storage"] = "0"
		info["internal_used_storage"] = "0"
		info["internal_available_storage"] = "0"
	}
	return info
}

// DeviceStatus 聚合所有 GetXxx 结果，返回一个完整状态 map。
// 首次采集同步完成；后续缓存过期时立即返回上一份数据并在后台刷新，避免状态轮询被慢 ubus 调用阻塞。
const ttlDeviceStatus = time.Second

func (c *Collector) DeviceStatus() map[string]any {
	c.deviceStatusMu.Lock()
	now := time.Now()
	if c.cachedDeviceStatus != nil {
		status := c.cachedDeviceStatus
		if now.Sub(c.deviceStatusCachedAt) >= ttlDeviceStatus && !c.deviceStatusRefreshing {
			c.deviceStatusRefreshing = true
			go c.refreshDeviceStatus()
		}
		c.deviceStatusMu.Unlock()
		return status
	}

	// 首次调用仍在锁内完成，确保页面初始化的一波并发请求只执行一次完整采集。
	status := c.deviceStatusUncached()
	c.cachedDeviceStatus = status
	c.deviceStatusCachedAt = time.Now()
	c.deviceStatusMu.Unlock()
	return status
}

func (c *Collector) refreshDeviceStatus() {
	status := c.deviceStatusUncached()
	c.deviceStatusMu.Lock()
	c.cachedDeviceStatus = status
	c.deviceStatusCachedAt = time.Now()
	c.deviceStatusRefreshing = false
	c.deviceStatusMu.Unlock()
}

// 静态缓存：几乎不变的设备固有信息 (固件号 / IMEI / NFC / 网络制式偏好 / 存储 / UCI配置)
const ttlStatic = 30 * time.Second

// 半动态缓存：变化不频繁但不是实时的数据 (温度 / 设备列表 / SIM状态 / 休眠 / uptime)
const ttlSemi = 5 * time.Second

func (c *Collector) deviceStatusUncached() map[string]any {
	status := make(map[string]any)
	var mu sync.Mutex
	merge := func(m map[string]any) {
		mu.Lock()
		for k, v := range m {
			status[k] = v
		}
		mu.Unlock()
	}

	var simInfo map[string]any
	var sleepInfo map[string]any
	var uciDevInfo map[string]any
	var lanInfo map[string]any

	var wg sync.WaitGroup
	wg.Add(20)

	// ——— 动态数据 ———
	go func() { defer wg.Done(); merge(c.NetworkInfo()) }()
	go func() { defer wg.Done(); merge(c.DataUsage()) }()
	go func() {
		defer wg.Done()
		if bat := c.BatteryUbus(); len(bat) > 0 {
			mu.Lock(); status["battery_info_ubus"] = bat; mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		if charger := c.ChargerUbus(); len(charger) > 0 {
			mu.Lock(); status["charger_info_ubus"] = charger; mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		if cellular := c.CellularDataStatus(); len(cellular) > 0 {
			merge(cellular)
		}
	}()

	// ——— 半动态数据 ———
	go func() { defer wg.Done(); merge(c.cachedMap("system_info", ttlSemi, c.SystemInfo)) }()
	go func() { defer wg.Done(); merge(c.cachedMap("luci_info", ttlSemi, c.LuciInfo)) }()
	go func() { defer wg.Done(); merge(c.cachedMap("thermal_info", ttlSemi, c.ThermalInfo)) }()
	go func() {
		defer wg.Done()
		cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		merge(c.cachedMap("clients_info", ttlSemi, func() map[string]any { return c.ClientsInfo(cctx) }))
	}()
	go func() {
		defer wg.Done()
		sim := c.cachedMap("sim_info_ubus", ttlSemi, c.SimInfoUbus)
		mu.Lock(); simInfo = sim; mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		kctx, kcancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer kcancel()
		metrics := c.cachedKeyLogMetrics("keylog_metrics", ttlSemi, func() KeyLogMetrics { return ReadKeyLogMetrics(kctx) })
		mu.Lock()
		if metrics.QCI != "" {
			status["qci"] = metrics.QCI
			if _, ok := status["QORS_MESSAGE"]; !ok { status["QORS_MESSAGE"] = "QCI: " + metrics.QCI }
		}
		if metrics.AMBR.DLValue != "" {
			status["ambr_dl_max"] = AMBRToMbps(metrics.AMBR.DLValue, metrics.AMBR.DLUnit)
		}
		if metrics.AMBR.ULValue != "" {
			status["ambr_ul_max"] = AMBRToMbps(metrics.AMBR.ULValue, metrics.AMBR.ULUnit)
		}
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		sl := c.cachedMap("sleep_info", ttlSemi, c.SleepInfo)
		mu.Lock(); sleepInfo = sl; mu.Unlock()
	}()

	// ——— 准静态数据 ———
	go func() {
		defer wg.Done()
		orig := c.cachedMap("uci_device_info", ttlStatic, c.UCIDeviceInfo)
		cp := make(map[string]any, len(orig))
		for k, v := range orig { cp[k] = v }
		mu.Lock(); uciDevInfo = cp; status["uci_device_info"] = cp; mu.Unlock()
	}()
	go func() { defer wg.Done(); merge(c.cachedMap("storage_info", ttlStatic, c.StorageInfo)) }()
	go func() {
		defer wg.Done()
		if fw := c.cachedString("fw_version", ttlStatic, FirmwareVersion); fw != "" {
			mu.Lock(); status["zte_fw_version"] = fw; mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		imei := c.cachedMap("imei_info_ubus", ttlStatic, c.IMEIUbus)
		if len(imei) > 0 {
			mu.Lock()
			status["imei_info_ubus"] = imei
			for _, k := range []string{"imei", "imei2"} {
				if v, ok := imei[k]; ok { if _, exists := status[k]; !exists { status[k] = v } }
			}
			mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		supported := c.cachedBool("nfc_support", ttlStatic, c.NfcSupport)
		mu.Lock()
		if supported { status["is_support_nfc_functions"] = "1" } else { status["is_support_nfc_functions"] = "0" }
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		if ns := c.cachedString("net_select", ttlStatic, c.NetSelect); ns != "" {
			mu.Lock(); status["net_select"] = ns; mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		li := c.cachedMap("lan_info", ttlStatic, c.LANInfo)
		mu.Lock(); lanInfo = li; mu.Unlock()
	}()
	go func() { defer wg.Done(); merge(c.GetBandLockInfo()) }()

	wg.Wait()

	// ——— 后处理（全部数据已就绪） ———
	if simInfo != nil && len(simInfo) > 0 {
		status["sim_info_ubus"] = simInfo
		for _, k := range []string{
			"sim_iccid", "iccid", "sim_imsi", "imsi", "msisdn", "sim_msisdn",
			"sim_states", "modem_main_state", "pin_status", "puknumber", "pinnumber",
			"mdm_mcc", "mdm_mnc", "operator", "Operator",
			"current_sim_slot", "support_dual_sim", "sim1_provision_state", "sim2_provision_state",
		} {
			if v, ok := simInfo[k]; ok {
				if _, exists := status[k]; !exists { status[k] = v }
			}
		}
		// 优先读 current_sim_slot;某些固件不带这字段而是直接给 sim_slot,做兜底。
		slotRaw, slotOk := simInfo["current_sim_slot"]
		if !slotOk {
			slotRaw, slotOk = simInfo["sim_slot"]
		}
		if slotOk {
			slotNum := 0
			switch val := slotRaw.(type) {
			case float64:
				slotNum = int(val)
			case int:
				slotNum = val
			case string:
				fmt.Sscanf(val, "%d", &slotNum)
			}
			if fe, ok := UbusSlotToFrontend(slotNum); ok {
				status["sim_slot"] = fe
			} else {
				// 设备处于无效态 (e.g. ubus 返回 active_slot:0, 卡槽尚未激活)。
				// 留个 debug 信息便于排查, UI 上回落到原值——通常会被前端解读为 SIM1。
				log.Debug("sim_slot invalid from ubus, falling back to raw", "raw", slotRaw)
				status["sim_slot"] = slotRaw
			}
		}
	}
	if sleepInfo != nil && len(sleepInfo) > 0 {
		for _, k := range []string{"sleep_time", "ufiSleepTime", "sysIdleTimeToSleep"} {
			if v, ok := sleepInfo[k]; ok { status["sleep_sysIdleTimeToSleep"] = v; break }
		}
		if v, ok := sleepInfo["sleep_mode"]; ok { status["sleep_mode"] = v }
	}
	if sys, ok := status["system_info"].(map[string]any); ok {
		if v, ok := sys["uptime"]; ok { status["uptime"] = v }
		if v, ok := sys["localtime"]; ok { status["localtime"] = v }
	}
	if uciDevInfo != nil && lanInfo != nil && len(lanInfo) > 0 {
		if v, ok := lanInfo["ipaddr"]; ok { uciDevInfo["lan_ipaddr"] = fmt.Sprintf("%v", v) }
		if v, ok := lanInfo["netmask"]; ok { uciDevInfo["lan_netmask"] = fmt.Sprintf("%v", v) }
		if v, ok := lanInfo["zte_start"]; ok { uciDevInfo["dhcpStart"] = fmt.Sprintf("%v", v) }
		if v, ok := lanInfo["zte_end"]; ok { uciDevInfo["dhcpEnd"] = fmt.Sprintf("%v", v) }
		if v, ok := lanInfo["leasetime"]; ok { uciDevInfo["dhcpLease_hour"] = fmt.Sprintf("%v", v) }
		if v, ok := lanInfo["ignore"]; ok {
			if fmt.Sprintf("%v", v) == "0" { uciDevInfo["dhcpEnabled"] = "1" } else { uciDevInfo["dhcpEnabled"] = "0" }
		}
	}
	if uciInfo, ok := status["uci_device_info"].(map[string]any); ok {
		if v, ok := uciInfo["dhcpEnabled"]; ok {
			if fmt.Sprintf("%v", v) == "0" { uciInfo["dhcpEnabled"] = "1" } else { uciInfo["dhcpEnabled"] = "0" }
		}
		if v, ok := uciInfo["dhcpLease_hour"]; ok {
			seconds := 0
			switch val := v.(type) {
			case string: fmt.Sscanf(val, "%d", &seconds)
			case float64: seconds = int(val)
			case int: seconds = val
			}
			if seconds > 0 { uciInfo["dhcpLease_hour"] = fmt.Sprintf("%dh", seconds/3600) }
		}
	}

	return status
}

// Reboot 调 `ubus call zwrt_mc.device.manager device_reboot '{"moduleName": "web"}'`。注意：调用成功后设备会立即重启。
func (c *Collector) Reboot() map[string]any {
	return c.ubus.Call("zwrt_mc.device.manager", "device_reboot", map[string]any{"moduleName": "web"})
}

// Poweroff 调 `ubus call zwrt_mc.device.manager device_poweroff`。注意：调用成功后设备会立即关机。
func (c *Collector) Poweroff() map[string]any {
	return c.ubus.Call("zwrt_mc.device.manager", "device_poweroff", map[string]any{"moduleName": "web"})
}

// SetDataConnection 拉起/断开蜂窝数据拨号 (frontend CONNECT_NETWORK / DISCONNECT_NETWORK)。
//
// ubus 签名: zwrt_data.set_wwaniface {enable: Integer, source_module: String, cid: Integer, ...}
//
//	enable=1 开启数据, enable=0 关闭数据。
func (c *Collector) SetDataConnection(enable bool) error {
	val := 0
	if enable {
		val = 1
	}
	res := c.ubus.Call("zwrt_data", "set_wwaniface", map[string]any{
		"enable":        val,
		"source_module": "WEBUI",
		"cid":           1,
	})
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New("set_wwaniface wwan_enabled failed")
	}
	return nil
}

// SetUSBMode 透传给 `ubus call zwrt_bsp.usb set`, payload 由调用方组装。
// 与 zte-agent usb.rs:13-22 行为对齐: 不做校验, 不 reload。
func (c *Collector) SetUSBMode(payload map[string]any) error {
	res := c.ubus.Call("zwrt_bsp.usb", "set", payload)
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New("zwrt_bsp.usb set failed")
	}
	return nil
}

// SetWWANIface 透传给 `ubus call zwrt_data set_wwaniface`, 用来翻 roam_setting_option 等
// 蜂窝拨号侧字段。调用前先 get_wwaniface 读全量再合并, 避免清掉未指定的字段。
//
// 适用场景: 漫游开关、SET_CONNECTION_MODE 这类 "改一个字段, 其它保持" 的 goform 调用。
func (c *Collector) SetWWANIface(overrides map[string]any) error {
	cur := c.ubus.Call("zwrt_data", "get_wwaniface", map[string]any{
		"source_module":  "web",
		"cid":            1,
		"connect_status": "",
	})
	if ubus.HasError(cur) {
		cur = map[string]any{}
	}
	cur["source_module"] = "WEBUI"
	cur["cid"] = 1
	for k, v := range overrides {
		cur[k] = v
	}
	delete(cur, "error")
	res := c.ubus.Call("zwrt_data", "set_wwaniface", cur)
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New("set_wwaniface failed")
	}
	return nil
}

// SetLANPara 调 `ubus call zwrt_router.api router_set_lan_para`,
// 与 open-u60-pro router.rs:82-91 router_lan_set 等价: 透传整个 payload, 固件层自己 reload。
//
// 重要: router_set_lan_para 可能只做 uci set 不做 uci commit,
// 导致 uci show 读不到最新值。调用后显式 commit dhcp + network 保证持久化。
func (c *Collector) SetLANPara(payload map[string]any) error {
	res := c.ubus.Call("zwrt_router.api", "router_set_lan_para", payload)
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New("router_set_lan_para failed")
	}
	_ = c.uci.Commit("dhcp", "network")
	return nil
}

// --- APN 辅助函数 ---

// extractAPNList 从 ubus 返回的 apn_list 数组提取 []map。
func extractAPNList(res map[string]any) []map[string]any {
	if ubus.HasError(res) {
		return nil
	}
	arr, ok := res["apn_list"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// apnStringField 安全取 map 中的字符串值。
func apnStringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return fmt.Sprint(m[key])
}

// formatAPNConfig 把单条 APN 条目格式化为 ($)-分隔的 goform 风格字符串:
//
//	profilename($)wanapn($)wan_dial($)apn_select($)authMode($)username($)password($)pdpType
func formatAPNConfig(apn map[string]any) string {
	return strings.Join([]string{
		fmt.Sprint(apn["name"]),
		fmt.Sprint(apn["apn"]),
		"*99#",
		"manual",
		apnAuthModeStr(apn["auth_mode"]),
		fmt.Sprint(apn["username"]),
		fmt.Sprint(apn["password"]),
		apnPdpTypeStr(apn["pdp_type"]),
	}, "($)")
}

// apnAuthModeStr 把 ubus auth_mode 值 (int 或 string) 转为前端小写字符串。
func apnAuthModeStr(v any) string {
	switch val := v.(type) {
	case float64:
		switch int(val) {
		case 1:
			return "pap"
		case 2:
			return "chap"
		case 3:
			return "pap_chap"
		default:
			return "none"
		}
	case string:
		return strings.ToLower(strings.TrimSpace(val))
	default:
		return "none"
	}
}

// apnPdpTypeStr 把 ubus pdp_type 值 (int 或 string) 轉为前端 "IP"/"IPv6"/"IPv4v6"。
func apnPdpTypeStr(v any) string {
	switch val := v.(type) {
	case float64:
		switch int(val) {
		case 0:
			return "IP"
		case 1:
			return "IPv6"
		default:
			return "IPv4v6"
		}
	case string:
		s := strings.ToUpper(strings.TrimSpace(val))
		switch s {
		case "IP", "IPV4":
			return "IP"
		case "IPV6":
			return "IPv6"
		default:
			if s != "" {
				return val
			}
			return "IPv4v6"
		}
	default:
		return "IPv4v6"
	}
}

// apnPdpTypeInt 把前端字符串 PDP 类型转为 ubus 整数。
func apnPdpTypeInt(s string) int {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "IP", "IPV4":
		return 0
	case "IPV6":
		return 1
	default:
		return 2
	}
}

// apnAuthModeInt 把前端字符串鉴权方式转为 ubus 整数。
func apnAuthModeInt(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pap":
		return 1
	case "chap":
		return 2
	case "pap_chap", "papchap":
		return 3
	default:
		return 0
	}
}

// apnTransformSavePayload 把前端 goform 风格的 save payload 转为 ubus add/modify_manu_apn 参数。
func apnTransformSavePayload(payload map[string]any) map[string]any {
	out := map[string]any{}
	if v, ok := payload["profile_name"].(string); ok {
		out["profilename"] = v
	}
	if v, ok := payload["apn_wan_apn"].(string); ok {
		out["wanapn"] = v
	}
	if v, ok := payload["apn_ppp_username"].(string); ok {
		out["username"] = v
	}
	if v, ok := payload["apn_ppp_passwd"].(string); ok {
		out["password"] = v
	}
	if v, ok := payload["apn_pdp_type"].(string); ok {
		out["pdpType"] = apnPdpTypeInt(v)
		out["roamingPdpType"] = apnPdpTypeInt(v)
	}
	if v, ok := payload["apn_ppp_auth_mode"].(string); ok {
		out["pppAuthMode"] = apnAuthModeInt(v)
	}
	return out
}

// APNInfo 从 zwrt_apn_object 拉取 APN 模式、自动/手动列表及当前激活项，
// 返回前端 goform 协议所需的全部字段 (apn_mode / APN_config0..19 / apn_wan_apn …)。
// 结果缓存 30 秒，写操作后自动失效。
func (c *Collector) APNInfo() map[string]any {
	return c.cachedMap("apn_info", ttlStatic, func() map[string]any {
		out := map[string]any{}

		// 1. apn_mode
		modeRes := c.ubus.Call("zwrt_apn_object", "get_apn_mode", map[string]any{})
		apnMode := "auto"
		if !ubus.HasError(modeRes) {
			switch v := modeRes["apn_mode"].(type) {
			case float64:
				if int(v) == 1 {
					apnMode = "manual"
				}
			case string:
				if v == "1" || strings.EqualFold(v, "manual") {
					apnMode = "manual"
				}
			}
		}
		out["apn_mode"] = apnMode

		// 2. 手动 APN 列表
		manuList := extractAPNList(c.ubus.Call("zwrt_apn_object", "getManuApnList", map[string]any{}))

		// 3. 自动 APN 列表
		autoList := extractAPNList(c.ubus.Call("zwrt_apn_object", "getAutoApnList", map[string]any{}))

		// 4. 当前激活的手动 APN ID
		enRes := c.ubus.Call("zwrt_apn_object", "get_enabled_manu_apn_id", map[string]any{})
		enID := apnStringField(enRes, "profileId")
		if enID == "" {
			enID = apnStringField(enRes, "id")
		}

		// 5. 填充 APN_config0..19 (手动列表, ($)-分隔)
		for i, apn := range manuList {
			if i >= 20 {
				break
			}
			out[fmt.Sprintf("APN_config%d", i)] = formatAPNConfig(apn)
		}

		// 6. 填充 ipv6_APN_config0..19 (自动列表, 同样格式)
		for i, apn := range autoList {
			if i >= 20 {
				break
			}
			out[fmt.Sprintf("ipv6_APN_config%d", i)] = formatAPNConfig(apn)
		}

		// 7. 当前激活 APN 信息
		var active map[string]any
		if enID != "" {
			for _, apn := range manuList {
				if fmt.Sprint(apn["id"]) == enID {
					active = apn
					break
				}
			}
		}
		if active == nil && len(manuList) > 0 {
			active = manuList[0]
		}
		if active == nil && len(autoList) > 0 {
			active = autoList[0]
		}
		if active != nil {
			name := fmt.Sprint(active["name"])
			addr := fmt.Sprint(active["apn"])
			auth := apnAuthModeStr(active["auth_mode"])
			uname := fmt.Sprint(active["username"])
			pwd := fmt.Sprint(active["password"])
			pdp := apnPdpTypeStr(active["pdp_type"])

			out["apn_wan_apn"] = addr
			out["apn_ipv6_wan_apn"] = addr
			out["apn_m_profile_name"] = name
			out["m_profile_name"] = name
			out["profile_name"] = name
			out["profile_name_ui"] = name
			out["apn_ppp_auth_mode"] = auth
			out["ppp_auth_mode_ui"] = strings.ToUpper(auth)
			out["apn_ppp_username"] = uname
			out["ppp_username_ui"] = uname
			out["apn_ppp_passwd"] = pwd
			out["ppp_passwd_ui"] = pwd
			out["apn_pdp_type"] = pdp
			out["pdp_type_ui"] = pdp
			out["wan_apn_ui"] = addr
		}

		// 8. 自动 APN 元数据
		if len(autoList) > 0 {
			out["apn_auto_profile"] = fmt.Sprint(autoList[0]["name"])
		}
		out["apn_interface_version"] = "1"
		out["apn_num_preset"] = fmt.Sprint(len(autoList))

		return out
	})
}

// InvalidateAPNCache 清除 APN 缓存, 写操作后调用。
func (c *Collector) InvalidateAPNCache() {
	c.callCacheMu.Lock()
	delete(c.callCache, "apn_info")
	c.callCacheMu.Unlock()
}

// resolveAPNProfileId 根据 payload 中的 index 从手动 APN 列表查找对应 profileId。
func (c *Collector) resolveAPNProfileId(payload map[string]any) string {
	if pid, ok := payload["profileId"].(string); ok && pid != "" {
		return pid
	}
	idx := -1
	switch v := payload["index"].(type) {
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			idx = n
		}
	case float64:
		idx = int(v)
	case int:
		idx = v
	}
	if idx < 0 {
		return ""
	}
	manuList := extractAPNList(c.ubus.Call("zwrt_apn_object", "getManuApnList", map[string]any{}))
	if idx < len(manuList) {
		return fmt.Sprint(manuList[idx]["id"])
	}
	return ""
}

// APN 操作映射 — 前端 goform 字段名 → ubus 方法 + 参数转换。
//
// 前端发送的字段名 (ZTE goform 风格) 与 ubus 签名不同:
//   - profile_name → profilename
//   - apn_wan_apn  → wanapn
//   - apn_ppp_auth_mode "none/pap/chap" → pppAuthMode 0/1/2
//   - apn_pdp_type "IP/IPv6/IPv4v6" → pdpType 0/1/2
//   - index → profileId (查表转换)
func (c *Collector) APNOperation(action string, payload map[string]any) error {
	// 0. 如果带 apn_mode, 先切模式
	if modeStr, ok := payload["apn_mode"].(string); ok && modeStr != "" {
		modeInt := 0
		if strings.EqualFold(modeStr, "manual") {
			modeInt = 1
		}
		res := c.ubus.Call("zwrt_apn_object", "set_apn_mode", map[string]any{"apn_mode": modeInt})
		if ubus.HasError(res) {
			return fmt.Errorf("set_apn_mode: %v", res["error"])
		}
		c.InvalidateAPNCache()
	}
	if action == "" {
		return nil
	}

	switch action {
	case "delete":
		pid := c.resolveAPNProfileId(payload)
		if pid == "" {
			return errors.New("delete: cannot resolve profileId")
		}
		res := c.ubus.Call("zwrt_apn_object", "delete_manu_apn", map[string]any{"profileId": pid})
		if ubus.HasError(res) {
			return fmt.Errorf("delete_manu_apn: %v", res["error"])
		}
		c.InvalidateAPNCache()

	case "set_default":
		pid := c.resolveAPNProfileId(payload)
		if pid == "" {
			return errors.New("set_default: cannot resolve profileId")
		}
		res := c.ubus.Call("zwrt_apn_object", "enable_manu_apn_id", map[string]any{"profileId": pid})
		if ubus.HasError(res) {
			return fmt.Errorf("enable_manu_apn_id: %v", res["error"])
		}
		c.InvalidateAPNCache()

	case "save":
		ubusPayload := apnTransformSavePayload(payload)
		isModify := false
		if idx, ok := payload["index"]; ok && !isZeroIndex(idx) {
			isModify = true
		}
		if isModify {
			pid := c.resolveAPNProfileId(payload)
			if pid == "" {
				return errors.New("modify: cannot resolve profileId")
			}
			ubusPayload["profileId"] = pid
			res := c.ubus.Call("zwrt_apn_object", "modify_manu_apn", ubusPayload)
			if ubus.HasError(res) {
				return fmt.Errorf("modify_manu_apn: %v", res["error"])
			}
		} else {
			res := c.ubus.Call("zwrt_apn_object", "add_manu_apn", ubusPayload)
			if ubus.HasError(res) {
				return fmt.Errorf("add_manu_apn: %v", res["error"])
			}
		}
		c.InvalidateAPNCache()

	default:
		return fmt.Errorf("unknown apn_action %q", action)
	}
	return nil
}

// isZeroIndex 判断 payload["index"] 是否为 0/""/缺失 (新增模式的标记)。
func isZeroIndex(v any) bool {
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		return s == "" || s == "0"
	case float64:
		return x == 0
	case int:
		return x == 0
	}
	return false
}

// SetNetworkMode 下发网络制式偏好。
//
// 与 ZTE Web 原生 service_rpc.js setBearerPreference 对齐:
//
//	ubus call zte_nwinfo_api nwinfo_set_netselect '{"net_select":"WL_AND_5G"}'
//
// 直接传前端字符串 (WL_AND_5G / LTE_AND_5G / Only_5G / WCDMA_AND_LTE / Only_LTE / Only_WCDMA),
// 不再转 operate_mode 数值。
func (c *Collector) SetNetworkMode(mode string) map[string]any {
	return c.ubus.Call("zte_nwinfo_api", "nwinfo_set_netselect", map[string]any{
		"net_select": mode,
	})
}

// TotalCellularBytes 返回 modem 自启动起的累计 rx+tx 字节数。
// 这是单调递增计数器, 仅在 modem 重启或 SIM 切换时归零, 供蜂窝流量历史采样器使用。
// 取值优先 ubus zwrt_data.get_wwandst 的 total_rx_bytes+total_tx_bytes,
// 缺失时回退到 monthly_*。无可用数据返回 0。
func (c *Collector) TotalCellularBytes() int64 {
	u := c.DataUsage()
	if u == nil {
		return 0
	}
	get := func(m map[string]any, k string) int64 {
		switch t := m[k].(type) {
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
	total := get(u, "total_rx_bytes") + get(u, "total_tx_bytes")
	if total > 0 {
		return total
	}
	if w, ok := u["wan_data_stats"].(map[string]any); ok {
		total = get(w, "total_rx_bytes") + get(w, "total_tx_bytes")
		if total > 0 {
			return total
		}
	}
	// 末位兜底: month_* 是 ubus zwrt_data.get_wwandst 的真实字段。
	return get(u, "month_rx_bytes") + get(u, "month_tx_bytes")
}

// SleepInfo 获取休眠设置。
// 实际 UCI 配置 (zwrt_sleep):
//   - zwrt_sleep.ztmp_time.SysIdTime     → 休眠时间 (秒), "-1" = 禁用
//   - zwrt_sleep.ztmp_switch.sleepSwitch → 休眠开关 ("0"=关 / "1"=开)
//   - zwrt_sleep.ztmp_switch.wakeupSwitch → 唤醒开关
//   - zwrt_sleep.ztmp_interval.timerInterval → 定时器间隔
//   - zwrt_sleep.ztmp_status.sleepStatus → 当前状态 (wakeup/sleep)
func (c *Collector) SleepInfo() map[string]any {
	out := map[string]any{}
	// 优先级 P0: 实际存在的 UCI 路径
	tryPaths := [][]string{
		{"zwrt_sleep.ztmp_time.SysIdTime", "sleep_time"},
		{"zwrt_sleep.ztmp_switch.sleepSwitch", "sleep_mode"},
		{"zwrt_sleep.ztmp_switch.wakeupSwitch", "wakeup_switch"},
		{"zwrt_sleep.ztmp_interval.timerInterval", "timer_interval"},
		{"zwrt_sleep.ztmp_status.sleepStatus", "sleep_status"},
	}
	for _, p := range tryPaths {
		if _, exists := out[p[1]]; exists {
			continue
		}
		if v, err := c.uci.Get(p[0]); err == nil && v != "" {
			out[p[1]] = v
		}
	}
	// P1: 如果 UCI 都读不到, 尝试 ubus zwrt_zte_sleep_faw.power_status
	if len(out) == 0 {
		res := c.ubus.Call("zwrt_zte_sleep_faw", "power_status", nil)
		if !ubus.HasError(res) {
			for k, v := range res {
				out[k] = v
			}
		}
	}
	return out
}

// SetSleepTime 设置休眠时间。
// ubus 签名: zwrt_zte_sleep_faw.wakelock.set_ufi_sleep {ufiSleepTime: String}
// ufiSleepTime: 秒数 (如 "300") 或 "0" 关闭。
func (c *Collector) SetSleepTime(sleepMode, sleepTime string) map[string]any {
	timeVal := sleepTime
	if sleepMode == "0" {
		timeVal = "0"
	}
	return c.ubus.Call("zwrt_zte_sleep_faw.wakelock", "set_ufi_sleep", map[string]any{
		"ufiSleepTime": timeVal,
	})
}

// SIM 卡槽索引制度的统一入口。
//
// 前端 HTML <option value> 用 0-indexed (0=SIM1, 1=SIM2);
// ubus zwrt_zte_mdm.api 用 1-indexed (1=SIM1, 2=SIM2)。
// 历史上读/写两条路径各自手写转换, 出过一次"前端发 0 → 后端原样透传给 ubus →
// ubus 拿到 active_slot:0 → SET 失败" 的事故 (active_flag:1, active_slot:0)。
// 现在把转换收敛到下面两个 helper, handler 和 collector 内部都只能引这两个,
// 杜绝再有人手写错。
//
// FrontendSlotToUbus 把前端 0/1 转成 ubus 1/2。
// 同时容忍传入已经是 1-indexed 的 1/2 (兼容旧前端直接发 1/2 的可能)。
// ok=false 表示输入不在 0/1/2 范围。
func FrontendSlotToUbus(frontend int) (ubus int, ok bool) {
	switch frontend {
	case 0:
		return 1, true
	case 1:
		return 2, true
	case 2:
		return 2, true
	default:
		return 0, false
	}
}

// UbusSlotToFrontend 把 ubus 1/2 转成前端 0/1。
// ubus 报 0 或负值时返回 -1, false (表示"无效", 由调用方决定回落或忽略)。
func UbusSlotToFrontend(ubus int) (frontend int, ok bool) {
	if ubus < 1 {
		return -1, false
	}
	return ubus - 1, true
}

// SetSimSlot 切换 SIM 卡槽。
// ZTE 原生用 zwrt_mdm_change_provision_session, 需要两步: 先禁用旧卡, 再启用新卡。
// ubus 签名: zwrt_zte_mdm.api.zwrt_mdm_change_provision_session {active_slot: Integer, active_flag: Integer}
func (c *Collector) SetSimSlot(slot int) map[string]any {
	oldSlot := 2
	if slot == 2 {
		oldSlot = 1
	}
	c.ubus.Call("zwrt_zte_mdm.api", "zwrt_mdm_change_provision_session", map[string]any{
		"active_slot": oldSlot,
		"active_flag": 0,
	})
	res := c.ubus.Call("zwrt_zte_mdm.api", "zwrt_mdm_change_provision_session", map[string]any{
		"active_slot": slot,
		"active_flag": 1,
	})
	if ubus.HasError(res) {
		return res
	}
	return map[string]any{"result": "success"}
}

// WWANConnectionStatus 获取数据连接状态与漫游设置。
// ubus 签名: zwrt_data.get_wwaniface {source_module: String, cid: Integer, connect_status: String}
// 返回 {connect_status: String, enable: Integer, roam_enable: Integer, ...}
func (c *Collector) WWANConnectionStatus() map[string]any {
	res := c.ubus.Call("zwrt_data", "get_wwaniface", map[string]any{
		"source_module":  "web",
		"cid":            1,
		"connect_status": "",
	})
	if ubus.HasError(res) {
		return map[string]any{}
	}
	return res
}

// CellularDataStatus 归一化移动数据的实际连接状态。
// U60Pro WebUI 按 connect_status 回显移动数据开关；get_wwaniface.enable 是写入参数，
// 设备可能同时返回 enable=0 和 connect_status=ipv4_ipv6_connected，不能单独拿 enable 判断。
func (c *Collector) CellularDataStatus() map[string]any {
	return normalizeWWANStatus(c.WWANConnectionStatus())
}

func normalizeWWANStatus(wwan map[string]any) map[string]any {
	if len(wwan) == 0 {
		return map[string]any{}
	}

	status := make(map[string]any, 6)
	enabled, enableKnown := parseWWANEnabled(wwan["enable"])
	connectionKnown := false
	if raw, ok := wwan["connect_status"]; ok {
		connectStatus := strings.TrimSpace(fmt.Sprintf("%v", raw))
		if connectStatus != "" {
			status["cellular_connect_status"] = connectStatus
			status["ppp_status"] = connectStatus
			if connected, known := parseWWANConnected(connectStatus); known {
				connectionKnown = true
				if connected {
					status["cellular_data_switch"] = "on"
				} else {
					status["cellular_data_switch"] = "off"
				}
			}
		}
	}
	// 少数固件不返回 connect_status，才使用 enable 作为兼容兜底。
	if !connectionKnown && enableKnown {
		if enabled {
			status["cellular_data_switch"] = "on"
		} else {
			status["cellular_data_switch"] = "off"
		}
	}

	if raw, ok := wwan["roam_enable"]; ok {
		roamEnabled, roamKnown := parseWWANEnabled(raw)
		if roamKnown {
			roamValue := "off"
			if roamEnabled {
				roamValue = "on"
			}
			status["roam_setting_option"] = roamValue
			status["dial_roam_setting_option"] = roamValue
		}
	}
	return status
}

func parseWWANEnabled(raw any) (bool, bool) {
	value := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", raw)))
	switch value {
	case "1", "on", "true", "enabled":
		return true, true
	case "0", "off", "false", "disabled":
		return false, true
	default:
		return false, false
	}
}

func parseWWANConnected(raw any) (bool, bool) {
	value := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", raw)))
	switch value {
	case "connected", "ppp_connected", "ipv4_connected", "ipv6_connected", "ipv4_ipv6_connected":
		return true, true
	case "disconnected", "ppp_disconnected", "ipv4_disconnected", "ipv6_disconnected", "ipv4_ipv6_disconnected",
		"disconnecting", "idle", "init", "failed", "failure", "down":
		return false, true
	default:
		if strings.Contains(value, "disconnect") || strings.Contains(value, "fail") {
			return false, true
		}
		return false, false
	}
}

// NetSelect 获取当前网络制式偏好。
// 优先 UCI 直读, 再尝试 ubus zte_nwinfo_api nwinfo_get_netinfo (返回 net_select 字段),
// 最后回退 nwinfo_get_mode 反查。
func (c *Collector) NetSelect() string {
	// P0: UCI 直读
	if v, err := c.uci.Get("zwrt_zte_mdm.nwinfo.net_select"); err == nil && v != "" {
		return v
	}
	// P1: nwinfo_get_netinfo 直接返回 net_select 字段
	res := c.ubus.Call("zte_nwinfo_api", "nwinfo_get_netinfo", nil)
	if !ubus.HasError(res) {
		if v, ok := res["net_select"].(string); ok && v != "" {
			return v
		}
	}
	// P2: nwinfo_get_mode 反查 operate_mode → 字符串
	res2 := c.ubus.Call("zte_nwinfo_api", "nwinfo_get_mode", nil)
	if !ubus.HasError(res2) {
		if v, ok := res2["operate_mode"].(string); ok && v != "" {
			revMap := map[string]string{
				"0": "WL_AND_5G", "1": "LTE_AND_5G", "2": "Only_5G",
				"3": "WCDMA_AND_LTE", "4": "Only_LTE", "5": "Only_WCDMA",
			}
			if s, ok := revMap[v]; ok {
				return s
			}
			return v
		}
	}
	return ""
}

// NfcSupport 检测设备是否支持 NFC 功能。
// 尝试调用 zwrt_nfc.zwrt_nfc_wifi_get, 成功则认为支持。
func (c *Collector) NfcSupport() bool {
	res := c.ubus.Call("zwrt_nfc", "zwrt_nfc_wifi_get", nil)
	return !ubus.HasError(res)
}

// RouterIP 返回设备 LAN IP（供需要回显设备地址的接口使用）。
// 顺序：lan_interface.ipv4-address[0].address → uci get network.lan.ipaddr → 192.168.0.1。
func (c *Collector) RouterIP() string {
	info := c.NetworkInfo()
	if lan, ok := info["lan_interface"].(map[string]any); ok {
		if arr, ok := lan["ipv4-address"].([]any); ok && len(arr) > 0 {
			if first, ok := arr[0].(map[string]any); ok {
				if addr, ok := first["address"].(string); ok && addr != "" {
					return addr
				}
			}
		}
	}
	if v, err := c.uci.Get("network.lan.ipaddr"); err == nil && v != "" {
		return v
	}
	return "192.168.0.1"
}

// LANInfo 通过 ubus zwrt_router.api.router_get_lan_info 读取当前 LAN/DHCP 运行时配置。
// 与 UCI 不同, ubus 读取的是内存中的实时状态, 不受 uci commit 影响。
func (c *Collector) LANInfo() map[string]any {
	res := c.ubus.Call("zwrt_router.api", "router_get_lan_info", nil)
	if ubus.HasError(res) {
		return map[string]any{}
	}
	return res
}

// GetLoginSalt 从设备获取登录 salt（随机挑战值 zte_web_sault）。
// ubus 签名: zwrt_web.web_login_info {}
// 返回 {zte_web_sault: String, ...}
func (c *Collector) GetLoginSalt() (string, error) {
	res := c.ubus.Call("zwrt_web", "web_login_info", nil)
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return "", fmt.Errorf("web_login_info: %s", errStr)
		}
		return "", fmt.Errorf("web_login_info failed")
	}
	salt, ok := res["zte_web_sault"].(string)
	if !ok || salt == "" {
		return "", fmt.Errorf("zte_web_sault not found in web_login_info response")
	}
	return salt, nil
}

// SetLoginState 存储登录成功后的密码哈希和设备 ubus 会话。
func (c *Collector) SetLoginState(hash, session string) {
	c.sessionMu.Lock()
	c.lastLoginHash = strings.ToUpper(hash)
	c.lastLoginSession = strings.TrimSpace(session)
	c.loginSessionValid = c.lastLoginSession != ""
	c.loginSessionCheckedAt = time.Now()
	c.sessionMu.Unlock()
}

// GetLoginHash 获取存储的登录哈希。
func (c *Collector) GetLoginHash() string {
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	return c.lastLoginHash
}

// ClearLoginState 清除已经失效或主动退出的设备登录状态。
func (c *Collector) ClearLoginState() {
	c.sessionMu.Lock()
	c.lastLoginHash = ""
	c.lastLoginSession = ""
	c.loginSessionValid = false
	c.loginSessionCheckedAt = time.Time{}
	c.sessionMu.Unlock()
}

const loginSessionCheckTTL = 30 * time.Second

// LoginSessionValid 使用上次登录取得的 ubus_rpc_session 发起只读权限探测。
// 官方后台重新登录会替换旧会话；此处只做轻量权限查询，不触发重新登录。
func (c *Collector) LoginSessionValid() (bool, error) {
	now := time.Now()
	c.sessionMu.Lock()
	session := c.lastLoginSession
	cachedValid := c.loginSessionValid
	if session == "" {
		c.sessionMu.Unlock()
		return false, nil
	}
	if !c.loginSessionCheckedAt.IsZero() && now.Sub(c.loginSessionCheckedAt) < loginSessionCheckTTL {
		valid := c.loginSessionValid
		c.sessionMu.Unlock()
		return valid, nil
	}
	c.sessionMu.Unlock()

	valid, err := probeLoginSession(session)
	if err != nil {
		// 部分 ZTE Web 会话无权调用 session.access，会返回 Access denied。
		// 这只能说明探测方法不可用，不能据此把刚登录成功的会话判为失效。
		c.sessionMu.Lock()
		if c.lastLoginSession == session {
			cachedValid = c.loginSessionValid
			c.loginSessionCheckedAt = now
		}
		c.sessionMu.Unlock()
		return cachedValid, nil
	}

	c.sessionMu.Lock()
	if c.lastLoginSession == session {
		c.loginSessionValid = valid
		c.loginSessionCheckedAt = now
	}
	c.sessionMu.Unlock()
	return valid, nil
}

// ValidateLogin 通过 ubus zwrt_web.web_login 验证设备 WEB 登录密码。
// password 是前端计算的 SHA256(SHA256(明文密码) + salt)，小写 hex。
// 内部转为大写后调用 ubus（设备期望大写 hex）。
// 返回设备 ubus_rpc_session 表示密码正确，非 nil error 表示密码错误或调用失败。
func (c *Collector) ValidateLogin(password string) (string, error) {
	upperPwd := strings.ToUpper(password)
	res := c.ubus.Call("zwrt_web", "web_login", map[string]any{
		"password": upperPwd,
	})
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return "", fmt.Errorf("web_login: %s", errStr)
		}
		return "", fmt.Errorf("web_login failed")
	}
	if resultCode, ok := loginResultCode(res["result"]); ok && resultCode != 0 {
		return "", fmt.Errorf("web_login rejected: result=%d", resultCode)
	}
	session, _ := res["ubus_rpc_session"].(string)
	session = strings.TrimSpace(session)
	if session == "" {
		return "", fmt.Errorf("web_login succeeded without ubus_rpc_session")
	}
	return session, nil
}

func loginResultCode(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case float32:
		return int(v), true
	case float64:
		return int(v), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err == nil
	default:
		return 0, false
	}
}

// ChangeWebPassword 通过 ubus zwrt_web.web_change_password 修改设备 WEB 管理密码。
//
// ubus 签名: zwrt_web.web_change_password {
//   user: String, password_old: String, password_new: String,
//   login_timeout: String, username_old: String, username_new: String
// }
//
// 前端发送的是 SHA256(明文密码) 的小写 hex, 内部转为大写后调用 ubus。
func (c *Collector) ChangeWebPassword(oldHash, newHash string) error {
	res := c.ubus.Call("zwrt_web", "web_change_password", map[string]any{
		"password_old": strings.ToUpper(oldHash),
		"password_new": strings.ToUpper(newHash),
	})
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return fmt.Errorf("web_change_password: %s", errStr)
		}
		return fmt.Errorf("web_change_password failed")
	}
	if result, ok := res["result"].(string); ok && result != "success" {
		return fmt.Errorf("web_change_password: %s", result)
	}
	return nil
}
