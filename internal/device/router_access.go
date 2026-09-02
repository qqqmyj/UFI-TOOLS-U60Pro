package device

import (
	"fmt"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

type AclConfig struct {
	AclMode       string
	BlackMacList  []string
	BlackNameList []string
}

type ClientDevice struct {
	MacAddr     string `json:"mac_addr"`
	HostName    string `json:"hostname"`
	IPAddr      string `json:"ip_addr"`
	ConnType    string `json:"conn_type"`
	Vendor      string `json:"vendor"`
	DevType     string `json:"devtype"`
	IsBlocked   bool   `json:"is_blocked"`
	AccessTime  string `json:"access_time"`
	DurationTime int   `json:"duration_time"`
}

func toString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return 0
	}
}

func (c *Collector) GetWirelessAccessList() []ClientDevice {
	res := c.ubus.Call("zwrt_router.api", "router_wireless_access_list", map[string]any{
		"start_id": 1,
		"end_id":   64,
	})
	if ubus.HasError(res) {
		return nil
	}
	raw, ok := res["wireless_access_list_info"].([]any)
	if !ok {
		return nil
	}
	out := make([]ClientDevice, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		dev := ClientDevice{
			MacAddr:      toString(m["mac_address"]),
			HostName:     toString(m["hostname"]),
			IPAddr:       toString(m["ip_address"]),
			ConnType:     toString(m["interface_type"]),
			Vendor:       toString(m["vendor"]),
			DevType:      toString(m["devtype"]),
			IsBlocked:    toFloat(m["is_setted_pctrl"]) == 1,
			AccessTime:   toString(m["access_time"]),
			DurationTime: int(toFloat(m["duration_time"])),
		}
		if dev.MacAddr != "" {
			out = append(out, dev)
		}
	}
	return out
}

func (c *Collector) GetLanAccessList() []ClientDevice {
	res := c.ubus.Call("zwrt_router.api", "router_lan_access_list", nil)
	if ubus.HasError(res) {
		return nil
	}
	raw, ok := res["lan_access_list_info"].([]any)
	if !ok {
		return nil
	}
	out := make([]ClientDevice, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		dev := ClientDevice{
			MacAddr:      toString(m["mac_address"]),
			HostName:     toString(m["hostname"]),
			IPAddr:       toString(m["ip_address"]),
			ConnType:     toString(m["interface_type"]),
			Vendor:       toString(m["vendor"]),
			DevType:      toString(m["devtype"]),
			IsBlocked:    toFloat(m["is_setted_pctrl"]) == 1,
			AccessTime:   toString(m["access_time"]),
			DurationTime: int(toFloat(m["duration_time"])),
		}
		if dev.MacAddr != "" {
			out = append(out, dev)
		}
	}
	return out
}

func (c *Collector) GetUserListNum() (string, bool) {
	res := c.ubus.Call("zwrt_router.api", "router_get_user_list_num", nil)
	if ubus.HasError(res) {
		return "", false
	}
	if v, ok := res["user_list_num"].(string); ok {
		return v, true
	}
	if v, ok := res["user_list_num"].(float64); ok {
		return fmt.Sprintf("%d", int(v)), true
	}
	return "", false
}

func (c *Collector) GetMacsSettedPctrl() []string {
	res := c.ubus.Call("uci", "get", map[string]any{
		"config":  "wireless",
		"section": "main_2g",
	})
	if !ubus.HasError(res) {
		if vals, ok := res["values"].(map[string]any); ok {
			if raw, ok := vals["denymaclist"].([]any); ok && len(raw) > 0 {
				out := make([]string, 0, len(raw))
				for _, item := range raw {
					if s, ok := item.(string); ok && s != "" {
						out = append(out, strings.ToLower(s))
					}
				}
				if len(out) > 0 {
					return out
				}
			}
		}
	}

	out := make([]string, 0)
	for _, dev := range c.GetWirelessAccessList() {
		if dev.IsBlocked {
			out = append(out, strings.ToLower(dev.MacAddr))
		}
	}
	for _, dev := range c.GetLanAccessList() {
		if dev.IsBlocked {
			out = append(out, strings.ToLower(dev.MacAddr))
		}
	}
	return out
}

type BlackListEntry struct {
	Mac      string
	HostName string
}

func (c *Collector) GetBlackListWithNames() []BlackListEntry {
	macs := c.GetMacsSettedPctrl()
	if len(macs) == 0 {
		return nil
	}

	nameMap := make(map[string]string)
	for _, dev := range c.GetWirelessAccessList() {
		nameMap[strings.ToLower(dev.MacAddr)] = dev.HostName
	}
	for _, dev := range c.GetLanAccessList() {
		nameMap[strings.ToLower(dev.MacAddr)] = dev.HostName
	}

	out := make([]BlackListEntry, 0, len(macs))
	for _, mac := range macs {
		out = append(out, BlackListEntry{
			Mac:      mac,
			HostName: nameMap[mac],
		})
	}
	return out
}

func (c *Collector) SetPctrl(mac string, enabled bool) error {
	if mac == "" {
		return fmt.Errorf("mac required")
	}
	currentMACs := c.GetMacsSettedPctrl()
	denyList := make([]any, 0)
	if enabled {
		seen := map[string]bool{strings.ToLower(mac): true}
		denyList = append(denyList, mac)
		for _, m := range currentMACs {
			if !seen[m] {
				seen[m] = true
				denyList = append(denyList, m)
			}
		}
	} else {
		lower := strings.ToLower(mac)
		for _, m := range currentMACs {
			if m != lower {
				denyList = append(denyList, m)
			}
		}
	}

	macfilter := "deny"
	ifaceCfg := map[string]any{
		"isTest":      false,
		"macfilter":   macfilter,
		"allowmaclist": []any{},
		"denymaclist":  denyList,
	}
	payload := map[string]any{
		"main_2g":  ifaceCfg,
		"main_5g":  ifaceCfg,
		"guest_2g": ifaceCfg,
		"guest_5g": ifaceCfg,
	}
	res := c.ubus.Call("zwrt_wlan", "set", payload)
	if ubus.HasError(res) {
		return fmt.Errorf("zwrt_wlan set denymaclist failed: %v", res["error"])
	}

	if !enabled {
		c.ubus.Call("zwrt_router", "api", map[string]any{
			"method":   "router_delete_pctrl_by_mac",
			"argument": map[string]string{"src_mac": strings.ToLower(mac)},
		})
	}

	return nil
}

func (c *Collector) RemovePctrl(mac string) error {
	return c.SetPctrl(mac, false)
}

func (c *Collector) KickMACs(macs []string) error {
	if len(macs) == 0 {
		return nil
	}
	res := c.ubus.Call("zwrt_wlan", "kick_macs", map[string]any{
		"macs": strings.Join(macs, ","),
	})
	if ubus.HasError(res) {
		return fmt.Errorf("kick_macs failed: %v", res["error"])
	}
	return nil
}

func (c *Collector) ModifyHostName(mac, hostname string) error {
	if mac == "" || hostname == "" {
		return fmt.Errorf("mac and hostname required")
	}
	res := c.ubus.Call("zwrt_router.api", "router_modify_lan_hostname", map[string]any{
		"mac":      mac,
		"hostname": hostname,
	})
	if ubus.HasError(res) {
		return fmt.Errorf("router_modify_lan_hostname failed: %v", res["error"])
	}
	return nil
}
