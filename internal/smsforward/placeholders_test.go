package smsforward

import (
	"strings"
	"testing"
	"time"
)

func TestApplyStatusPlaceholders_SMSAndDevice(t *testing.T) {
	dev := map[string]string{
		"daily_flow":         "1.2GB",
		"monthly_flow_count": "10GB",
		"monthly_flow_sum":   "12GB",
		"cpu_temp":           "40.0°C",
		"cpu_usage":          "5.0%",
		"mem_usage":          "50.0%",
		"app_ver":            "0.2.8",
		"battery_level":      "80%",
		"battery_current":    "-9mA",
		"battery_voltage":    "4.15V",
		"model":              "U60Pro",
		"nickname":           "desk",
		"boot_time":          "1小时",
	}
	tmpl := "B={{sms-body}} F={{sms-from}} T={{sms-time}} D={{daily-flow}} M={{monthly-flow-sum}} V={{app-ver}}"
	out := ApplyStatusPlaceholders(tmpl, Message{
		From: "10086",
		Body: "hello",
		Time: time.Date(2026, 7, 19, 12, 0, 0, 0, time.UTC),
	}, dev)
	if !strings.Contains(out, "B=hello") || !strings.Contains(out, "F=10086") {
		t.Fatalf("sms placeholders: %s", out)
	}
	if !strings.Contains(out, "D=1.2GB") || !strings.Contains(out, "M=12GB") || !strings.Contains(out, "V=0.2.8") {
		t.Fatalf("device placeholders: %s", out)
	}
	if strings.Contains(out, "{{") {
		t.Fatalf("leftover placeholders: %s", out)
	}
}

func TestBuildDeviceInfoText_FooterIsU60Pro(t *testing.T) {
	text := BuildDeviceInfoText(map[string]string{
		"model":   "U60Pro",
		"app_ver": "0.2.8",
	})
	if !strings.Contains(text, "Powered by UFI-TOOLS-U60Pro") {
		t.Fatalf("footer missing U60Pro brand: %s", text)
	}
	if strings.Contains(text, "Powered by UFI-TOOLS\n") || strings.HasSuffix(strings.TrimSpace(text), "Powered by UFI-TOOLS") {
		t.Fatalf("must not use bare UFI-TOOLS footer: %s", text)
	}
	if !strings.Contains(text, "月用量(高级后台统计)") {
		t.Fatalf("expected original-style labels: %s", text)
	}
}
