package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/device"
	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/mapper"
	"github.com/local/ufi-tools-u60pro/internal/sms"
	"github.com/local/ufi-tools-u60pro/internal/ubus"
	"github.com/local/ufi-tools-u60pro/internal/util"
)

// goformState 维护 ZTE goform 协议握手所需的随机 token：
//   - LD：进程启动时生成一次，前端登录时取来与 password 做 SHA256 二次哈希；
//   - RD：每次 cmd=RD 请求都重新生成，用于计算 AD（POST 时 ad-hoc 鉴权值）。
//
// 这里只是模拟原 ZTE Web 后端的握手协议，让前端无感切换到我们的实现；
// 我们项目的真实鉴权由 KanoAuth 中间件完成，与 LD/RD 无关。
type goformState struct {
	mu sync.RWMutex
	ld string
	rd string
}

// newGoformState 启动时由 router.New 调用。
func newGoformState() *goformState {
	return &goformState{
		ld: util.RandomHex(8),
	}
}

func (g *goformState) LD() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.ld
}

// RotateRD 重新生成 RD 并返回新值。
func (g *goformState) RotateRD() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rd = util.RandomHex(8)
	return g.rd
}

// handleGoformGet: GET /api/goform/goform_get_cmd_process
//
// 主要分支：
//   - cmd=LD：返回固定 LD 值；
//   - cmd=RD：旋转并返回 RD 值；
//   - cmd=sms_data_total：通过 ubus zwrt_wms 拉短信列表(NV+SIM 合并去重);
//   - 其他：按 cmd 参数过滤返回字段；cmd 为空时返回全量。
//
// cmdFieldAliases: 前端查询别名 → 实际字段名映射。
// 前端常用 queryXxx 风格的查询名, 实际响应字段名不同。
var cmdFieldAliases = map[string][]string{
	"queryWiFiModuleSwitch":        {"WiFiModuleSwitch", "BandSteeringSwitch"},
	"queryAccessPointInfo":         {"ResponseList"},
	"queryDeviceAccessControlList": {"AclMode", "BlackMacList", "BlackNameList", "WhiteMacList", "WhiteNameList", "hostNameList"},
	"lte_band_lock":                {"lte_band_lock"},
	"lte_band":                     {"lte_band"},
	"nr_band_lock":                 {"nr_band_lock"},
	"nr_nsa_band_lock":             {"nr_nsa_band_lock"},
	"neighbor_cell_info":           {"neighbor_cell_info"},
	"locked_cell_info":             {"locked_cell_info", "lock_nr_cell", "lock_lte_cell"},
}

func (h *Deps) handleGoformGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cmd := q.Get("cmd")

	switch cmd {
	case "LD":
		salt, err := h.Collector.GetLoginSalt()
		if err != nil {
			log.Warn("get device salt failed, using local LD", "err", err)
			salt = h.Goform.LD()
		}
		writeJSON(w, http.StatusOK, map[string]any{"LD": salt})
		return
	case "RD":
		writeJSON(w, http.StatusOK, map[string]any{"RD": h.Goform.RotateRD()})
		return
	case "sms_data_total":
		// 前端调用形如:
		//   ?cmd=sms_data_total&page=0&data_per_page=500&mem_store=1&tags=100&order_by=order by id desc
		//
		// 兼容性说明:web UFI-TOOLS 前端硬编码了 tags=100、mem_store=1,这两个值在
		// 部分 ZTE 固件上拉不到完整列表(尤其 SIM 中的短信会丢)。RawList 内部会自动
		// 把 mem_store=2/未指定 转成 NV+SIM 双拉,把 tags 再加 10/1 兜底合并。
		if h.SMS == nil {
			writeJSON(w, http.StatusOK, map[string]any{"messages": []any{}})
			return
		}
		memStore := atoiOrDefault(q.Get("mem_store"), -1) // -1 = 自动 NV+SIM 合并
		tags := atoiOrDefault(q.Get("tags"), 10)
		page := atoiOrDefault(q.Get("page"), 0)
		dataPerPage := atoiOrDefault(q.Get("data_per_page"), 500)
		orderBy := q.Get("order_by")
		writeJSON(w, http.StatusOK, h.SMS.RawList(memStore, tags, page, dataPerPage, orderBy))
		return
	case "web_wifi_nfc_switch":
		// NFC 配对开关读取 (前端 initNFCSwitch 拉这个 cmd 渲染按钮高亮)。
		// 走 ubus zwrt_nfc.zwrt_nfc_wifi_get; 设备无 NFC 时降级返回 "0"。
		out := map[string]any{"web_wifi_nfc_switch": "0"}
		if nfc, ok := h.Collector.NfcWifiGet(); ok {
			out["web_wifi_nfc_switch"] = nfc.Enabled
			if nfc.Flag != "" {
				out["web_wifi_nfc_flag"] = nfc.Flag
			}
		}
		writeJSON(w, http.StatusOK, out)
		return
	case "is_support_nfc_functions":
		// NFC 支持检测 (前端 initNFCSwitch 先拉此字段判断是否显示 NFC 按钮)。
		val := "0"
		if h.Collector.NfcSupport() {
			val = "1"
		}
		writeJSON(w, http.StatusOK, map[string]any{"is_support_nfc_functions": val})
		return
	}

	// 主状态轮询显式请求 loginfo 时，先检查上次设备登录取得的 ubus 会话。
	// 官方后台重新登录会使旧会话失效；此时立即返回，避免继续执行整套设备采集让前端一直转圈。
	loginSessionKnown := false
	loginSessionValid := false
	if cmdWants(cmd, "loginfo") && h.Collector != nil {
		valid, err := h.Collector.LoginSessionValid()
		if err != nil {
			log.Debug("check device login session failed", "err", err)
		} else {
			loginSessionKnown = true
			loginSessionValid = valid
			if !valid {
				writeJSON(w, http.StatusOK, map[string]any{"loginfo": "error"})
				return
			}
		}
	}

	// 数据开关实际连接状态需要每次实时读取 get_wwaniface。这个请求只涉及三个 WWAN 字段时，
	// 不必触发完整 DeviceStatus 的二十余项采集，也避免其它慢 ubus 调用拖延按钮回显。
	if cmd != "" {
		requested := strings.Split(cmd, ",")
		cellularOnly := len(requested) > 0
		fieldCount := 0
		for _, rawName := range requested {
			name := strings.TrimSpace(rawName)
			if name == "" {
				continue
			}
			fieldCount++
			switch name {
			case "cellular_data_switch", "cellular_connect_status", "ppp_status":
			default:
				cellularOnly = false
			}
		}
		if cellularOnly && fieldCount > 0 {
			status := h.Collector.CellularDataStatus()
			filtered := make(map[string]any, fieldCount)
			for _, rawName := range requested {
				name := strings.TrimSpace(rawName)
				if value, exists := status[name]; exists {
					filtered[name] = value
				}
			}
			writeJSON(w, http.StatusOK, filtered)
			return
		}
	}

	// 其他 GET: 按 cmd 参数过滤返回字段。
	// 前端通过 cmd=a,b,c 请求特定字段, 只返回请求的字段;
	// cmd 为空或未指定时返回全量。
	status := h.Collector.DeviceStatus()
	mapped := mapper.MapToGoformFormat(status)
	if loginSessionKnown && loginSessionValid {
		mapped["loginfo"] = "ok"
	}

	// 型号统一映射成商品友好名(MU5250 -> U60Pro), 与 baseDeviceInfo/version_info 一致,
	// 后端直接返回友好名, 无映射则原样。
	if m, ok := mapped["model"].(string); ok && strings.TrimSpace(m) != "" {
		mapped["model"] = friendlyModel(m)
	}

	overlayKVSettings(mapped, h.Store)
	if cmdWants(cmd, "queryDeviceAccessControlList") {
		overlayACLSettings(mapped, h.Collector)
	}
	if cmdWants(cmd, "queryWiFiModuleSwitch", "queryAccessPointInfo") {
		overlayWiFiSettings(mapped, h.Collector)
	}
	if cmdWants(cmd, "queryAPNSettings") {
		overlayAPNSettings(mapped, h.Collector)
	}

	// 未读短信数(给 #SMS 按钮右上角红点用): 来自 ubus get_wms_capacity, 仅在前端请求该字段时才拉取。
	if h.SMS != nil && cmdWants(cmd, "sms_unread_num") {
		if n, err := h.SMS.UnreadCount(r.Context()); err != nil {
			log.Debug("sms unread count failed", "err", err)
		} else {
			mapped["sms_unread_num"] = n
		}
	}

	// 按 cmd 过滤: 有 cmd 参数时只返回请求的字段。
	if cmd != "" {
		requested := strings.Split(cmd, ",")
		filtered := make(map[string]any, len(requested))
		for _, name := range requested {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			// 查询别名 → 实际字段名
			if alias, ok := cmdFieldAliases[name]; ok {
				for _, realName := range alias {
					if v, exists := mapped[realName]; exists {
						filtered[realName] = v
					}
				}
			}
			// 直接字段名
			if v, exists := mapped[name]; exists {
				filtered[name] = v
			}
		}
		writeJSON(w, http.StatusOK, filtered)
		return
	}

	writeJSON(w, http.StatusOK, mapped)
}

// handleGoformPost: POST /api/goform/goform_set_cmd_process
//
// 前端发送的是 application/x-www-form-urlencoded，必有 `goformId=...`。
//
// 已识别的 goformId（其余兜底为 success）：
//
//	LOGIN / LOGIN_MULTI_USER  →  返回 {"result":"0"}
//	LOGOUT                    →  返回 {"result":"success"}
//	REBOOT_DEVICE             →  调 system.reboot；失败返 failed
//	SET_BEARER_PREFERENCE     →  字符串模式 → ubus 数字模式
func (h *Deps) handleGoformPost(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, "read body failed")
		return
	}
	params := parseFormBody(string(body))

	switch params["goformId"] {
	case "LOGIN", "LOGIN_MULTI_USER":
		password := strings.TrimSpace(params["password"])
		if password == "" {
			writeJSON(w, http.StatusOK, map[string]any{"result": "1"})
			return
		}
		session, err := h.Collector.ValidateLogin(password)
		if err != nil {
			h.Collector.ClearLoginState()
			log.Warn("device login failed", "err", err)
			writeJSON(w, http.StatusOK, map[string]any{"result": "1"})
			return
		}
		h.Collector.SetLoginState(password, session)
		if h.AuthSessions != nil {
			h.AuthSessions.Issue(w)
		}
		writeJSON(w, http.StatusOK, map[string]any{"result": "0"})

	case "LOGOUT":
		h.Collector.ClearLoginState()
		if h.AuthSessions != nil {
			h.AuthSessions.RevokeRequest(w, r)
		}
		writeOK(w)

	case "REBOOT_DEVICE":
		result := h.Collector.Reboot()
		if ubus.HasError(result) {
			log.Warn("reboot failed", "ubus", result["error"])
			writeError(w, "reboot failed")
			return
		}
		writeOK(w)

	case "SET_BEARER_PREFERENCE":
		mode := params["BearerPreference"]
		result := h.Collector.SetNetworkMode(mode)
		if ubus.HasError(result) {
			log.Warn("set network mode failed", "mode", mode, "ubus", result["error"])
			writeError(w, "set mode failed")
			return
		}
		writeOK(w)

	case "setAccessPointInfo":
		ap := device.WiFiAccessPoint{
			AccessPointIndex:        params["AccessPointIndex"],
			SSID:                    params["SSID"],
			Password:                params["Password"],
			AuthMode:                params["AuthMode"],
			EncrypType:              params["EncrypType"],
			ApMaxStationNumber:      params["ApMaxStationNumber"],
			ApBroadcastDisabled:     params["ApBroadcastDisabled"],
			ApIsolate:               params["ApIsolate"],
			AccessPointSwitchStatus: params["AccessPointSwitchStatus"],
			PmfSwitch:               params["Pmf_switch"],
		}
		if v := params["ChipIndex"]; v == "1" {
			ap.ChipIndex = 1
		}
		if ap.AccessPointIndex == "" {
			if ap.ChipIndex == 1 {
				ap.AccessPointIndex = "main_5g"
			} else {
				ap.AccessPointIndex = "main_2g"
			}
		}
		if err := h.Collector.SetAccessPointInfo(ap); err != nil {
			log.Warn("setAccessPointInfo failed", "err", err)
			writeError(w, "wifi set failed: "+err.Error())
			return
		}
		writeOK(w)

	case "switchWiFiModule":
		// WiFi 全局开关: 前端 #WIFI_SWITCH 切换到 "0" 时触发。
		// SwitchOption=0 关闭整个 WiFi 模块, 1 开启。
		opt := strings.TrimSpace(params["SwitchOption"])
		if opt == "" {
			opt = "0"
		}
		if err := h.Collector.SwitchWiFiModule(opt); err != nil {
			log.Warn("switchWiFiModule failed", "err", err, "option", opt)
			writeError(w, "wifi module switch failed: "+err.Error())
			return
		}
		writeOK(w)

	case "switchWiFiChip":
		// WiFi 单频段开关: 前端 #WIFI_SWITCH 切换到 "chip1" 或 "chip2" 时触发。
		// ChipEnum="chip1"(2.4G) / "chip2"(5G), GuestEnable 可忽略(U60Pro 无独立访客网络)。
		chipEnum := strings.TrimSpace(params["ChipEnum"])
		if chipEnum == "" {
			writeError(w, "missing ChipEnum")
			return
		}
		if err := h.Collector.SwitchWiFiChip(chipEnum, true); err != nil {
			log.Warn("switchWiFiChip failed", "err", err, "chip", chipEnum)
			writeError(w, "wifi chip switch failed: "+err.Error())
			return
		}
		writeOK(w)

	case "CONNECT_NETWORK":
		// 数据开关 - 打开 (前端 #CECULLAR 切换)。
		if err := h.Collector.SetDataConnection(true); err != nil {
			log.Warn("CONNECT_NETWORK failed", "err", err)
			writeError(w, "connect failed: "+err.Error())
			return
		}
		writeOK(w)

	case "DISCONNECT_NETWORK":
		// 数据开关 - 关闭。
		if err := h.Collector.SetDataConnection(false); err != nil {
			log.Warn("DISCONNECT_NETWORK failed", "err", err)
			writeError(w, "disconnect failed: "+err.Error())
			return
		}
		writeOK(w)

	case "SHUTDOWN_DEVICE":
		// 关机 - 调 system.poweroff (无电池 SKU 上前端按钮默认隐藏)。
		result := h.Collector.Poweroff()
		if ubus.HasError(result) {
			log.Warn("SHUTDOWN_DEVICE failed", "ubus", result["error"])
			writeError(w, "poweroff failed")
			return
		}
		writeOK(w)

	case "USB_PORT_SETTING":
		// USB 模式切换 - 透传 usb_port_switch 给 zwrt_bsp.usb set。
		// 字段名/语义由具体固件定; 这里只把前端来的所有 usb_* 字段都打包送过去。
		payload := map[string]any{}
		for k, v := range params {
			if strings.HasPrefix(k, "usb_") {
				payload[k] = v
			}
		}
		if len(payload) == 0 {
			writeError(w, "missing usb_* fields")
			return
		}
		if err := h.Collector.SetUSBMode(payload); err != nil {
			log.Warn("USB_PORT_SETTING failed", "err", err, "payload", payload)
			writeError(w, "usb set failed: "+err.Error())
			return
		}
		writeOK(w)

	case "SET_CONNECTION_MODE":
		// 漫游/自动拨号开关 - SET_CONNECTION_MODE 由 #ROAM 触发,
		// 前端传 roam_setting_option/dial_roam_setting_option (String "on"/"off");
		// ubus set_wwaniface 需要 roam_enable (Integer 0/1)。
		overrides := map[string]any{}
		if v, ok := params["roam_setting_option"]; ok && v != "" {
			if v == "on" {
				overrides["roam_enable"] = 1
			} else {
				overrides["roam_enable"] = 0
			}
		} else if v, ok := params["dial_roam_setting_option"]; ok && v != "" {
			if v == "on" {
				overrides["roam_enable"] = 1
			} else {
				overrides["roam_enable"] = 0
			}
		}
		if v, ok := params["ConnectionMode"]; ok && v != "" {
			overrides["connect_mode"] = v
		}
		if len(overrides) == 0 {
			writeError(w, "missing roam fields")
			return
		}
		if err := h.Collector.SetWWANIface(overrides); err != nil {
			log.Warn("SET_CONNECTION_MODE failed", "err", err)
			writeError(w, "roam set failed: "+err.Error())
			return
		}
		writeOK(w)

	case "DHCP_SETTING":
		// 内网/DHCP 设置 — 统一走 router_set_lan_para 一次性写入 UCI + reload。
		// ubus 签名:
		//   router_set_lan_para: {ipaddr, netmask, ignore, zte_start, zte_end, leasetime, other}
		//   router_set_dhcp_mode: {} (无参数, 只做 reload)
		//   router_set_static_mode: {ipaddr, netmask, gateway, predns, stbdns}
		//
		// 前端发送: lanDhcpType / lanIp / lanNetmask / dhcpStart / dhcpEnd / dhcpLease

		dhcpEnabled := ""
		if strings.ToUpper(strings.TrimSpace(params["lanDhcpType"])) == "SERVER" {
			dhcpEnabled = "1"
		} else if strings.ToUpper(strings.TrimSpace(params["lanDhcpType"])) == "DISABLE" {
			dhcpEnabled = "0"
		}
		lanIP := firstNonEmpty(params, "lan_ipaddr", "lanIp")
		lanMask := firstNonEmpty(params, "lan_netmask", "lanNetmask")
		dhcpLease := firstNonEmpty(params, "dhcpLease_hour", "dhcpLease")
		dns1 := firstNonEmpty(params, "dns1", "lan_dns1")
		dns2 := firstNonEmpty(params, "dns2", "lan_dns2")

		// 1) LAN + DHCP 设置: 统一走 router_set_lan_para
		lan := map[string]any{}
		if lanIP != "" {
			lan["ipaddr"] = lanIP
		}
		if lanMask != "" {
			lan["netmask"] = lanMask
		}
		if dhcpEnabled == "1" {
			lan["ignore"] = 0
		} else if dhcpEnabled == "0" {
			lan["ignore"] = 1
		}
		if v := params["dhcpStart"]; v != "" {
			lan["zte_start"] = v
		}
		if v := params["dhcpEnd"]; v != "" {
			lan["zte_end"] = v
		}
		if v := dhcpLease; v != "" {
			v = strings.TrimSuffix(v, "h")
			if hours, err := strconv.ParseFloat(v, 64); err == nil && hours > 0 {
				lan["leasetime"] = fmt.Sprintf("%d", int(hours*3600))
			}
		}
		if len(lan) > 0 {
			if err := h.Collector.SetLANPara(lan); err != nil {
				log.Warn("router_set_lan_para failed", "err", err, "payload", lan)
				writeError(w, "lan set failed: "+err.Error())
				return
			}
		}

		// 2) LAN DNS
		if dns1 != "" || dns2 != "" {
			payload := map[string]any{}
			if dns1 != "" {
				payload["dns1"] = dns1
			}
			if dns2 != "" {
				payload["dns2"] = dns2
			}
			if err := h.Collector.SetLanDns(payload); err != nil {
				log.Warn("router_set_lan_dns failed", "err", err)
				writeError(w, "dns set failed: "+err.Error())
				return
			}
		}

		writeOK(w)

	case "APN_PROC_EX":
		// APN 配置 - 按 apn_action 分发到 zwrt_apn_object 的不同方法。
		// payload 透传, 与 open-u60-pro router.rs:259-326 一致。
		action := params["apn_action"]
		payload := map[string]any{}
		for k, v := range params {
			if k == "goformId" || k == "isTest" || k == "AD" {
				continue
			}
			payload[k] = v
		}
		if err := h.Collector.APNOperation(action, payload); err != nil {
			log.Warn("APN_PROC_EX failed", "err", err, "action", action)
			writeError(w, "apn op failed: "+err.Error())
			return
		}
		writeOK(w)

	case "SET_USB_NETWORK_PROTOCAL":
		// USB 网络协议 (auto/ecm/rndis/ncm 等), 上游 zte-agent 没实现,
		// 这里按 USB_PORT_SETTING 同样的策略透传给 zwrt_bsp.usb set。
		payload := map[string]any{}
		if v := params["usb_network_protocal"]; v != "" {
			payload["usb_network_protocal"] = v
		}
		// 兼容部分固件的别名
		for _, k := range []string{"usb_net_protocol", "usb_network_protocol", "usb_protocal"} {
			if v := params[k]; v != "" {
				payload[k] = v
			}
		}
		if len(payload) == 0 {
			writeError(w, "missing usb_network_protocal")
			return
		}
		if err := h.Collector.SetUSBMode(payload); err != nil {
			log.Warn("SET_USB_NETWORK_PROTOCAL failed", "err", err, "payload", payload)
			writeError(w, "usb proto set failed: "+err.Error())
			return
		}
		writeOK(w)

	case "RESTART_SCHEDULE_SETTING":
		// 定时重启: 把 restart_schedule_switch (0/1) + restart_time (HH:MM) 持久化到 KV;
		// 后台 reboot_scheduler 每分钟轮询匹配 HH:MM 后调 Collector.Reboot()。
		switchVal := strings.TrimSpace(params["restart_schedule_switch"])
		timeVal := strings.TrimSpace(params["restart_time"])
		if switchVal == "" {
			switchVal = "0"
		}
		if switchVal == "1" && !validRestartTime(timeVal) {
			writeError(w, "invalid restart_time, want HH:MM")
			return
		}
		if h.Store == nil {
			writeError(w, "kv store unavailable")
			return
		}
		if err := h.Store.SetMany(map[string]string{
			kvRestartSwitch: switchVal,
			kvRestartTime:   timeVal,
		}); err != nil {
			writeError(w, "save failed: "+err.Error())
			return
		}
		writeOK(w)

	case "DATA_LIMIT_SETTING":
		if h.Store == nil {
			writeError(w, "kv store unavailable")
			return
		}
		// 1) 月流量限额下发
		switchVal := strings.TrimSpace(params["data_volume_limit_switch"])
		if switchVal == "" {
			switchVal = strings.TrimSpace(params["flux_data_volume_limit_switch"])
		}
		isEnabled := switchVal == "on" || switchVal == "1"

		if !isEnabled {
			if err := h.Collector.MonthlyLimitDisable(); err != nil {
				log.Warn("set_wwandst_monthlimit disable failed", "err", err)
			}
		} else {
			limitSize := strings.TrimSpace(params["data_volume_limit_size"])
			if limitSize == "" {
				limitSize = strings.TrimSpace(params["flux_data_volume_limit_size"])
			}
			if limitSize != "" {
				val := limitSize
				multiplier := "1"
				if idx := strings.IndexByte(limitSize, '_'); idx > 0 {
					val = limitSize[:idx]
					multiplier = limitSize[idx+1:]
				}
				var numVal, numMul float64
				fmt.Sscanf(val, "%f", &numVal)
				fmt.Sscanf(multiplier, "%f", &numMul)
				if numMul == 0 {
					numMul = 1
				}
				bytesVal := int64(numVal * numMul * 1024 * 1024)
				limitType := 1
				switch int64(numMul) {
				case 1024:
					limitType = 2
				case 1048576:
					limitType = 3
				}
				extra := map[string]any{}
				if ratio := strings.TrimSpace(params["data_volume_alert_percent"]); ratio != "" {
					var r int
					fmt.Sscanf(ratio, "%d", &r)
					extra["ratio"] = r
				}
				if err := h.Collector.MonthlyLimitSet(fmt.Sprintf("%d", bytesVal), fmt.Sprintf("%d", limitType), extra); err != nil {
					log.Warn("set_wwandst_monthlimit failed", "err", err, "size", limitSize)
				}
			}
		}
		// 2) 清零日下发
		clearDay := strings.TrimSpace(params["traffic_clear_date"])
		if clearDay == "" {
			clearDay = strings.TrimSpace(params["flux_clear_date"])
		}
		if clearDay != "" && clearDay != "0" {
			if err := h.Collector.ClearDaySet(clearDay); err != nil {
				log.Warn("set_wwandst_clearday failed", "err", err, "day", clearDay)
			}
		}
		// 3) 清理旧 KV 缓存 (这些字段现在从 ubus 实时读取)，仅保留纯 UI-only 字段
		staleKeys := []string{
			kvDataLimitPrefix + "data_volume_limit_switch",
			kvDataLimitPrefix + "data_volume_limit_size",
			kvDataLimitPrefix + "data_volume_limit_type",
			kvDataLimitPrefix + "data_volume_alert_percent",
			kvDataLimitPrefix + "wan_auto_clear_flow_data_switch",
			kvDataLimitPrefix + "traffic_clear_date",
			kvDataLimitPrefix + "flux_data_volume_limit_switch",
			kvDataLimitPrefix + "flux_data_volume_limit_size",
			kvDataLimitPrefix + "flux_data_volume_limit_type",
			kvDataLimitPrefix + "flux_auto_clear_flow_data_switch",
			kvDataLimitPrefix + "flux_clear_date",
		}
		for _, k := range staleKeys {
			h.Store.Delete(k)
		}
		pairs := map[string]string{}
		for _, k := range []string{
			"notify_deviceui_enable",
			"flux_notify_deviceui_enable",
		} {
			if v, ok := params[k]; ok {
				pairs[kvDataLimitPrefix+k] = v
			}
		}
		if err := h.Store.SetMany(pairs); err != nil {
			writeError(w, "save failed: "+err.Error())
			return
		}
		writeOK(w)

	case "FLOW_CALIBRATION_MANUAL":
		if h.Store == nil {
			writeError(w, "kv store unavailable")
			return
		}
		calibValue := strings.TrimSpace(params["data"])
		if calibValue == "" {
			calibValue = strings.TrimSpace(params["time"])
		}
		if calibValue != "" && calibValue != "0" {
			if err := h.Collector.CalibMonthSet(calibValue); err != nil {
				log.Warn("set_wwandst_calibmonth failed", "err", err, "value", calibValue)
			}
		}
		pairs := map[string]string{}
		for _, k := range []string{"calibration_way", "time", "data"} {
			if v, ok := params[k]; ok {
				pairs[kvFlowCalibPrefix+k] = v
			}
		}
		if err := h.Store.SetMany(pairs); err != nil {
			writeError(w, "save failed: "+err.Error())
			return
		}
		writeOK(w)

	case "CHANGE_PASSWORD":
		oldHash := strings.TrimSpace(params["oldPassword"])
		newHash := strings.TrimSpace(params["newPassword"])
		if oldHash == "" || newHash == "" {
			writeError(w, "missing oldPassword or newPassword")
			return
		}
		if err := h.Collector.ChangeWebPassword(oldHash, newHash); err != nil {
			log.Warn("CHANGE_PASSWORD ubus failed", "err", err)
			writeError(w, "change password failed: "+err.Error())
			return
		}
		h.Cfg.LoginTokenSHA256 = strings.ToLower(newHash)
		h.Cfg.LoginTokenEnabled = true
		if err := h.Cfg.Save(); err != nil {
			log.Error("CHANGE_PASSWORD save failed", "err", err)
		}
		if h.TTYD != nil {
			if err := h.TTYD.SyncAuth(h.Cfg.LoginTokenSHA256); err != nil {
				log.Warn("ttyd sync auth failed", "err", err)
			}
		}
		log.Info("device password changed via CHANGE_PASSWORD", "ip", clientIP(r))
		writeOK(w)

	case "SET_SIM_SLOT":
		simSlot := strings.TrimSpace(params["sim_slot"])
		if simSlot == "" {
			writeError(w, "missing sim_slot")
			return
		}
		ubusSlot, ok := device.FrontendSlotToUbus(atoiOrDefault(simSlot, -1))
		if !ok {
			writeError(w, "invalid sim_slot, must be 0/1 (frontend) or 1/2 (raw)")
			return
		}
		res := h.Collector.SetSimSlot(ubusSlot)
		if ubus.HasError(res) {
			log.Warn("SET_SIM_SLOT failed", "ubus", res, "slot", ubusSlot)
			errMsg := "sim switch failed"
			if e, ok := res["error"]; ok {
				errMsg = fmt.Sprintf("sim switch failed: %v", e)
			}
			writeError(w, errMsg)
			return
		}
		writeOK(w)

	case "SET_WIFI_SLEEP_INFO":
		// 休眠设置 - 前端 initSleepTime / changeSleepTime 触发,
		// 传 sleep_sysIdleTimeToSleep (秒数, 如 "300"/"600"/"0")。
		// ubus: zwrt_zte_sleep_faw.wakelock.set_ufi_sleep {ufiSleepTime: "300"}
		sleepTime := strings.TrimSpace(params["sleep_sysIdleTimeToSleep"])
		if sleepTime == "" {
			writeError(w, "missing sleep_sysIdleTimeToSleep")
			return
		}
		sleepMode := "1"
		if sleepTime == "0" {
			sleepMode = "0"
		}
		result := h.Collector.SetSleepTime(sleepMode, sleepTime)
		if ubus.HasError(result) {
			log.Warn("SET_WIFI_SLEEP_INFO failed", "ubus", result["error"])
			writeError(w, "set sleep failed")
			return
		}
		writeOK(w)

	case "WIFI_NFC_SET":
		// NFC 配对开关: 前端 toggleNFC / changeNFCAp 调用。
		// 字段: web_wifi_nfc_switch=0/1, web_wifi_nfc_flag=1-6 (WiFi AP 选择)。
		// ubus: zwrt_nfc.zwrt_nfc_wifi_set {switch: Integer, flag: Integer}
		nfcEnable := strings.TrimSpace(params["web_wifi_nfc_switch"])
		if nfcEnable != "0" && nfcEnable != "1" {
			writeError(w, "web_wifi_nfc_switch must be 0 or 1")
			return
		}
		nfcFlag := strings.TrimSpace(params["web_wifi_nfc_flag"])
		if err := h.Collector.NfcWifiSet(nfcEnable, nfcFlag); err != nil {
			log.Warn("WIFI_NFC_SET failed", "err", err, "enable", nfcEnable, "flag", nfcFlag)
			writeError(w, "nfc set failed: "+err.Error())
			return
		}
		writeOK(w)

	case "SEND_SMS":
		if h.SMS == nil {
			log.Warn("goform SEND_SMS: sms client not configured")
			writeError(w, "sms unavailable")
			return
		}
		number := strings.TrimSpace(params["Number"])
		body := sms.DecodeUCS2Hex(strings.Trim(params["MessageBody"], `"`))
		if number == "" || body == "" {
			writeError(w, "missing Number or MessageBody")
			return
		}
		sctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := h.SMS.Send(sctx, number, body); err != nil {
			log.Warn("goform SEND_SMS failed", "err", err)
			writeError(w, "sms send failed")
			return
		}
		writeOK(w)

	case "DELETE_SMS":
		if h.SMS == nil {
			writeError(w, "sms unavailable")
			return
		}
		// 前端可能传单个 id(msg_id) 或多个用分号连接(id="3681;3682;")。
		ids := parseSmsIDs(params["msg_id"], params["id"])
		if len(ids) == 0 {
			writeError(w, "missing msg_id")
			return
		}
		sctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		for _, id := range ids {
			if err := h.SMS.Delete(sctx, id); err != nil {
				log.Warn("goform DELETE_SMS failed", "id", id, "err", err)
				writeError(w, "sms delete failed")
				return
			}
		}
		writeOK(w)

	case "SET_MSG_READ":
		if h.SMS == nil {
			writeError(w, "sms unavailable")
			return
		}
		ids := parseSmsIDs(params["msg_id"], params["id"])
		if len(ids) == 0 {
			writeError(w, "missing msg_id")
			return
		}
		sctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		for _, id := range ids {
			if err := h.SMS.MarkRead(sctx, id, 0); err != nil {
				log.Warn("goform SET_MSG_READ failed", "id", id, "err", err)
				writeError(w, "sms mark read failed")
				return
			}
		}
		writeOK(w)

	case "setDeviceAccessControlList":
		newMacs := splitNonEmpty(params["BlackMacList"], ";")
		currentMacs := h.Collector.GetMacsSettedPctrl()

		newSet := make(map[string]bool, len(newMacs))
		for _, mac := range newMacs {
			newSet[strings.ToLower(mac)] = true
		}
		currentSet := make(map[string]bool, len(currentMacs))
		for _, mac := range currentMacs {
			currentSet[mac] = true
		}

		for _, mac := range newMacs {
			lower := strings.ToLower(mac)
			if !currentSet[lower] {
				if err := h.Collector.SetPctrl(mac, true); err != nil {
					log.Warn("set_pctrl add failed", "err", err, "mac", mac)
				}
			}
		}
		for _, mac := range currentMacs {
			if !newSet[mac] {
				if err := h.Collector.SetPctrl(mac, false); err != nil {
					log.Warn("set_pctrl remove failed", "err", err, "mac", mac)
				}
			}
		}
		if len(newMacs) > 0 {
			h.Collector.KickMACs(newMacs)
		}
		writeOK(w)

	case "LTE_BAND_LOCK":
		if err := h.Collector.SetLTEBandLock(params["lte_band_lock"]); err != nil {
			log.Warn("lte band lock failed", "err", err)
			writeError(w, "lte band lock failed")
			return
		}
		writeOK(w)

	case "NR_BAND_LOCK":
		if err := h.Collector.SetNRBandLock(params["nr_band_lock"]); err != nil {
			log.Warn("nr band lock failed", "err", err)
			writeError(w, "nr band lock failed")
			return
		}
		writeOK(w)

	case "NR_NSA_BAND_LOCK":
		if err := h.Collector.SetNRNSABandLock(params["nr_nsa_band_lock"]); err != nil {
			log.Warn("nr nsa band lock failed", "err", err)
			writeError(w, "nr nsa band lock failed")
			return
		}
		writeOK(w)

	case "CELL_LOCK":
		rat := params["rat"]
		pci := params["pci"]
		earfcn := params["earfcn"]
		if rat == "16" {
			if err := h.Collector.LockNRCell(pci, earfcn, params["band"]); err != nil {
				log.Warn("nr cell lock failed", "err", err)
				writeError(w, "nr cell lock failed")
				return
			}
		} else {
			if err := h.Collector.LockLTECell(pci, earfcn); err != nil {
				log.Warn("lte cell lock failed", "err", err)
				writeError(w, "lte cell lock failed")
				return
			}
		}
		writeOK(w)

	case "UNLOCK_ALL_CELL":
		_ = h.Collector.UnlockLTECell()
		_ = h.Collector.UnlockNRCell()
		writeOK(w)

	default:
		// 兜底成功（前端不会因为一个未识别的 goformId 而崩溃）。
		log.Info("goform unknown goformId, fallback success", "id", params["goformId"])
		writeOK(w)
	}
}

// parseFormBody 解析 application/x-www-form-urlencoded body 为 key/value map。
// 错误的 pair 会被静默跳过。
func parseFormBody(body string) map[string]string {
	out := make(map[string]string)
	for _, pair := range strings.Split(body, "&") {
		if pair == "" {
			continue
		}
		eq := strings.IndexByte(pair, '=')
		if eq < 0 {
			out[pair] = ""
			continue
		}
		k, _ := url.QueryUnescape(pair[:eq])
		v, _ := url.QueryUnescape(pair[eq+1:])
		out[k] = v
	}
	return out
}

// parseSmsIDs 把前端的 msg_id / id 字段解析为 int 列表。
//
// 兼容多种格式:
//   - 单个数字: "3681"
//   - 分号分隔(legacy ZTE): "3681;3682;"
//   - 逗号分隔: "3681,3682"
//
// 非数字片段会被跳过,返回结果保持原顺序、去重。
func parseSmsIDs(values ...string) []int {
	seen := make(map[int]struct{})
	out := make([]int, 0, 4)
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == ',' }) {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				continue
			}
			if _, dup := seen[n]; dup {
				continue
			}
			seen[n] = struct{}{}
			out = append(out, n)
		}
	}
	return out
}

// logSignalFields 在 debug 级别记录映射后的信号字段，便于真机联调。
func logSignalFields(mapped map[string]any) {
	for _, f := range []string{
		"lte_rsrp", "Lte_snr", "lte_rsrq", "Lte_bands", "Lte_fcn",
		"Lte_bands_widths", "Lte_pci", "lte_rssi", "Lte_cell_id",
		"Z5g_rsrp", "Nr_snr", "nr_rsrq", "Nr_bands", "Nr_fcn",
		"Nr_bands_widths", "Nr_pci", "nr_rssi", "Nr_cell_id",
		"network_type", "network_provider", "network_provider_fullname", "network_signalbar",
	} {
		if v, ok := mapped[f]; ok {
			log.Debug("goform signal", "field", f, "value", v)
		}
	}
}
