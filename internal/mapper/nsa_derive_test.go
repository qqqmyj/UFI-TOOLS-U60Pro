package mapper

import "testing"

func TestNormalizeNSAVariants(t *testing.T) {
	cases := map[string]string{
		"NR_NSA":   "5G NSA",
		"NR5G_NSA": "5G NSA", // 旧代码会误判成 "5G"
		"ENDC":     "5G NSA",
		"NR_SA":    "5G SA",
		"NR5G_SA":  "5G SA",
		"NR":       "5G",
		"LTE":      "4G",
		"NR_5GA":   "5GA",
	}
	for in, want := range cases {
		if got := normalizeNetworkType(in); got != want {
			t.Errorf("normalizeNetworkType(%q)=%q want %q", in, got, want)
		}
	}
}

func TestDeriveNSAInferFromAnchor(t *testing.T) {
	// 裸 "NR" + LTE 锚点(lteca) => 推断 5G NSA, 且保留 lte_rssi
	m := map[string]any{"network_type": "NR", "lteca": "443,1,0,300,20;", "lte_rssi": "-54", "Z5g_rsrp": "-80"}
	deriveNetworkType(m)
	if m["network_type"] != "5G NSA" {
		t.Fatalf("NSA infer: got %v want 5G NSA", m["network_type"])
	}
	if m["lte_rssi"] != "-54" {
		t.Fatalf("NSA should keep lte_rssi, got %v", m["lte_rssi"])
	}
	// 裸 "NR" 无任何 LTE 锚点(仅 5G) => 5G SA, 清 LTE 残留(如陈旧的 Lte_pci)
	m2 := map[string]any{"network_type": "NR", "Lte_pci": "123", "Z5g_rsrp": "-80"}
	deriveNetworkType(m2)
	if m2["network_type"] != "5G SA" {
		t.Fatalf("SA infer: got %v want 5G SA", m2["network_type"])
	}
	if _, ok := m2["Lte_pci"]; ok {
		t.Fatalf("SA should clear stale Lte_pci")
	}
}

func TestMapNSAKeepsAnchorEndToEnd(t *testing.T) {
	status := map[string]any{
		"network_type": "NR", "network_provider_fullname": "中国移动",
		"lteca": "443,1,0,300,20;", "lte_rssi": float64(-54), "lte_rsrp": float64(-90), "Z5g_rsrp": float64(-80),
		"wan_active_band": "LTE BAND 1",
	}
	out := MapToGoformFormat(status)
	if out["network_type"] != "5G NSA" {
		t.Fatalf("end2end network_type=%v want 5G NSA", out["network_type"])
	}
	if !hasNonZeroSignal(out["lte_rssi"]) {
		t.Fatalf("end2end NSA should keep lte_rssi, got %v", out["lte_rssi"])
	}
}
