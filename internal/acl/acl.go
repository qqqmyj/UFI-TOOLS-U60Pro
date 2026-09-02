// Package acl 接入设备访问控制 (MAC 黑/白名单).
//
// 设计:
//   - 状态完全从设备实时获取，不本地持久化
//   - 通过 ZTE ubus zwrt_wlan.set 接口设置 MAC 过滤
//   - 通过 ZTE ubus router_get_lan_filter_rule 读取当前状态
//   - 模式:
//     0=off       关闭过滤
//     1=blacklist 黑名单模式
//     2=whitelist 白名单模式
package acl

import (
	"regexp"
	"strings"
	"sync"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// ACL 模式常量, 与前端 main.js 约定 (AclMode 字段)。
const (
	ModeOff       = 0
	ModeBlacklist = 1
	ModeWhitelist = 2
)

// State ACL 当前状态。
type State struct {
	Mode          int      `json:"mode"`
	BlackMacList  []string `json:"black_mac_list"`
	WhiteMacList  []string `json:"white_mac_list"`
	BlackNameList []string `json:"black_name_list"`
	WhiteNameList []string `json:"white_name_list"`
}

// UBUS 是 ubus 客户端子集, 用于 ZTE 固件原生 MAC 过滤接口。
type UBUS interface {
	Call(service, method string, params map[string]any) map[string]any
}

// Manager 是 ACL 管理器, 线程安全。
type Manager struct {
	ubus UBUS
	mu   sync.Mutex
	cur  State
}

// New 构造 Manager; 初始状态为 off。
func New(ub UBUS) *Manager {
	return &Manager{ubus: ub}
}

// Get 返回当前 ACL 状态的拷贝。
func (m *Manager) Get() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneState(m.cur)
}

// Set 校验、应用新 ACL 状态到设备。
func (m *Manager) Set(s State) error {
	s.BlackMacList = sanitizeMACs(s.BlackMacList)
	s.WhiteMacList = sanitizeMACs(s.WhiteMacList)
	s.BlackNameList = trimAll(s.BlackNameList)
	s.WhiteNameList = trimAll(s.WhiteNameList)
	if s.Mode < ModeOff || s.Mode > ModeWhitelist {
		s.Mode = ModeOff
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.applyUbus(s); err != nil {
		return err
	}
	m.cur = s
	return nil
}

// applyUbus 使用 ZTE 固件 zwrt_wlan.set 接口设置 MAC 过滤。
func (m *Manager) applyUbus(s State) error {
	if m.ubus == nil {
		return nil
	}

	denyList := []any{}
	allowList := []any{}
	macfilter := "deny"

	switch s.Mode {
	case ModeBlacklist:
		macfilter = "deny"
		for _, mac := range s.BlackMacList {
			denyList = append(denyList, mac)
		}
	case ModeWhitelist:
		macfilter = "allow"
		for _, mac := range s.WhiteMacList {
			allowList = append(allowList, mac)
		}
	case ModeOff:
		macfilter = "deny"
	}

	payload := map[string]any{
		"main_2g": map[string]any{
			"isTest":       false,
			"macfilter":    macfilter,
			"allowmaclist": allowList,
			"denymaclist":  denyList,
		},
		"main_5g": map[string]any{
			"isTest":       false,
			"macfilter":    macfilter,
			"allowmaclist": allowList,
			"denymaclist":  denyList,
		},
		"guest_2g": map[string]any{
			"isTest":       false,
			"macfilter":    macfilter,
			"allowmaclist": allowList,
			"denymaclist":  denyList,
		},
		"guest_5g": map[string]any{
			"isTest":       false,
			"macfilter":    macfilter,
			"allowmaclist": allowList,
			"denymaclist":  denyList,
		},
		"source_module": "web",
	}

	res := m.ubus.Call("zwrt_wlan", "set", payload)
	if HasError(res) {
		log.Warn("acl: zwrt_wlan.set failed", "err", res["error"])
		return nil
	}
	return nil
}

// SyncFromUbus 从 ZTE ubus 实时读取当前 ACL 状态并同步到内存。
func (m *Manager) SyncFromUbus() {
	if m.ubus == nil {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// 读取黑名单
	res := m.ubus.Call("zwrt_router.api", "router_get_lan_filter_rule", nil)
	if HasError(res) {
		log.Debug("acl: ubus router_get_lan_filter_rule failed", "err", res["error"])
		return
	}

	var blackMacs []string
	if ruleList, ok := res["lan_filter_rule"].([]any); ok {
		for _, item := range ruleList {
			if rule, ok := item.(map[string]any); ok {
				if mac, ok := rule["mac"].(string); ok && mac != "" {
					blackMacs = append(blackMacs, strings.ToLower(strings.TrimSpace(mac)))
				}
			}
		}
	}

	// 读取 WiFi MAC 过滤模式
	wlanRes := m.ubus.Call("zwrt_wlan", "get", nil)
	if !HasError(wlanRes) {
		if main2g, ok := wlanRes["main_2g"].(map[string]any); ok {
			if mf, ok := main2g["macfilter"].(string); ok {
				switch mf {
				case "allow":
					m.cur.Mode = ModeWhitelist
					if allowList, ok := main2g["allowmaclist"].([]any); ok {
						m.cur.WhiteMacList = make([]string, 0, len(allowList))
						for _, item := range allowList {
							if mac, ok := item.(string); ok && mac != "" {
								m.cur.WhiteMacList = append(m.cur.WhiteMacList, strings.ToLower(strings.TrimSpace(mac)))
							}
						}
					}
					m.cur.BlackMacList = nil
					log.Info("acl: synced whitelist from ubus", "count", len(m.cur.WhiteMacList))
				case "deny":
					if len(blackMacs) > 0 {
						m.cur.Mode = ModeBlacklist
						m.cur.BlackMacList = blackMacs
						m.cur.WhiteMacList = nil
						log.Info("acl: synced blacklist from ubus", "count", len(blackMacs))
					} else {
						m.cur.Mode = ModeOff
						m.cur.BlackMacList = nil
						m.cur.WhiteMacList = nil
						log.Debug("acl: ubus returned empty filter rules, mode=off")
					}
				}
			}
		}
	}
}

var macRe = regexp.MustCompile(`^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){5}$`)

// sanitizeMACs 归一化 + 去重 + 过滤非法 MAC。统一小写。
func sanitizeMACs(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		s := strings.ToLower(strings.TrimSpace(raw))
		if !macRe.MatchString(s) {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// trimAll 去空白并丢弃空串。
func trimAll(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t == "" {
			continue
		}
		out = append(out, t)
	}
	return out
}

func cloneState(s State) State {
	cp := State{Mode: s.Mode}
	if len(s.BlackMacList) > 0 {
		cp.BlackMacList = append([]string(nil), s.BlackMacList...)
	}
	if len(s.WhiteMacList) > 0 {
		cp.WhiteMacList = append([]string(nil), s.WhiteMacList...)
	}
	if len(s.BlackNameList) > 0 {
		cp.BlackNameList = append([]string(nil), s.BlackNameList...)
	}
	if len(s.WhiteNameList) > 0 {
		cp.WhiteNameList = append([]string(nil), s.WhiteNameList...)
	}
	return cp
}

// HasError 判断 ubus 返回 map 是否带 "error" 字段。
func HasError(m map[string]any) bool {
	if m == nil {
		return true
	}
	_, ok := m["error"]
	return ok
}
