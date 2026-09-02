package device

import "testing"

func TestNormalizeWWANStatusPrefersActualLinkOverEnableFlag(t *testing.T) {
	status := normalizeWWANStatus(map[string]any{
		"enable":         float64(0),
		"connect_status": "ipv4_ipv6_connected",
		"roam_enable":    float64(1),
	})

	if got := status["cellular_data_switch"]; got != "on" {
		t.Fatalf("cellular_data_switch = %v, want on", got)
	}
	if got := status["cellular_connect_status"]; got != "ipv4_ipv6_connected" {
		t.Fatalf("cellular_connect_status = %v, want raw connected state", got)
	}
	if got := status["ppp_status"]; got != "ipv4_ipv6_connected" {
		t.Fatalf("ppp_status = %v, want actual connected state", got)
	}
	if got := status["roam_setting_option"]; got != "on" {
		t.Fatalf("roam_setting_option = %v, want on", got)
	}
}

func TestNormalizeWWANStatusReportsDisconnectedDespiteEnableFlag(t *testing.T) {
	status := normalizeWWANStatus(map[string]any{
		"enable":         "1",
		"connect_status": "ipv4_ipv6_disconnected",
	})

	if got := status["cellular_data_switch"]; got != "off" {
		t.Fatalf("cellular_data_switch = %v, want off", got)
	}
	if got := status["ppp_status"]; got != "ipv4_ipv6_disconnected" {
		t.Fatalf("ppp_status = %v, want raw disconnected link state", got)
	}
}

func TestNormalizeWWANStatusFallsBackToEnableWithoutLinkState(t *testing.T) {
	status := normalizeWWANStatus(map[string]any{"enable": "1"})
	if got := status["cellular_data_switch"]; got != "on" {
		t.Fatalf("cellular_data_switch = %v, want enable fallback on", got)
	}
}

func TestParseWWANEnabled(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  bool
		known bool
	}{
		{name: "numeric on", value: 1, want: true, known: true},
		{name: "numeric off", value: float64(0), want: false, known: true},
		{name: "string on", value: " ON ", want: true, known: true},
		{name: "boolean off", value: false, want: false, known: true},
		{name: "missing", value: nil, want: false, known: false},
		{name: "unknown", value: "auto", want: false, known: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, known := parseWWANEnabled(test.value)
			if got != test.want || known != test.known {
				t.Fatalf("parseWWANEnabled(%v) = (%v, %v), want (%v, %v)", test.value, got, known, test.want, test.known)
			}
		})
	}
}
