package api

import "testing"

func TestFriendlyModel(t *testing.T) {
	cases := map[string]string{
		"MU5250":   "U60Pro", // 已知代号 -> 友好名
		"mu5250":   "U60Pro", // 大小写不敏感
		" MU5250 ": "U60Pro", // 去空白
		"U60Pro":   "U60Pro", // 已是友好名, 原样
		"XYZ999":   "XYZ999", // 无映射 -> 原样返回
		"":         "",       // 空 -> 空
	}
	for in, want := range cases {
		if got := friendlyModel(in); got != want {
			t.Errorf("friendlyModel(%q)=%q want %q", in, got, want)
		}
	}
}
