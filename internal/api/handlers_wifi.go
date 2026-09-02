package api

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/device"
	qrcode "github.com/skip2/go-qrcode"
)

func (h *Deps) handleWifiQRCode(w http.ResponseWriter, r *http.Request) {
	chip := 0
	if v := r.URL.Query().Get("chip"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			chip = n
		}
	}

	wifi := h.Collector.WiFiInfo()
	list, _ := wifi["ResponseList"].([]device.WiFiAccessPoint)
	if len(list) == 0 {
		writeError(w, "no wifi data")
		return
	}

	var ap device.WiFiAccessPoint
	for _, item := range list {
		if item.ChipIndex == chip {
			ap = item
			break
		}
	}
	if ap.SSID == "" {
		ap = list[0]
	}

	pwd := ""
	if ap.Password != "" {
		if dec, err := base64.StdEncoding.DecodeString(ap.Password); err == nil {
			pwd = string(dec)
		}
	}

	content := buildWifiQRContent(ap.SSID, pwd, ap.AuthMode, ap.ApBroadcastDisabled)
	png, err := qrcode.Encode(content, qrcode.Medium, 256)
	if err != nil {
		writeError(w, "qrcode gen failed")
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(png)
}

func buildWifiQRContent(ssid, password, auth, hidden string) string {
	t := "nopass"
	a := strings.ToUpper(strings.TrimSpace(auth))
	switch {
	case a == "" || a == "NONE" || a == "OPEN":
		t = "nopass"
	case strings.Contains(a, "WPA") || strings.Contains(a, "SAE") || strings.Contains(a, "PSK"):
		t = "WPA"
	case strings.Contains(a, "WEP"):
		t = "WEP"
	default:
		t = "WPA"
	}
	var b strings.Builder
	b.WriteString("WIFI:T:")
	b.WriteString(t)
	b.WriteString(";S:")
	b.WriteString(escapeWifiQR(ssid))
	if t != "nopass" {
		b.WriteString(";P:")
		b.WriteString(escapeWifiQR(password))
	}
	if hidden == "1" {
		b.WriteString(";H:true")
	}
	b.WriteString(";;")
	return b.String()
}

func escapeWifiQR(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, `:`, `\:`, `"`, `\"`)
	return r.Replace(s)
}
