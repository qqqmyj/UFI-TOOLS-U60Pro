package util

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
)

// DeterministicUUID 由 seed 确定性派生一个 RFC4122 v5(名字型)风格的 UUID。
// 同一 seed 永远得到同一 UUID, 适合从稳定硬件标识(modem_msn/IMEI/序列号)派生设备身份:
// 设备恢复出厂/刷机/清数据后, 只要硬件不变, UUID 就不变。
func DeterministicUUID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x50 // version 5 (name-based)
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10xxxxxx (RFC4122)
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// NewUUID 生成 RFC 4122 v4 兼容的 UUID 字符串（小写带连字符）。
// 失败时回退到 RandomHex(32) 拼接形式，保证不返回空。
func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return RandomHex(8) + "-" + RandomHex(4) + "-4" + RandomHex(3) +
			"-8" + RandomHex(3) + "-" + RandomHex(12)
	}
	// version 4
	b[6] = (b[6] & 0x0f) | 0x40
	// variant 10xxxxxx
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
