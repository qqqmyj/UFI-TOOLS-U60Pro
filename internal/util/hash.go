// Package util 是项目中跨模块复用的纯函数工具集合。
//
// 当前包含：
//   - hash.go：SHA256 / HMAC-MD5 / hex 编解码；
//   - uuid.go：UUID v4 生成；
//   - random.go：安全随机 hex 字符串。
package util

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"hash"
)

// SHA256Hex 返回输入字节串的 sha256 hex（小写）。
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SHA256HexString 是 SHA256Hex 的字符串便利版本。
func SHA256HexString(s string) string {
	return SHA256Hex([]byte(s))
}

// HMACMD5 返回 HMAC-MD5 的 16 字节摘要。
func HMACMD5(key, data []byte) []byte {
	h := hmac.New(md5.New, key)
	h.Write(data)
	return h.Sum(nil)
}

// HexEncode 是 hex.EncodeToString 的别名，方便调用。
func HexEncode(b []byte) string { return hex.EncodeToString(b) }

// HexDecode 是 hex.DecodeString 的别名。
func HexDecode(s string) ([]byte, error) { return hex.DecodeString(s) }

// 编译期断言：sha256/md5 hash 接口齐全。
var _ hash.Hash = sha256.New()
var _ hash.Hash = md5.New()

// RandomHex 生成 length 个 hex 字符的安全随机字符串。length 为奇数时会向下取偶后再截。
// 当底层 rand 失败时返回长度同样为 length 的零字符串（避免上层 panic）。
func RandomHex(length int) string {
	if length <= 0 {
		return ""
	}
	bytesNeeded := (length + 1) / 2
	buf := make([]byte, bytesNeeded)
	if _, err := rand.Read(buf); err != nil {
		zero := make([]byte, length)
		for i := range zero {
			zero[i] = '0'
		}
		return string(zero)
	}
	s := hex.EncodeToString(buf)
	if len(s) > length {
		s = s[:length]
	}
	return s
}
