// Package device — lan.go: ZTE U60Pro 路由器 LAN/DHCP/DNS/MTU 设置的 ubus 操作。
//
// 与 zwrt_router.api 的子方法一一对应 (与 ZTE Web 原生 service_rpc.js 一致):
//
//	router_set_dhcp_mode    ← {dhcp_enabled, dhcp_start, dhcp_limit, dhcp_leasetime}
//	router_set_static_mode  ← {ipaddr, netmask}
//	router_set_lan_dns      ← {dns1, dns2}
//	router_set_wan_mtu      ← {wan_mtu}
//
// 与 SetLANPara (router_set_lan_para 透传整包) 互补:
//   - SetLANPara 是兜底通道, 一次 commit 改多个字段, 适合 UI 提交完整表单;
//   - 本文件 4 个方法对应"只改一个维度"的细粒度调用, 对接 ZTE Web 原 UI 行为。
package device

import (
	"errors"

	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

// SetDhcpMode 切换为 DHCP 服务器模式 (LAN 自动分配 IP)。
// payload 透传给 ubus, 调用方按需放 dhcp_enabled/dhcp_start/dhcp_limit/dhcp_leasetime。
func (c *Collector) SetDhcpMode(payload map[string]any) error {
	return c.callRouterAPI("router_set_dhcp_mode", payload)
}

// SetStaticMode 切换为静态 LAN IP 模式 (关闭 DHCP 服务器, 固定网关 IP)。
// payload 必含 ipaddr/netmask。
func (c *Collector) SetStaticMode(payload map[string]any) error {
	return c.callRouterAPI("router_set_static_mode", payload)
}

// SetLanDns 设置 LAN DHCP 下发的 DNS 及 DNS 代理开关。
// payload 可含: dns1, dns2, lan_dns_manual_enable (Integer 0/1), lan_dns_manual_enable_v6 (Integer 0/1)。
func (c *Collector) SetLanDns(payload map[string]any) error {
	return c.callRouterAPI("router_set_lan_dns", payload)
}

// DnsProxyInfo 读取 DNS 代理状态。
// ubus: zwrt_router.api.router_get_dns_para → 返回 lan_dns_manual_enable / lan_dns_manual_enable_v6 等字段。
func (c *Collector) DnsProxyInfo() map[string]any {
	res := c.ubus.Call("zwrt_router.api", "router_get_dns_para", nil)
	if ubus.HasError(res) {
		return nil
	}
	return res
}

// SetWanMtu 设置 WAN MTU。
// payload 必含 wan_mtu。
func (c *Collector) SetWanMtu(payload map[string]any) error {
	return c.callRouterAPI("router_set_wan_mtu", payload)
}

// callRouterAPI 抽出 zwrt_router.api.<method> + 统一错误格式。
func (c *Collector) callRouterAPI(method string, payload map[string]any) error {
	res := c.ubus.Call("zwrt_router.api", method, payload)
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New(method + " failed")
	}
	return nil
}
