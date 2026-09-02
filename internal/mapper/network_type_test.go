package mapper

import "testing"

// normalizeNetworkType 必须把各种 5G-A(5.5G) 写法都识别成 "5GA", 而不是漏判成普通 "5G"。
// 这是回归护栏: "5G-A"/"5G_A" 这类带分隔符的值因为不含连续子串 "5GA", 曾被显示成 "5G"。
func TestNormalizeNetworkType(t *testing.T) {
	cases := map[string]string{
		// 5G-A 各种写法
		"5GA":         "5GA",
		"5G-A":        "5GA",
		"5G_A":        "5GA",
		"5G A":        "5GA",
		"NR_5GA":      "5GA",
		"NR5GA":       "5GA",
		"5.5G":        "5GA",
		"5G Advanced": "5GA",
		// 普通 SA / NSA 不能被误判成 5GA
		"SA":     "5G SA",
		"NR_SA":  "5G SA",
		"NSA":    "5G NSA",
		"NR_NSA": "5G NSA",
		// 其它制式
		"NR":         "5G",
		"LTE":        "4G",
		"TDD-LTE":    "4G",
		"WCDMA":      "3G",
		"GSM":        "2G",
		// 无服务 / 空 → 空串(调用方回退数字代码)
		"":           "",
		"0":          "",
		"NO_SERVICE": "",
	}
	for in, want := range cases {
		if got := normalizeNetworkType(in); got != want {
			t.Errorf("normalizeNetworkType(%q) = %q, want %q", in, got, want)
		}
	}
}
