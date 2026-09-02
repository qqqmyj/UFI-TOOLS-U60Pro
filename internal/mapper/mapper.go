// Package mapper 将异构来源（ubus / uci / AT）的数据归一化为 UFI-TOOLS 前端
// 期望的 goform 字段名格式。
//
// 本包是从原 G5ts 单文件后端整体迁移而来，保留**原始逻辑**：
//   - UCI 字段映射（13 条规则）
//   - 信号字段归一化（4G ~30 种、5G ~25 种、provider 4 种）
//   - 嵌套结构搜索（8 个可能的容器）
//   - network_signalbar 计算（signalbar > RSSI > RSRP 优先级）
//   - network_type 推断（5G=20 / 4G=13 / 0），并清理另一制式残留字段
//   - 零值字段清理
//   - network_provider 兜底
//
// 本函数是纯函数，无副作用、线程安全；上层 collector 把所有 ubus/uci 数据汇总成单个
// map 后调用本函数得到前端可消费的结果。
package mapper

import (
	"strconv"
	"strings"
)

// MapToGoformFormat 把聚合后的 raw map 转成 goform 字段格式。
//
// 输入字段约定：
//   - data["uci_device_info"]：可选的 map[string]any，包含 GetUCIDeviceInfo 的全部 key；
//   - 其余顶层字段：可能来自 zte_nwinfo_api、network.interface.* 等 ubus 返回；
//   - 嵌套对象（network_information / signal_info / cell_info / lte_info /
//     nr_info / 5g_info / netinfo / radio_info）会被一并扫描。
//
// 返回新 map（不修改输入）。
func MapToGoformFormat(data map[string]any) map[string]any {
	mapped := make(map[string]any, len(data)+16)

	// 1. 原样拷贝所有顶层字段
	for k, v := range data {
		mapped[k] = v
	}

	// 2. UCI 设备信息映射到 web 字段
	if uciInfo, ok := data["uci_device_info"].(map[string]any); ok {
		for uciKey, webKey := range uciToWebMap {
			if value, exists := uciInfo[uciKey]; exists {
				mapped[webKey] = value
			}
		}
		// 显式优先级:wa_inner_version 优先取 zwrt_common_info.common_config 来源,
		// 它在 U60Pro 上是 BD_CNMU5250V1.0.0B28(真实系统版本);
		// 兜底才用 tr069 的 SoftwareVersion(常退化为硬件简写 MU5250_SWV01)。
		// 直接覆写,避免 Go map 随机迭代顺序导致的不稳定。
		if v, ok := uciInfo["wa_inner_version"]; ok {
			if s, isStr := v.(string); isStr && strings.TrimSpace(s) != "" {
				mapped["wa_inner_version"] = v
			}
		}
		if v, ok := uciInfo["battery_percent"]; ok {
			mapped["battery_value"] = v
			mapped["battery_vol_percent"] = v
		}
		if v, ok := uciInfo["battery_level"]; ok {
			mapped["battery_level"] = v
		}
		if v, ok := uciInfo["battery_charging"]; ok {
			mapped["battery_charging"] = v
		}
		if v, ok := uciInfo["battery_temperature"]; ok {
			mapped["battery_temperature"] = v
		}
	}

	// 3. 顶层信号字段归一化。setSignal 保证不用 0/空 盖掉已有有效值:
	//    本机同时上报 lte_rssi:-54 与 generic rssi:0, 二者都映射到 lte_rssi, 不加保护会被 0 随机覆盖。
	for src, dst := range signalRules {
		if v, ok := mapped[src]; ok {
			setSignal(mapped, dst, v)
		}
	}

	// 4. 嵌套结构内的信号字段也尝试拉到顶层
	for _, struc := range nestedStructures {
		if raw, ok := mapped[struc]; ok {
			if sub, ok := raw.(map[string]any); ok {
				for src, dst := range signalRules {
					if v, ok := sub[src]; ok {
						setSignal(mapped, dst, v)
					}
				}
			}
		}
	}

	// 4.2 4G/5G 主载波带宽: 本机不直接报 bandwidth, 而是编码在 lteca/nrca 里。
	//     lteca 首个载波 "?,band,pci,earfcn,BW;..." 第 5 段(idx 4)=LTE 主载波带宽(MHz);
	//     nrca 首个载波第 6 段(idx 5)=NR 主载波带宽。前端主信息区读 Lte_bands_widths/Nr_bands_widths。
	if isZeroish(mapped["Lte_bands_widths"]) {
		if bw := primaryCABandwidth(mapped["lteca"], 4); bw != "" {
			mapped["Lte_bands_widths"] = bw + "MHz"
		}
	}
	if isZeroish(mapped["Nr_bands_widths"]) {
		if bw := primaryCABandwidth(mapped["nrca"], 5); bw != "" {
			mapped["Nr_bands_widths"] = bw + "MHz"
		}
	}

	// 4.5 优先级覆盖：wan_active_band 优先于 band（当前连接频段 vs 支持频段）
	// 过滤掉 NR 频段（N78 等），只保留 LTE 频段
	if v, ok := mapped["wan_active_band"]; ok {
		if s, isStr := v.(string); isStr && s != "" && !strings.HasPrefix(strings.ToUpper(s), "N") {
			mapped["Lte_bands"] = v
		}
	}
	if v, ok := mapped["wan_active_channel"]; ok && v != "" {
		mapped["Lte_fcn"] = v
	}
	// 清理：Lte_bands 不应包含 NR 频段
	if v, ok := mapped["Lte_bands"]; ok {
		if s, isStr := v.(string); isStr && strings.HasPrefix(strings.ToUpper(s), "N") {
			delete(mapped, "Lte_bands")
		}
	}

	// 5. 默认字段补齐
	//
	// IPv6 兜底: 当 UCI network.zte_wan6.ip6addr 没值(常见,只在拨号成功后才有),
	// 从 ubus network.interface.zte_wan6 status 的嵌套 ipv6-address[0].address 提取。
	if _, ok := mapped["ipv6_wan_ipaddr"]; !ok {
		if w6, ok := mapped["zte_wan6_interface"].(map[string]any); ok {
			if arr, ok := w6["ipv6-address"].([]any); ok && len(arr) > 0 {
				if first, ok := arr[0].(map[string]any); ok {
					if addr, ok := first["address"].(string); ok && strings.TrimSpace(addr) != "" {
						mapped["ipv6_wan_ipaddr"] = addr
					}
				}
			}
		}
	}
	//
	// cr_version 既是 ZTE LOGIN 握手的鉴权 token,也是前端面板展示的"版本号"。
	// 我们的 KanoAuth 不依赖 LOGIN 的 SHA256,所以可以自由地把它指向"真实系统版本"。
	//
	// 取值优先级:
	//   (1) zte_fw_version (collector 扫 /etc/banner 等抓到的 BD_CN.../CN_ZTE_... 私有串)
	//   (2) wa_inner_version (来自 UCI zwrt_tr069.DeviceInfo.SoftwareVersion)
	//   (3) ubus `system board` → release.description / version
	if _, ok := mapped["cr_version"]; !ok {
		if v, ok := mapped["zte_fw_version"]; ok {
			if s, isStr := v.(string); isStr && strings.TrimSpace(s) != "" {
				mapped["cr_version"] = v
			}
		}
		if _, ok := mapped["cr_version"]; !ok {
			if v, ok := mapped["wa_inner_version"]; ok {
				if s, isStr := v.(string); isStr && strings.TrimSpace(s) != "" {
					mapped["cr_version"] = v
				}
			}
		}
		if _, ok := mapped["cr_version"]; !ok {
			if v := boardReleaseString(mapped); v != "" {
				mapped["cr_version"] = v
			}
		}
	}

	// 6. 计算 network_signalbar：signalbar > RSSI > RSRP
	deriveSignalBar(mapped)

	// 7. 推断 network_type 并清理另一制式残留
	deriveNetworkType(mapped)

	// 8. 清理零值信号字段
	for _, f := range signalFieldsToClean {
		if v, ok := mapped[f]; ok && isZeroish(v) {
			delete(mapped, f)
		}
	}

	// 9. network_provider 兜底,并生成 network_provider_fullname。
	//
	// 历史上这里把 network_provider 整个改写成中文("中国联通"),i18n 化以后
	// 改成: network_provider 保留 SoC 上报的原始缩写(UNICOM / CMCC ...),
	// 同时输出英文商品全名 network_provider_fullname("China Unicom" 等),
	// 前端按当前语言再做一次 t() 翻译展示。
	if _, ok := mapped["network_provider"]; !ok {
		switch {
		case mapped["operator"] != nil:
			mapped["network_provider"] = mapped["operator"]
		case mapped["provider"] != nil:
			mapped["network_provider"] = mapped["provider"]
		case mapped["carrier"] != nil:
			mapped["network_provider"] = mapped["carrier"]
		}
	}
	if s, ok := mapped["network_provider"].(string); ok {
		if full := providerFullname(s); full != "" {
			mapped["network_provider_fullname"] = full
		}
	}

	// 10. 最终清理：根据 network_type 确保另一制式字段不残留
	if nt, ok := mapped["network_type"].(string); ok {
		upper := strings.ToUpper(nt)
		is5G := strings.Contains(upper, "5G")
		is4G := strings.Contains(upper, "4G") || upper == "3G" || upper == "2G"
		isNSA := strings.Contains(upper, "NSA")
		switch {
		case isNSA:
			// NSA: 5G + LTE 锚点两套字段都有效, 不清理(否则 NSA 下 4G 信号会被误删)。
		case is5G && !is4G:
			for _, f := range lteFieldsToClear {
				delete(mapped, f)
			}
		case is4G && !is5G:
			for _, f := range nrFieldsToClear {
				delete(mapped, f)
			}
		}
	}

	return mapped
}

// ----- 规则表（与原 G5ts 完全一致） -----

// uciToWebMap 是 uci_device_info → 前端字段映射规则。
var uciToWebMap = map[string]string{
	"iccid":            "iccid",
	"imei":             "imei",
	"imsi":             "imsi",
	"msisdn":           "msisdn",
	"mac_address":      "mac_address",
	"operator":         "network_provider",
	"lan_ipaddr":       "lan_ipaddr",
	"lan_netmask":      "lan_netmask",
	"wan_ipaddr":       "wan_ipaddr",
	"wan6_addr":        "ipv6_wan_ipaddr",
	"device_model":     "model",
	"hardware_version": "hardware_version",
	"software_version": "wa_inner_version",
	"serial_number":    "modem_msn",
	"sim_slot":         "sim_slot",

	// 蜂窝流量 — 来自 zwrt_data_commit UCI;作为 ubus 实时数据的兜底。
	// UCI 字段名本身就是 month_/day_/total_, 与 ubus get_wwandst 真实字段同名,
	// 直接同名映射给前端 main.js 消费。
	"month_rx_bytes":   "month_rx_bytes",
	"month_tx_bytes":   "month_tx_bytes",
	"month_time":       "month_time",
	"day_rx_bytes":     "day_rx_bytes",
	"day_tx_bytes":     "day_tx_bytes",
	"day_time":         "day_time",
	"total_rx_bytes":   "total_rx_bytes",
	"total_tx_bytes":   "total_tx_bytes",
	"data_limit_size":  "data_volume_limit_size",
	"data_limit_unit":  "data_volume_limit_unit",
	"data_limit_alert": "data_volume_alert_percent",

	// DHCP / 内网设置
	"dhcpEnabled":    "dhcpEnabled",
	"dhcpStart":      "dhcpStart",
	"dhcpEnd":        "dhcpEnd",
	"dhcpLease_hour": "dhcpLease_hour",
}

// signalRules 是各种来源字段名 → 前端字段名的映射表。
var signalRules = map[string]string{
	// 4G LTE
	"lte_rsrp": "lte_rsrp", "rsrp": "lte_rsrp", "RSRP": "lte_rsrp",
	"lte_rsrq": "lte_rsrq", "rsrq": "lte_rsrq", "RSRQ": "lte_rsrq",
	"lte_rssi": "lte_rssi", "rssi": "lte_rssi", "RSSI": "lte_rssi",
	"lte_sinr": "Lte_snr", "lte_snr": "Lte_snr",
	"sinr": "Lte_snr", "SINR": "Lte_snr", "SNR": "Lte_snr",
	"lte_band": "Lte_bands",
	"wan_active_band": "Lte_bands",
	"lte_earfcn": "Lte_fcn", "earfcn": "Lte_fcn", "EARFCN": "Lte_fcn",
	"wan_active_channel": "Lte_fcn",
	"lte_bandwidth": "Lte_bands_widths", "bandwidth": "Lte_bands_widths", "BW": "Lte_bands_widths",
	"lte_pci": "Lte_pci", "pci": "Lte_pci", "PCI": "Lte_pci",
	"lte_cell_id": "Lte_cell_id", "cell_id": "Lte_cell_id",
	"CELL_ID": "Lte_cell_id", "cellid": "Lte_cell_id",

	// 5G NR
	"nr_rsrp": "Z5g_rsrp", "5g_rsrp": "Z5g_rsrp", "nr5g_rsrp": "Z5g_rsrp", "NR_RSRP": "Z5g_rsrp",
	"nr_rsrq": "nr_rsrq", "5g_rsrq": "nr_rsrq", "nr5g_rsrq": "nr_rsrq", "NR_RSRQ": "nr_rsrq",
	"nr_rssi": "nr_rssi", "5g_rssi": "nr_rssi", "nr5g_rssi": "nr_rssi", "NR_RSSI": "nr_rssi",
	"nr_sinr": "Nr_snr", "nr_snr": "Nr_snr",
	"5g_sinr": "Nr_snr", "5g_snr": "Nr_snr",
	"nr5g_sinr": "Nr_snr", "nr5g_snr": "Nr_snr",
	"NR_SINR": "Nr_snr", "NR_SNR": "Nr_snr",
	"nr_band": "Nr_bands", "5g_band": "Nr_bands", "nr5g_band": "Nr_bands",
	"nr5g_action_band": "Nr_bands", "NR_BAND": "Nr_bands",
	"nr_arfcn": "Nr_fcn", "5g_arfcn": "Nr_fcn", "nr5g_arfcn": "Nr_fcn",
	"nr5g_action_channel": "Nr_fcn", "NR_ARFCN": "Nr_fcn",
	"nr_bandwidth": "Nr_bands_widths", "5g_bandwidth": "Nr_bands_widths",
	"nr5g_bandwidth": "Nr_bands_widths", "NR_BW": "Nr_bands_widths",
	"nr_pci": "Nr_pci", "5g_pci": "Nr_pci", "nr5g_pci": "Nr_pci", "NR_PCI": "Nr_pci",
	"nr_cell_id": "Nr_cell_id", "5g_cell_id": "Nr_cell_id",
	"nr5g_cell_id": "Nr_cell_id", "NR_CELL_ID": "Nr_cell_id",

	// CA 状态（载波聚合）
	"lteca_state":              "lteca_state",
	"wan_lte_ca":               "wan_lte_ca",
	"lteca":                    "lteca",
	"ltecasig":                 "ltecasig",
	"nrca":                     "nrca",
	"lte_multi_ca_scell_sig_info": "lte_multi_ca_scell_sig_info",
	"lte_ca_pcell_band":        "lte_ca_pcell_band",
	"lte_ca_pcell_bandwidth":   "lte_ca_pcell_bandwidth",
	"lte_ca_scell_info":        "lte_ca_scell_info",

	// 频段锁定状态（来自 nwinfo_get_netinfo）
	"lte_band_lock":     "lte_band_lock",
	"gw_band_lock":      "gw_band_lock",
	"nr5g_sa_band_lock": "nr_band_lock",
	"nr5g_nsa_band_lock": "nr_nsa_band_lock",
	"nr5g_nrdc_band_lock": "nr_nrdc_band_lock",
	"lock_nr_cell":      "lock_nr_cell",
	"lock_lte_cell":     "lock_lte_cell",

	// 运营商
	"network_type": "network_type",
	"operator":     "network_provider",
	"provider":     "network_provider",
	"carrier":      "network_provider",

	// 蜂窝流量 — 前端 main.js 已统一改用 ubus zwrt_data.get_wwandst 的真实字段
	// (real_*_speed / day_*/month_*/total_*), mapper 不再做"真实→旧别名"映射。
	// 这里只保留 UCI zwrt_data_commit 走过来的少量 daily_*/monthly_* 同名直通,
	// 让原始模板兜底兼容 (mapper.uciToWebMap 里仍可能产出这些名字)。
	"realtime_time":  "realtime_time",
	"total_rx_bytes": "total_rx_bytes",
	"total_tx_bytes": "total_tx_bytes",
	"day_rx_bytes":   "day_rx_bytes",
	"day_tx_bytes":   "day_tx_bytes",
	"day_time":       "day_time",
	"month_rx_bytes": "month_rx_bytes",
	"month_tx_bytes": "month_tx_bytes",
	"month_time":     "month_time",
	"real_rx_speed":  "real_rx_speed",
	"real_tx_speed":  "real_tx_speed",

	// SIM/IMEI（ubus zwrt_zte_mdm.api 返回的字段名兼容）
	"sim_iccid":        "iccid",
	"sim_imsi":         "imsi",
	"sim_msisdn":       "msisdn",
	"sim_states":       "sim_states",
	"modem_main_state": "modem_main_state",
	"pin_status":       "pin_status",
	"Operator":         "network_provider",
}

// nestedStructures 是会被扫描以查找信号字段的嵌套对象 key。
var nestedStructures = []string{
	"network_information",
	"signal_info",
	"cell_info",
	"lte_info",
	"nr_info",
	"5g_info",
	"netinfo",
	"radio_info",
	"wan_data_stats",      // ubus zwrt_data.get_wwandst 的嵌套结果
	"data_limit_settings", // ubus zwrt_data.get_wwandst_monthlimit 的嵌套结果
	"sim_info_ubus",       // ubus zwrt_zte_mdm.api.get_sim_info
	"imei_info_ubus",      // ubus zwrt_zte_mdm.api.get_imei
	"battery_info_ubus",   // ubus zwrt_bsp.battery.list
	"charger_info_ubus",   // ubus zwrt_bsp.charger.list
}

// signalFieldsToClean 是清理零值时要检查的字段名（保持与原代码一致）。
var signalFieldsToClean = []string{
	"lte_rsrp", "lte_rsrq", "lte_rssi", "Lte_snr",
	"Z5g_rsrp", "nr_rsrq", "nr_rssi", "Nr_snr",
}

// lteFieldsToClear 当只检测到 5G 信号时被清理的 4G 残留字段。
var lteFieldsToClear = []string{
	"lte_rsrp", "Lte_snr", "lte_rsrq", "Lte_bands",
	"Lte_fcn", "Lte_bands_widths", "Lte_pci", "lte_rssi", "Lte_cell_id",
}

// nrFieldsToClear 当只检测到 4G 信号时被清理的 5G 残留字段。
var nrFieldsToClear = []string{
	"Z5g_rsrp", "Nr_snr", "nr_rsrq", "Nr_bands",
	"Nr_fcn", "Nr_bands_widths", "Nr_pci", "nr_rssi", "Nr_cell_id",
}

// ----- 辅助函数 -----

// deriveSignalBar 计算并写入 network_signalbar。
func deriveSignalBar(mapped map[string]any) {
	if sb, ok := mapped["signalbar"]; ok && sb != "" && sb != "0" {
		mapped["network_signalbar"] = sb
		return
	}
	if rssi, ok := mapped["rssi"]; ok {
		if s, ok := rssi.(string); ok {
			if n, err := strconv.ParseFloat(s, 64); err == nil && n != 0 {
				bar := int((n + 113) / 62 * 5)
				bar = clamp(bar, 0, 5)
				mapped["network_signalbar"] = strconv.Itoa(bar)
				return
			}
		}
	}
	// 用 RSRP 推算（5G 优先）
	var rsrp float64
	var has bool
	if v, ok := mapped["Z5g_rsrp"]; ok && v != "" && v != "0" {
		if s, ok := v.(string); ok {
			if n, err := strconv.ParseFloat(s, 64); err == nil && n != 0 {
				rsrp, has = n, true
			}
		}
	}
	if !has {
		if v, ok := mapped["lte_rsrp"]; ok && v != "" && v != "0" {
			if s, ok := v.(string); ok {
				if n, err := strconv.ParseFloat(s, 64); err == nil && n != 0 {
					rsrp, has = n, true
				}
			}
		}
	}
	if has {
		bar := int((rsrp + 140) / 96 * 5)
		bar = clamp(bar, 0, 5)
		mapped["network_signalbar"] = strconv.Itoa(bar)
		return
	}
}

// deriveNetworkType 推断 5G/4G 并清理另一制式残留。
//
// **优先**保留 ubus 返回的字符串(如 "NR_SA"/"NR_NSA"/"LTE"),通过 normalizeNetworkType
// 映射成前端友好显示("5G SA"/"5G NSA"/"4G"等),这样能区分 SA/NSA 制式;
// 没有原始字符串时(或退化为 "0"/""),再回到老协议的数字推断 '20'/'13'。
func deriveNetworkType(mapped map[string]any) {
	if s, ok := mapped["network_type"].(string); ok {
		if friendly := normalizeNetworkType(s); friendly != "" {
			// modem 只报裸 "5G"/"NR"(未标 SA/NSA)时, 用 LTE 锚点推断: 有锚点=NSA(5G 依附 4G 组网), 否则 SA。
			if friendly == "5G" {
				if hasLTEAnchor(mapped) {
					friendly = "5G NSA"
				} else {
					friendly = "5G SA"
				}
			}
			mapped["network_type"] = friendly
			fu := strings.ToUpper(friendly)
			is5G := strings.Contains(fu, "5G")
			is4G := fu == "4G"
			// NSA 靠 LTE 锚点组网, LTE 信号(lte_rssi/lte_rsrp 等)真实有效, 不能当"残留"清掉,
			// 否则 4G RSSI 等在 NSA 下读不到。只有纯 5G SA 才没有 LTE, 需要清。
			isNSA := strings.Contains(fu, "NSA")
			if is5G && !is4G && !isNSA {
				for _, f := range lteFieldsToClear {
					delete(mapped, f)
				}
			} else if is4G && !is5G {
				for _, f := range nrFieldsToClear {
					delete(mapped, f)
				}
			}
			return
		}
	}

	has5G := hasNonZeroSignal(mapped["Z5g_rsrp"])
	has4G := hasNonZeroSignal(mapped["lte_rsrp"])

	switch {
	case has5G:
		// 无 modem 字符串时按信号推断: 5G + LTE 锚点=NSA, 否则 SA(清 LTE 残留)。
		if hasLTEAnchor(mapped) {
			mapped["network_type"] = "5G NSA"
		} else {
			mapped["network_type"] = "5G SA"
			for _, f := range lteFieldsToClear {
				delete(mapped, f)
			}
		}
	case has4G:
		mapped["network_type"] = "13"
		for _, f := range nrFieldsToClear {
			delete(mapped, f)
		}
	default:
		mapped["network_type"] = "0"
	}
}

// hasLTEAnchor 报告是否存在有效 LTE 锚点，用于在 modem 只报裸 "5G"/"NR"、
// 未标 SA/NSA 时判定制式：有 LTE 锚点即 5G NSA（依附 4G 组网），否则 5G SA。
// 判据（任一命中）：当前活动频段为 LTE / 存在 lteca 载波聚合串 / LTE 主信号非零。
func hasLTEAnchor(mapped map[string]any) bool {
	if b, ok := mapped["wan_active_band"].(string); ok &&
		strings.HasPrefix(strings.ToUpper(strings.TrimSpace(b)), "LTE") {
		return true
	}
	if s, ok := mapped["lteca"].(string); ok && s != "" && s != "0" {
		return true
	}
	return hasNonZeroSignal(mapped["lte_rsrp"]) || hasNonZeroSignal(mapped["lte_rssi"])
}

// hasNonZeroSignal 报告 v 是否为非零信号值（string 或 float64）。
func hasNonZeroSignal(v any) bool {
	if v == nil || v == "" || v == "0" {
		return false
	}
	if s, ok := v.(string); ok {
		if n, err := strconv.ParseFloat(s, 64); err == nil && n != 0 {
			return true
		}
		return false
	}
	if n, ok := v.(float64); ok && n != 0 {
		return true
	}
	return false
}

// setSignal 写入信号字段, 但不用 0/空 覆盖已存在的有效值。
// 修复本机 generic rssi:0 随机盖掉 lte_rssi:-54 导致 4G RSSI 读不到的问题; 目标未设置或本就为
// 0/空时正常写(不影响首次写入合法的 0 值, 如 pci=0)。
func setSignal(mapped map[string]any, dst string, v any) {
	if isZeroish(v) {
		if e, has := mapped[dst]; has && e != nil && !isZeroish(e) {
			return
		}
	}
	mapped[dst] = v
}

// primaryCABandwidth 从 CA 串(如 lteca "443,1,0,300,20;...")取首个载波第 idx 段(主载波带宽 MHz)。
func primaryCABandwidth(v any, idx int) string {
	s, _ := v.(string)
	if s == "" {
		return ""
	}
	fields := strings.Split(strings.Split(s, ";")[0], ",")
	if idx >= len(fields) {
		return ""
	}
	bw := strings.TrimSpace(fields[idx])
	if bw == "" || bw == "0" || bw == "-1" {
		return ""
	}
	return bw
}

// isZeroish 报告 v 是否是 ""/"0"/0 这类零值。
func isZeroish(v any) bool {
	switch x := v.(type) {
	case string:
		return x == "" || x == "0"
	case float64:
		return x == 0
	case int:
		return x == 0
	}
	return false
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// boardReleaseString 从 system_board.release 取真实系统版本号。
// 优先 description(常是带空格的人类可读串),退到 version(纯版本号)。
// 找不到返回空串,让调用方走下一级兜底。
func boardReleaseString(mapped map[string]any) string {
	sb, ok := mapped["system_board"].(map[string]any)
	if !ok {
		return ""
	}
	rel, ok := sb["release"].(map[string]any)
	if !ok {
		return ""
	}
	for _, k := range []string{"description", "version"} {
		if v, ok := rel[k]; ok {
			if s, ok := v.(string); ok {
				if t := strings.TrimSpace(s); t != "" {
					return t
				}
			}
		}
	}
	return ""
}

// providerFullnames 运营商缩写 → 商品英文全名映射。
// 前端再按语言把 "China Unicom" 翻译成 "中国联通"/"China Unicom"/日越文等。
// 用统一的英文中介键是为了同时支持原始大写缩写(UNICOM/CMCC...)与潜在
// 大小写差异,让前端只需维护一套"English fullname → t() key"的字典。
var providerFullnames = map[string]string{
	"CMCC":         "China Mobile",
	"CUCC":         "China Unicom",
	"UNICOM":       "China Unicom",
	"CT":           "China Telecom",
	"CTCC":         "China Telecom",
	"CHINATELECOM": "China Telecom",
	"CHN-UNICOM":   "China Unicom",
	"CBN":          "China Broadcast",
}

// providerFullname 把运营商缩写(大小写不敏感)转英文全名,未命中返回空串
// (让调用方决定要不要往结果里塞)。
func providerFullname(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if v, ok := providerFullnames[strings.ToUpper(s)]; ok {
		return v
	}
	return ""
}

// normalizeNetworkType 把 ubus 返回的 modem 制式字符串转成用户友好显示。
//
// U60Pro 上 zte_nwinfo_api.nwinfo_get_netinfo 的 network_type 字段是字符串,
// 常见值: NR_SA / NR_NSA / NR_5GA / NR / LTE / TDD-LTE / WCDMA / NO_SERVICE。
// 直接展示原值会出现 "NR_SA",用户期望看到 "5G SA"。
//
// 返回空串表示无法识别,调用方应回退到老协议的数字代码('20'/'13')。
func normalizeNetworkType(s string) string {
	t := strings.TrimSpace(s)
	if t == "" || t == "0" || strings.EqualFold(t, "NO_SERVICE") {
		return ""
	}
	upper := strings.ToUpper(t)
	// 先把分隔符去掉再匹配, 否则 "5G-A" / "5G_A" / "5G A" 这类写法不含连续子串 "5GA",
	// 会漏判成普通 "5G"(用户反馈的 "5GA 无法识别")。同时兼容 "NR_5GA"/"5.5G"/"5G ADVANCED"。
	compact := strings.NewReplacer("_", "", "-", "", " ", "", ".", "").Replace(upper)
	switch {
	case strings.Contains(compact, "5GA") || strings.Contains(compact, "55G") || strings.Contains(compact, "ADVANCED"):
		return "5GA"
	// NSA 必须先于 SA 判断("NSA" 本身含子串 "SA"); 兼容 "NR_NSA"/"NR5G_NSA"/"ENDC" 等写法。
	case strings.Contains(compact, "NSA") || strings.Contains(compact, "ENDC"):
		return "5G NSA"
	case strings.Contains(compact, "SA"):
		return "5G SA"
	case strings.HasPrefix(compact, "NR") || strings.Contains(compact, "5G"):
		return "5G"
	case strings.Contains(compact, "LTE") || compact == "4G":
		return "4G"
	case strings.Contains(compact, "WCDMA") || strings.Contains(compact, "HSPA"):
		return "3G"
	case strings.Contains(compact, "GSM") || strings.Contains(compact, "GPRS") || strings.Contains(compact, "EDGE"):
		return "2G"
	}
	return ""
}
