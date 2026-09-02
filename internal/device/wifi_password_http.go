package device

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/shell"
)

// fetchWiFiPasswordsViaHTTP 通过 HTTP ubus RPC 获取 WiFi 密码。
//
// 完整流程（与 HAR 抓包一致）：
//  1. web_login → 认证 session（web 角色）
//  2. web_crt_get → RSA 公钥
//  3. 生成 AES-128 密钥 → RSA 加密 → web_http_enstr_set 建立 AES 会话
//  4. wlan_get_key → 获取 key_encode（加密数据）
//  5. AES-128-CBC 解密 → 明文密码
func (c *Collector) fetchWiFiPasswordsViaHTTP() map[string]string {
	out := make(map[string]string)

	cookieJar := "/tmp/ufi_wifi_cookie"
	defer shell.RunCombined(context.Background(), 2*time.Second, "rm", "-f", cookieJar)

	var session string

	// Step 1: 获取认证 session
	if hash := c.GetLoginHash(); hash != "" {
		loginResp := httpPostUbus(1, cookieJar, "", "zwrt_web.web_login", []any{map[string]string{
			"password": hash,
		}})
		if loginResp != nil {
			var result []json.RawMessage
			if err := json.Unmarshal(loginResp, &result); err == nil && len(result) >= 2 {
				var data map[string]any
				if err := json.Unmarshal(result[1], &data); err == nil {
					if rc, ok := data["result"].(float64); ok && rc == 0 {
						if s, ok := data["ubus_rpc_session"].(string); ok && s != "" {
							session = s
							log.Debug("http web_login ok", "session", session[:8]+"...")
						}
					}
				}
			}
		}
	}

	if session == "" {
		log.Debug("http: no authenticated session, trying unauthenticated")
		loginResp := httpPostUbus(1, cookieJar, "", "session.login", []any{map[string]string{
			"username": "root", "password": "",
		}})
		if loginResp != nil {
			var result []json.RawMessage
			if err := json.Unmarshal(loginResp, &result); err == nil && len(result) >= 2 {
				var data map[string]any
				if err := json.Unmarshal(result[1], &data); err == nil {
					session, _ = data["ubus_rpc_session"].(string)
				}
			}
		}
		if session == "" {
			log.Warn("http: failed to get any session")
			return out
		}
	}

	// Step 2: 获取 RSA 公钥
	crtResp := httpPostUbus(2, cookieJar, session, "zwrt_web.web_crt_get", nil)
	if crtResp == nil {
		log.Warn("http web_crt_get: no response")
		return out
	}
	var crtResult []json.RawMessage
	if err := json.Unmarshal(crtResp, &crtResult); err != nil || len(crtResult) < 2 {
		log.Warn("http web_crt_get: parse failed")
		return out
	}
	var crtData map[string]any
	if err := json.Unmarshal(crtResult[1], &crtData); err != nil {
		return out
	}
	crtPEM, _ := crtData["result"].(string)
	if crtPEM == "" {
		log.Warn("http web_crt_get: empty PEM")
		return out
	}

	crtPEM = normalizePEM(crtPEM)
	block, _ := pem.Decode([]byte(crtPEM))
	if block == nil {
		log.Warn("http web_crt_get: PEM decode failed")
		return out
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
		log.Warn("http web_crt_get: no RSA key")
		return out
	}

	// Step 3: 生成 AES-256 密钥 → RSA 加密 hex 字符串 → web_http_enstr_set
	// 官方: WordArray.random(32).toString(Hex) → 64 hex 字符 → RSA.encrypt(hexString)
	sessionKeyBytes := make([]byte, 32)
	rand.Read(sessionKeyBytes)
	sessionKeyHex := hex.EncodeToString(sessionKeyBytes) // 64 hex 字符

	// RSA 加密的是 hex 字符串的 ASCII 字节，不是原始密钥字节
	encrypted, err := rsa.EncryptPKCS1v15(rand.Reader, pubKey, []byte(sessionKeyHex))
	if err != nil {
		log.Warn("http RSA encrypt failed", "err", err)
		return out
	}
	enstr := base64.StdEncoding.EncodeToString(encrypted)

	enstrResp := httpPostUbus(3, cookieJar, session, "zwrt_web.web_http_enstr_set", []any{map[string]string{"web_enstr": enstr}})
	if enstrResp == nil {
		log.Warn("http web_http_enstr_set: no response")
		return out
	}

	// Step 4: wlan_get_key → 获取 key_encode（加密数据）
	keyResp := httpPostUbus(4, cookieJar, session, "zwrt_wlan.wlan_get_key", nil)
	if keyResp == nil {
		log.Warn("http wlan_get_key: no response")
		return out
	}
	var keyResult []json.RawMessage
	if err := json.Unmarshal(keyResp, &keyResult); err != nil || len(keyResult) < 2 {
		log.Warn("http wlan_get_key: parse failed")
		return out
	}
	var keyData map[string]any
	if err := json.Unmarshal(keyResult[1], &keyData); err != nil {
		log.Warn("http wlan_get_key: data parse failed")
		return out
	}

	// Step 5: AES 解密 key_encode
	// wlan_get_key 返回格式: {"wlan_keys": [{"section_name": "main_2g", "key_encode": "..."}, ...]}
	if arr, ok := keyData["wlan_keys"].([]any); ok {
		for _, item := range arr {
			if kv, ok := item.(map[string]any); ok {
				name, _ := kv["section_name"].(string)
				encoded, _ := kv["key_encode"].(string)
				if name != "" && encoded != "" {
					pwd := decryptWiFiPassword(encoded, sessionKeyHex)
					if pwd != "" {
						out[name] = base64.StdEncoding.EncodeToString([]byte(pwd))
					}
				}
			}
		}
	}

	// 降级: iface_report（如果 wlan_get_key 失败）
	if len(out) == 0 {
		ifaceResp := httpPostUbus(5, cookieJar, session, "zwrt_wlan.iface_report", nil)
		if ifaceResp != nil {
			var ifaceResult []json.RawMessage
			if err := json.Unmarshal(ifaceResp, &ifaceResult); err == nil && len(ifaceResult) >= 2 {
				var ifaceData map[string]any
				if err := json.Unmarshal(ifaceResult[1], &ifaceData); err == nil {
					if arr, ok := ifaceData["ifaces"].([]any); ok {
						for _, item := range arr {
							if kv, ok := item.(map[string]any); ok {
								name, _ := kv["section_name"].(string)
								encoded, _ := kv["key_encode"].(string)
								if name != "" && encoded != "" {
									pwd := decryptWiFiPassword(encoded, sessionKeyHex)
									if pwd != "" {
										out[name] = base64.StdEncoding.EncodeToString([]byte(pwd))
									}
								}
							}
						}
					}
				}
			}
		}
	}

	log.Debug("http wifi passwords", "count", len(out))
	return out
}

// setWiFiViaHTTP 通过 HTTP ubus RPC 设置 WiFi AP 配置。
// 流程与 HAR 抓包一致：login → RSA+AES 会话 → AES 加密密码 → zwrt_wlan.set
func (c *Collector) setWiFiViaHTTP(apData map[string]any) error {
	cookieJar := "/tmp/ufi_wifi_set_cookie"
	defer shell.RunCombined(context.Background(), 2*time.Second, "rm", "-f", cookieJar)

	var session string

	if hash := c.GetLoginHash(); hash != "" {
		loginResp := httpPostUbus(1, cookieJar, "", "zwrt_web.web_login", []any{map[string]string{
			"password": hash,
		}})
		if loginResp != nil {
			var result []json.RawMessage
			if err := json.Unmarshal(loginResp, &result); err == nil && len(result) >= 2 {
				var data map[string]any
				if err := json.Unmarshal(result[1], &data); err == nil {
					if rc, ok := data["result"].(float64); ok && rc == 0 {
						if s, ok := data["ubus_rpc_session"].(string); ok && s != "" {
							session = s
						}
					}
				}
			}
		}
	}

	if session == "" {
		loginResp := httpPostUbus(1, cookieJar, "", "session.login", []any{map[string]string{
			"username": "root", "password": "",
		}})
		if loginResp != nil {
			var result []json.RawMessage
			if err := json.Unmarshal(loginResp, &result); err == nil && len(result) >= 2 {
				var data map[string]any
				if err := json.Unmarshal(result[1], &data); err == nil {
					session, _ = data["ubus_rpc_session"].(string)
				}
			}
		}
		if session == "" {
			return fmt.Errorf("http: no session for wifi set")
		}
	}

	crtResp := httpPostUbus(2, cookieJar, session, "zwrt_web.web_crt_get", nil)
	if crtResp == nil {
		return fmt.Errorf("http web_crt_get: no response")
	}
	var crtResult []json.RawMessage
	if err := json.Unmarshal(crtResp, &crtResult); err != nil || len(crtResult) < 2 {
		return fmt.Errorf("http web_crt_get: parse failed")
	}
	var crtData map[string]any
	if err := json.Unmarshal(crtResult[1], &crtData); err != nil {
		return fmt.Errorf("http web_crt_get: data parse failed")
	}
	crtPEM, _ := crtData["result"].(string)
	if crtPEM == "" {
		return fmt.Errorf("http web_crt_get: empty PEM")
	}

	crtPEM = normalizePEM(crtPEM)
	block, _ := pem.Decode([]byte(crtPEM))
	if block == nil {
		return fmt.Errorf("http web_crt_get: PEM decode failed")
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
		return fmt.Errorf("http web_crt_get: no RSA key")
	}

	sessionKeyBytes := make([]byte, 32)
	rand.Read(sessionKeyBytes)
	sessionKeyHex := hex.EncodeToString(sessionKeyBytes)

	encrypted, err := rsa.EncryptPKCS1v15(rand.Reader, pubKey, []byte(sessionKeyHex))
	if err != nil {
		return fmt.Errorf("http RSA encrypt failed: %w", err)
	}
	enstr := base64.StdEncoding.EncodeToString(encrypted)

	enstrResp := httpPostUbus(3, cookieJar, session, "zwrt_web.web_http_enstr_set", []any{map[string]string{"web_enstr": enstr}})
	if enstrResp == nil {
		return fmt.Errorf("http web_http_enstr_set: no response")
	}

	if keyVal, ok := apData["key"].(string); ok && keyVal != "" {
		decryptedPwd := keyVal
		if dec, err := base64.StdEncoding.DecodeString(keyVal); err == nil {
			decryptedPwd = string(dec)
		}
		encryptedPwd := encryptWiFiPassword(decryptedPwd, sessionKeyHex)
		if encryptedPwd != "" {
			apData["key"] = encryptedPwd
		}
	}

	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      114,
		"method":  "call",
		"params":  []any{session, "zwrt_wlan", "set", apData},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := shell.RunWithStdin(ctx, 15*time.Second, body, "curl",
		"-s", "-k",
		"-b", cookieJar, "-c", cookieJar,
		"-X", "POST",
		"-H", "Content-Type: application/json",
		"-d", "@-",
		"http://127.0.0.1/ubus/",
	)
	if err != nil {
		return fmt.Errorf("http zwrt_wlan.set request failed: %w", err)
	}

	var rpcResp []json.RawMessage
	if err := json.Unmarshal(out, &rpcResp); err != nil {
		return fmt.Errorf("http zwrt_wlan.set: parse response failed: %w", err)
	}
	if len(rpcResp) >= 1 {
		var resp struct {
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(rpcResp[0], &resp); err == nil {
			var arr []json.RawMessage
			if err := json.Unmarshal(resp.Result, &arr); err == nil && len(arr) >= 1 {
				var rc float64
				if err := json.Unmarshal(arr[0], &rc); err == nil && rc != 0 {
					return fmt.Errorf("zwrt_wlan.set: ubus error code %v", rc)
				}
			}
		}
	}

	log.Debug("http zwrt_wlan.set ok")
	return nil
}

// httpPostUbus 通过 HTTP 向本地 ubus 发送 JSON-RPC 请求。
// session 为 ubus session token，放在 params 最前面；为空时不放。
// method 格式: "service.method" 或纯 method 名。
func httpPostUbus(id int, cookieFile string, session string, method string, params []any) []byte {
	parts := strings.SplitN(method, ".", 2)
	service := ""
	m := method
	if len(parts) == 2 {
		service = parts[0]
		m = parts[1]
	}

	var paramJSON []any
	if session != "" {
		paramJSON = append(paramJSON, session)
	}
	if service != "" {
		paramJSON = append(paramJSON, service, m)
	}
	paramJSON = append(paramJSON, params...)

	rpc := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "call",
		"params":  paramJSON,
	}
	body, _ := json.Marshal(rpc)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out, err := shell.RunWithStdin(ctx, 10*time.Second, body, "curl",
		"-s", "-k",
		"-b", cookieFile, "-c", cookieFile,
		"-X", "POST",
		"-H", "Content-Type: application/json",
		"-d", "@-",
		"http://127.0.0.1/ubus/",
	)
	if err != nil {
		log.Warn("http ubus call failed", "method", method, "err", err)
		return nil
	}
	return out
}
