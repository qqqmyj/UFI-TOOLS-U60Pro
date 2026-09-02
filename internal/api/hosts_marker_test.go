package api

import (
	"strings"
	"testing"
)

func TestHostsMarkerBothOldNew(t *testing.T) {
	const oldStart = "# --- ZTE 系统更新 / 遥测 屏蔽 (按需删改) ---"
	body := "127.0.0.1  ctm.zte.com.cn\n"
	for name, start := range map[string]string{"new": "# --- ZTE 系统更新 / 遥测 屏蔽 ---", "old": oldStart} {
		hosts := "127.0.0.1 localhost\n\n" + start + "\n" + body + zteMarkEnd + "\n"
		if !hostsHasZte(hosts) {
			t.Fatalf("%s: hostsHasZte should detect the block", name)
		}
		stripped := hostsStripZte(hosts)
		if hostsHasZte(stripped) {
			t.Fatalf("%s: block should be removed after strip, got:\n%s", name, stripped)
		}
		if !strings.Contains(stripped, "127.0.0.1 localhost") {
			t.Fatalf("%s: strip must keep non-ZTE lines", name)
		}
		if strings.Contains(stripped, "ctm.zte.com.cn") {
			t.Fatalf("%s: strip must remove block body", name)
		}
	}
	// 无块时检测为 false
	if hostsHasZte("127.0.0.1 localhost\n") {
		t.Fatal("plain hosts should not be detected as having ZTE block")
	}
}
