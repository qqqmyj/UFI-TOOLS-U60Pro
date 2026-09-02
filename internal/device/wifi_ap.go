// wifi_ap.go — 读取/写入 ZTE U60Pro 的 WiFi AP 配置。
//
// 全部走 ubus zwrt_wlan 接口:
//   - 读取: zwrt_wlan.status + iface_report + wlan_get_key
//   - 写入: zwrt_wlan.set
package device

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/shell"
	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

// WiFiAccessPoint 单个 AP 的 goform 视图。
type WiFiAccessPoint struct {
	AccessPointIndex        string `json:"AccessPointIndex"`
	ChipIndex               int    `json:"ChipIndex"`
	SSID                    string `json:"SSID"`
	Password                string `json:"Password"` // base64
	AuthMode                string `json:"AuthMode"`
	EncrypType              string `json:"EncrypType"`
	ApMaxStationNumber      string `json:"ApMaxStationNumber"`
	ApBroadcastDisabled     string `json:"ApBroadcastDisabled"`
	ApIsolate               string `json:"ApIsolate"`
	AccessPointSwitchStatus string `json:"AccessPointSwitchStatus"`
	PmfSwitch               string `json:"Pmf_switch"`
	QrImageUrl              string `json:"QrImageUrl"`
}

// setupWiFiSession 与设备建立 AES 会话密钥，用于解密 wlan_get_key 返回的密码。
// 流程: web_crt_get → 生成随机密钥 → RSA 加密 → web_http_enstr_set。
// 返回 (sessionKeyHex, enstrBase64)。
func (c *Collector) setupWiFiSession() (string, string) {
	crtRes := c.ubus.Call("zwrt_web", "web_crt_get", nil)
	if ubus.HasError(crtRes) {
		log.Warn("web_crt_get failed", "error", crtRes["error"])
		return "", ""
	}
	crtPEM, _ := crtRes["result"].(string)
	if crtPEM == "" {
		log.Warn("web_crt_get: empty result", "raw", crtRes)
		return "", ""
	}

	crtPEM = normalizePEM(crtPEM)
	block, _ := pem.Decode([]byte(crtPEM))
	if block == nil {
		log.Warn("web_crt_get: failed to decode PEM")
		return "", ""
	}

	var pubKey *rsa.PublicKey
	if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
		if pk, ok := cert.PublicKey.(*rsa.PublicKey); ok {
			pubKey = pk
		}
	}
	if pubKey == nil {
		if pk, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
			if rk, ok := pk.(*rsa.PublicKey); ok {
				pubKey = rk
			}
		}
	}
	if pubKey == nil {
		log.Warn("web_crt_get: no RSA public key in PEM")
		return "", ""
	}

	sessionKeyBytes := make([]byte, 32)
	if _, err := rand.Read(sessionKeyBytes); err != nil {
		log.Warn("generate session key failed", "error", err)
		return "", ""
	}
	sessionKeyHex := hex.EncodeToString(sessionKeyBytes) // 64 hex 字符

	// RSA 加密的是 hex 字符串的 ASCII 字节，不是原始密钥字节
	encrypted, err := rsa.EncryptPKCS1v15(rand.Reader, pubKey, []byte(sessionKeyHex))
	if err != nil {
		log.Warn("RSA encrypt session key failed", "error", err)
		return "", ""
	}

	enstr := base64.StdEncoding.EncodeToString(encrypted)
	res := c.ubus.Call("zwrt_web", "web_http_enstr_set", map[string]any{
		"web_enstr": enstr,
	})
	if ubus.HasError(res) {
		log.Warn("web_http_enstr_set failed", "error", res["error"])
		return "", ""
	}

	return sessionKeyHex, enstr
}

// decryptWiFiPassword 解密 wlan_get_key 返回的 key_encode。
//
// 官方 service_rpc.js 的 p(e) 函数:
//  1. Base64 → Hex
//  2. 前 32 hex 字符(16字节) = IV, 剩余 = 密文
//  3. AES-256-CBC 解密(密钥 uo = 64 hex 字符 = 32 字节)
//  4. 解密结果是 Base64 编码的密码，再 Base64 解码 → 明文
func encryptWiFiPassword(plaintext, sessionKeyHex string) string {
	if plaintext == "" || sessionKeyHex == "" {
		return ""
	}
	key, err := hex.DecodeString(sessionKeyHex)
	if err != nil || len(key) < 16 {
		return ""
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}
	padLen := aes.BlockSize - len(plaintext)%aes.BlockSize
	padded := make([]byte, len(plaintext)+padLen)
	copy(padded, plaintext)
	for i := len(plaintext); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	iv := make([]byte, aes.BlockSize)
	rand.Read(iv)
	mode := cipher.NewCBCEncrypter(block, iv)
	ct := make([]byte, len(padded))
	mode.CryptBlocks(ct, padded)
	result := make([]byte, len(iv)+len(ct))
	copy(result, iv)
	copy(result[len(iv):], ct)
	return base64.StdEncoding.EncodeToString(result)
}

func decryptWiFiPassword(encoded, sessionKeyHex string) string {
	if encoded == "" || sessionKeyHex == "" {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return ""
	}
	if len(raw) <= aes.BlockSize {
		return ""
	}
	key, err := hex.DecodeString(sessionKeyHex)
	if err != nil || len(key) < 16 {
		return ""
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}
	iv := raw[:aes.BlockSize]
	ct := raw[aes.BlockSize:]
	if len(ct)%aes.BlockSize != 0 {
		return ""
	}
	mode := cipher.NewCBCDecrypter(block, iv)
	pt := make([]byte, len(ct))
	mode.CryptBlocks(pt, ct)
	if len(pt) == 0 {
		return ""
	}
	pad := int(pt[len(pt)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(pt) {
		return ""
	}
	for i := len(pt) - pad; i < len(pt); i++ {
		if pt[i] != byte(pad) {
			return ""
		}
	}
	decrypted := string(pt[:len(pt)-pad])

	// 官方: AES 解密结果是 Base64 编码的密码，需要再解码
	if decoded, err := base64.StdEncoding.DecodeString(decrypted); err == nil && len(decoded) > 0 {
		return string(decoded)
	}
	return decrypted
}

// normalizePEM 修复设备返回的单行 PEM（无换行）为标准多行格式。
// 设备返回: "-----BEGIN PUBLIC KEY-----MIIBIjAN...Bgkqhki-----END PUBLIC KEY-----"
// 标准格式: "-----BEGIN PUBLIC KEY-----\nMIIBIjAN...\n-----END PUBLIC KEY-----\n"
func normalizePEM(s string) string {
	s = strings.TrimSpace(s)
	for _, prefix := range []string{"-----BEGIN ", "-----END "} {
		idx := strings.Index(s, prefix)
		if idx < 0 {
			continue
		}
		// 找到 marker 的闭合 "-----"
		closeIdx := strings.Index(s[idx+len(prefix):], "-----")
		if closeIdx < 0 {
			continue
		}
		markerEnd := idx + len(prefix) + closeIdx + len("-----")
		// 在 marker 后面插入换行（base64 内容不能紧跟在 marker 后面）
		if markerEnd < len(s) && s[markerEnd] != '\n' {
			s = s[:markerEnd] + "\n" + s[markerEnd:]
		}
		// 在 marker 前面插入换行
		if idx > 0 && s[idx-1] != '\n' {
			s = s[:idx] + "\n" + s[idx:]
		}
	}
	return s + "\n"
}

// WiFiInfo 返回 ResponseList + WiFiModuleSwitch + BandSteeringSwitch。
// 密码读取三级降级: wlan_get_key → wlan_uci_get_section.key → iface_report AES 解密。
func (c *Collector) WiFiInfo() map[string]any {
	wifiStatus := c.ubus.Call("zwrt_wlan", "status", nil)

	out := map[string]any{
		"ResponseList":       []WiFiAccessPoint{},
		"WiFiModuleSwitch":   "0",
		"BandSteeringSwitch": "0",
	}

	// WiFi 模块开关
	for _, key := range []string{"wifiSwitch", "wifi_onoff", "wifi_switch", "enabled"} {
		if v, ok := wifiStatus[key]; ok {
			if fmt.Sprintf("%v", v) == "1" {
				out["WiFiModuleSwitch"] = "1"
			}
			break
		}
	}
	// Band Steering
	for _, key := range []string{"wifiBandSteeringSwitch", "band_steering", "lbd_enable"} {
		if v, ok := wifiStatus[key]; ok {
			if fmt.Sprintf("%v", v) == "1" {
				out["BandSteeringSwitch"] = "1"
			}
			break
		}
	}

	// AP 配置: 使用 wlan_uci_get_section 逐频段读取
	type bandSection struct {
		name string
		chip int
	}
	aps := make([]WiFiAccessPoint, 0, 2)
	for _, bs := range []bandSection{{"main_2g", 0}, {"main_5g", 1}} {
		res := c.ubus.Call("zwrt_wlan", "wlan_uci_get_section", map[string]any{
			"section": bs.name,
		})
		log.Debug("wlan_uci_get_section", "section", bs.name, "error", ubus.HasError(res))
		if ubus.HasError(res) {
			continue
		}
		ap := parseUCISectionToAP(bs.name, bs.chip, res)
		log.Debug("parseUCISectionToAP", "section", bs.name, "ssid", ap.SSID, "auth", ap.AuthMode)
		if ap.SSID != "" {
			aps = append(aps, ap)
		}
	}

	// === 密码读取 ===
	// open-u60-pro 方案: 直接用 uci get wireless.main_2g.key 读取明文密码。
	// 这是最可靠的方式，完全绕过 AES 加密流程。
	keyData := make(map[string]string)

	for _, bs := range []bandSection{{"main_2g", 0}, {"main_5g", 1}} {
		res := c.ubus.Call("uci", "get", map[string]any{
			"config":  "wireless",
			"section": bs.name,
		})
		if !ubus.HasError(res) {
			if vals, ok := res["values"].(map[string]any); ok {
				if key, ok := vals["key"].(string); ok && key != "" {
					keyData[bs.name] = base64.StdEncoding.EncodeToString([]byte(key))
				}
			}
		}
	}

	if len(keyData) > 0 {
		log.Debug("wifi passwords from uci", "count", len(keyData))
	} else {
		log.Debug("uci key empty, trying http aes fallback")
		if shell.IsLinuxHost() {
			httpKeys := c.fetchWiFiPasswordsViaHTTP()
			if len(httpKeys) > 0 {
				keyData = httpKeys
			}
		}
	}

	log.Debug("wifi_key_data", "keyCount", len(keyData))
	for i := range aps {
		if pwd, ok := keyData[aps[i].AccessPointIndex]; ok && pwd != "" {
			aps[i].Password = pwd
		}
	}

	// 有活跃 AP 则认为 WiFi 已开启
	if out["WiFiModuleSwitch"] == "0" && len(aps) > 0 {
		out["WiFiModuleSwitch"] = "1"
	}

	out["ResponseList"] = aps
	return out
}

// parseUCISectionToAP 从 wlan_uci_get_section 的响应解析出 WiFiAccessPoint。
// 响应格式: {"ssid":"X-U60Pro","encryption":"psk2+ccmp","key":"明文密码","disabled":"0","hidden":"0","isolate":"0","pmf":"0",...}
func parseUCISectionToAP(sectionName string, chip int, m map[string]any) WiFiAccessPoint {
	getStr := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k]; ok {
				return fmt.Sprintf("%v", v)
			}
		}
		return ""
	}

	enc := getStr("encryption")

	switchStatus := "1"
	if getStr("disabled") == "1" {
		switchStatus = "0"
	}

	pwd := getStr("key")
	var pwdB64 string
	if pwd != "" {
		pwdB64 = base64.StdEncoding.EncodeToString([]byte(pwd))
	}

	return WiFiAccessPoint{
		AccessPointIndex:        sectionName,
		ChipIndex:               chip,
		SSID:                    getStr("ssid"),
		Password:                pwdB64,
		AuthMode:                enc,
		EncrypType:              "",
		ApMaxStationNumber:      defaultStr(getStr("maxassoc", "ApMaxStationNumber"), "32"),
		ApBroadcastDisabled:     defaultStr(getStr("hidden", "ApBroadcastDisabled"), "0"),
		ApIsolate:               defaultStr(getStr("isolate", "ApIsolate"), "0"),
		AccessPointSwitchStatus: switchStatus,
		PmfSwitch:               defaultStr(getStr("pmf", "Pmf_switch"), "0"),
		QrImageUrl:              fmt.Sprintf("/api/wifi/qrcode?chip=%d&t=%d", chip, time.Now().UnixMilli()),
	}
}

// extractKeyMap 从 wlan_get_key 的 ubus 响应中提取密码 map。
// 实际返回格式: {"wlan_keys":[{"section_name":"main_2g","key_encode":"..."}]}
func extractKeyMap(res map[string]any) map[string]any {
	if ubus.HasError(res) {
		return nil
	}
	if arr, ok := res["wlan_keys"].([]any); ok {
		m := make(map[string]any, len(arr))
		for _, item := range arr {
			kv, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, _ := kv["section_name"].(string)
			key, _ := kv["key_encode"].(string)
			if name != "" && key != "" {
				m[name] = key
			}
		}
		if len(m) > 0 {
			return m
		}
	}
	if _, ok := res["main_2g"].(string); ok {
		return res
	}
	if _, ok := res["main_5g"].(string); ok {
		return res
	}
	for _, nested := range []string{"result", "key", "keys"} {
		if m, ok := res[nested].(map[string]any); ok {
			if _, ok := m["main_2g"].(string); ok {
				return m
			}
		}
	}
	return nil
}

// parseIfaceToAP 从 iface_report 的单个 iface map 解析出 WiFiAccessPoint。
func parseIfaceToAP(m map[string]any) WiFiAccessPoint {
	getStr := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k]; ok {
				return fmt.Sprintf("%v", v)
			}
		}
		return ""
	}

	ssid := getStr("ssid", "SSID")
	key := getStr("key", "password", "Password")
	enc := getStr("encryption", "Encryption")
	chip := detectBand(m)
	apIndex := detectAPIndex(m, chip)

	switchStatus := "1"
	if v := getStr("AccessPointSwitchStatus"); v != "" {
		switchStatus = v
	} else if v := getStr("disabled"); v != "" {
		switchStatus = invertOnOff(v)
	}

	return WiFiAccessPoint{
		AccessPointIndex:        apIndex,
		ChipIndex:               chip,
		SSID:                    ssid,
		Password:                base64.StdEncoding.EncodeToString([]byte(key)),
		AuthMode:                enc,
		EncrypType:              "",
		ApMaxStationNumber:      defaultStr(getStr("maxassoc", "ApMaxStationNumber"), "32"),
		ApBroadcastDisabled:     defaultStr(getStr("hidden", "ApBroadcastDisabled"), "0"),
		ApIsolate:               defaultStr(getStr("isolate", "ApIsolate"), "0"),
		AccessPointSwitchStatus: switchStatus,
		PmfSwitch:               defaultStr(getStr("pmf", "Pmf_switch"), "0"),
		QrImageUrl:              fmt.Sprintf("/api/wifi/qrcode?chip=%d&t=%d", chip, time.Now().UnixMilli()),
	}
}

// detectBand 从 iface map 推断频段: 0=2.4G, 1=5G。
func detectBand(m map[string]any) int {
	if v, ok := m["frequency"]; ok {
		var freq float64
		switch val := v.(type) {
		case float64:
			freq = val
		case string:
			fmt.Sscanf(val, "%f", &freq)
		}
		if freq > 3000 {
			return 1
		}
		if freq > 0 {
			return 0
		}
	}
	if v, ok := m["channel"]; ok {
		var ch int
		switch val := v.(type) {
		case float64:
			ch = int(val)
		case string:
			fmt.Sscanf(val, "%d", &ch)
		}
		if ch > 14 {
			return 1
		}
		if ch > 0 {
			return 0
		}
	}
	if v, ok := m["band"].(string); ok {
		b := strings.ToLower(v)
		if strings.Contains(b, "5") {
			return 1
		}
		if strings.Contains(b, "2") {
			return 0
		}
	}
	if v, ok := m["ifname"].(string); ok {
		name := strings.ToLower(v)
		if strings.Contains(name, "wlan2") || strings.Contains(name, "wlan3") {
			return 1
		}
		if strings.Contains(name, "wlan0") || strings.Contains(name, "wlan1") {
			return 0
		}
	}
	ssid := ""
	if v, ok := m["ssid"].(string); ok {
		ssid = v
	}
	if strings.Contains(ssid, "5G") || strings.Contains(ssid, "5g") {
		return 1
	}
	return 0
}

// detectAPIndex 从 iface map 推断 AP 索引。
func detectAPIndex(m map[string]any, chip int) string {
	if v, ok := m["apIndex"].(string); ok && v != "" {
		return v
	}
	if v, ok := m["AccessPointIndex"].(string); ok && v != "" {
		return v
	}
	if v, ok := m["ifname"].(string); ok {
		name := strings.ToLower(v)
		if strings.Contains(name, "wlan1") || strings.Contains(name, "ath1") {
			if chip == 1 {
				return "guest_5g"
			}
			return "guest_2g"
		}
		if strings.Contains(name, "wlan3") || strings.Contains(name, "ath3") {
			return "guest_5g"
		}
	}
	if v, ok := m["mode"].(string); ok {
		if strings.Contains(strings.ToLower(v), "guest") {
			if chip == 1 {
				return "guest_5g"
			}
			return "guest_2g"
		}
	}
	if chip == 1 {
		return "main_5g"
	}
	return "main_2g"
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}

func (c *Collector) SetAccessPointInfo(p WiFiAccessPoint) error {
	section := "wireless." + p.AccessPointIndex
	if p.AccessPointIndex == "" {
		section = "wireless.main_2g"
	}

	pwd, err := base64.StdEncoding.DecodeString(p.Password)
	if err != nil && p.Password != "" {
		pwd = []byte(p.Password)
	}

	if p.SSID != "" {
		if err := c.uci.Set(section+".ssid", p.SSID); err != nil {
			return fmt.Errorf("set ssid: %w", err)
		}
	}
	if enc := authToEncryption(p.AuthMode, p.EncrypType); enc != "" {
		if err := c.uci.Set(section+".encryption", enc); err != nil {
			return fmt.Errorf("set encryption: %w", err)
		}
	}
	if p.AuthMode != "OPEN" && len(pwd) > 0 {
		if err := c.uci.Set(section+".key", string(pwd)); err != nil {
			return fmt.Errorf("set key: %w", err)
		}
	}
	if p.PmfSwitch != "" {
		_ = c.uci.Set(section+".pmf", p.PmfSwitch)
	}
	if p.ApMaxStationNumber != "" {
		_ = c.uci.Set(section+".maxassoc", p.ApMaxStationNumber)
	}
	if p.ApBroadcastDisabled != "" {
		_ = c.uci.Set(section+".hidden", p.ApBroadcastDisabled)
	}
	if p.ApIsolate != "" {
		_ = c.uci.Set(section+".isolate", p.ApIsolate)
	}
	if err := c.uci.Commit("wireless"); err != nil {
		return fmt.Errorf("commit wireless: %w", err)
	}

	rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rcancel()
	if _, err := shell.RunCombined(rctx, 3*time.Second, "ubus", "call", "zwrt_wlan", "reload", "{}"); err != nil {
		_, _ = shell.RunCombined(rctx, 3*time.Second, "wifi", "reload")
	}
	return nil
}

// SwitchWiFiModule 通过 ubus zwrt_wlan.set 开关整个 WiFi 模块。
func (c *Collector) SwitchWiFiModule(option string) error {
	if option != "0" && option != "1" {
		return fmt.Errorf("invalid SwitchOption %q, want 0 or 1", option)
	}
	res := c.ubus.Call("zwrt_wlan", "set", map[string]any{
		"SwitchOption": atoi(option),
	})
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return fmt.Errorf("zwrt_wlan.set: %s", errStr)
		}
		return fmt.Errorf("zwrt_wlan.set failed")
	}
	return nil
}

// SwitchWiFiChip 通过 ubus zwrt_wlan.set 开关单个 WiFi 频段。
func (c *Collector) SwitchWiFiChip(chipEnum string, enable bool) error {
	res := c.ubus.Call("zwrt_wlan", "set", map[string]any{
		"ChipEnum":    chipEnum,
		"GuestEnable": 0,
	})
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return fmt.Errorf("zwrt_wlan.set: %s", errStr)
		}
		return fmt.Errorf("zwrt_wlan.set failed")
	}
	return nil
}

// encryptionToAuth 把 encryption 字符串拆成 (AuthMode, EncrypType)。
func encryptionToAuth(enc string) (string, string) {
	enc = strings.ToLower(strings.TrimSpace(enc))
	switch {
	case enc == "" || enc == "none":
		return "OPEN", "NONE"
	case strings.Contains(enc, "psk-mixed"), strings.Contains(enc, "psk2+psk"):
		return "WPAPSKWPA2PSK", "TKIPCCMP"
	case strings.Contains(enc, "psk2"), strings.Contains(enc, "wpa2"):
		encType := "CCMP"
		if strings.Contains(enc, "tkip+ccmp") {
			encType = "TKIPCCMP"
		} else if strings.Contains(enc, "tkip") {
			encType = "TKIP"
		}
		return "WPA2PSK", encType
	case strings.Contains(enc, "psk"), strings.Contains(enc, "wpa"):
		encType := "TKIP"
		if strings.Contains(enc, "ccmp") {
			encType = "CCMP"
		}
		return "WPAPSK", encType
	case strings.Contains(enc, "sae-mixed"):
		return "WPA2PSKWPA3PSK", "CCMP"
	case strings.Contains(enc, "sae"):
		return "WPA3PSK", "CCMP"
	}
	return "WPA2PSK", "CCMP"
}

// authToEncryption 是 encryptionToAuth 的逆映射。
// 返回 OpenWrt UCI 格式（如 "psk2+ccmp"），与 ZTE 原始前端 HAR 抓包一致。
func authToEncryption(auth, enc string) string {
	auth = strings.ToUpper(strings.TrimSpace(auth))
	enc = strings.ToUpper(strings.TrimSpace(enc))
	switch auth {
	case "OPEN", "NONE", "":
		return "none"
	case "WPAPSKWPA2PSK", "MIXED":
		return "psk-mixed+ccmp"
	case "WPA2PSK":
		if enc == "TKIPCCMP" {
			return "psk2+tkip+ccmp"
		}
		if enc == "TKIP" {
			return "psk2+tkip"
		}
		return "psk2+ccmp"
	case "WPAPSK":
		if enc == "CCMP" {
			return "psk+ccmp"
		}
		return "psk+tkip"
	case "WPA3PSK":
		return "sae+ccmp"
	case "WPA2PSKWPA3PSK":
		return "sae-mixed+ccmp"
	}
	return ""
}

func defaultStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func invertOnOff(disabled string) string {
	if strings.TrimSpace(disabled) == "1" {
		return "0"
	}
	return "1"
}
