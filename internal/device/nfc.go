// Package device — nfc.go: 对接 ZTE U60Pro 的 NFC WiFi 配置功能。
//
// ubus 服务: zwrt_nfc
//
//	get: zwrt_nfc_wifi_get → 返回 {result: "0", switch: "1", flag: "2"}
//	set: zwrt_nfc_wifi_set → 接受 {switch: 0/1, flag: 1-6}
//
// 前端 (web-page-main/script/main.js initNFCSwitch) 把它包装成 goform 字段
// `web_wifi_nfc_switch` (GET cmd / POST goformId=WIFI_NFC_SET)。
package device

import (
	"errors"
	"fmt"

	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

// NfcWifi 是 zwrt_nfc.zwrt_nfc_wifi_get 的视图。
type NfcWifi struct {
	Enabled string `json:"switch"` // "0" / "1"
	Flag    string `json:"flag"`   // "1"-"6", 对应不同 WiFi AP 组合
}

// NfcWifiGet 读取当前 NFC 配对状态。失败时返回 ok=false 让上层用兜底值。
func (c *Collector) NfcWifiGet() (NfcWifi, bool) {
	res := c.ubus.Call("zwrt_nfc", "zwrt_nfc_wifi_get", map[string]any{})
	if ubus.HasError(res) {
		return NfcWifi{}, false
	}
	out := NfcWifi{}
	if v, ok := res["switch"].(string); ok {
		out.Enabled = v
	}
	if v, ok := res["flag"].(string); ok {
		out.Flag = v
	}
	return out, true
}

// NfcWifiSet 写入 NFC 开关 / 关联 AP。
// enabled = "0" / "1"; ap 为 flag 值 ("1"-"6"), 空字符串默认 "2"。
// ubus 签名: zwrt_nfc.zwrt_nfc_wifi_set {switch: Integer, flag: Integer}
// 设置后调用 zwrt_nfc.zwrt_nfc_wifi_change 使配置生效。
func (c *Collector) NfcWifiSet(enabled, ap string) error {
	switchVal := 0
	if enabled == "1" {
		switchVal = 1
	}
	flagVal := 2
	if ap != "" {
		if n, err := fmt.Sscanf(ap, "%d", &flagVal); n != 1 || err != nil {
			flagVal = 2
		}
	}
	if flagVal < 1 || flagVal > 6 {
		flagVal = 2
	}
	res := c.ubus.Call("zwrt_nfc", "zwrt_nfc_wifi_set", map[string]any{
		"switch": switchVal,
		"flag":   flagVal,
	})
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New("zwrt_nfc_wifi_set failed")
	}
	c.ubus.Call("zwrt_nfc", "zwrt_nfc_wifi_change", nil)
	return nil
}
