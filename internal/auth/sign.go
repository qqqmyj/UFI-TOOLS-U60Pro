// Package auth 实现 UFI-TOOLS 兼容的请求签名与口令校验中间件。
//
// 与 [UFI-TOOLS 前端 requests.js] 的签名算法完全一致：
//
//	rawData    = "minikano" + UPPER(method) + URL_PATH_NO_QUERY + kano-t
//	hmac16     = HMAC_MD5(rawData, secret)
//	part1      = hmac16[0:8]
//	part2      = hmac16[8:16]
//	sha1       = SHA256(part1)
//	sha2       = SHA256(part2)
//	kano-sign  = SHA256_hex_lower(sha1 || sha2)
//
// 注意 method 必须大写、URL_PATH 不含 query、kano-t 是字符串形式的毫秒时间戳。
//
// [UFI-TOOLS 前端 requests.js]: ../../UFI-TOOLS-http-server-version/app/frontEnd/public/script/requests.js
package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/util"
)

// Sign 计算并返回大写 method、原始 path、毫秒时间戳字符串对应的签名 hex（小写）。
//
// secret 通常来自 config.SignSecret；path 必须是不含 query 的纯路径。
func Sign(secret, method, path, kanoT string) string {
	raw := "minikano" + strings.ToUpper(method) + path + kanoT
	mac := util.HMACMD5([]byte(secret), []byte(raw))

	if len(mac) != 16 {
		// HMAC-MD5 输出固定 16 字节；这里只是防御性处理。
		return ""
	}
	part1, part2 := mac[:8], mac[8:]

	s1 := sha256.Sum256(part1)
	s2 := sha256.Sum256(part2)

	combined := make([]byte, 0, len(s1)+len(s2))
	combined = append(combined, s1[:]...)
	combined = append(combined, s2[:]...)
	final := sha256.Sum256(combined)

	return hex.EncodeToString(final[:])
}

// VerifySign 用常时间比较检查给定签名是否匹配。
// 输入的 candidate 大小写无关，内部转小写后逐字节比较。
func VerifySign(secret, method, path, kanoT, candidate string) bool {
	expected := Sign(secret, method, path, kanoT)
	got := strings.ToLower(strings.TrimSpace(candidate))
	if len(expected) != len(got) {
		return false
	}
	// constant-time compare
	var diff byte
	for i := 0; i < len(expected); i++ {
		diff |= expected[i] ^ got[i]
	}
	return diff == 0
}
