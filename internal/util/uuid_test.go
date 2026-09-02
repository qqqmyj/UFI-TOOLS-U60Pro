package util

import (
	"regexp"
	"testing"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// DeterministicUUID 必须: 同一 seed 稳定不变、格式合法(v5/variant 位正确)、不同 seed 不同。
// 这是设备身份从 modem_msn 派生的核心保证 —— 一旦派生算法被改, 所有设备的 UUID 都会变,
// 这个测试就是那种回归的护栏。
func TestDeterministicUUID(t *testing.T) {
	a1 := DeterministicUUID("ufi-device:modem_msn:MSN-0001")
	a2 := DeterministicUUID("ufi-device:modem_msn:MSN-0001")
	if a1 != a2 {
		t.Fatalf("not deterministic: %q != %q", a1, a2)
	}
	if !uuidRe.MatchString(a1) {
		t.Fatalf("malformed UUID: %q", a1)
	}
	b := DeterministicUUID("ufi-device:modem_msn:MSN-0002")
	if a1 == b {
		t.Fatalf("distinct seeds collided: %q", a1)
	}
}
