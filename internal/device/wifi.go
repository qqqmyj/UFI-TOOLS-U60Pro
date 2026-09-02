// wifi.go — 通过 `iw <iface> station dump` 枚举已关联的 WiFi 客户端。
//
// U60Pro 默认接口命名(参考 zte-agent wifi.rs):
//   - wlan0:2.4G 主 AP
//   - wlan2:5G 主 AP
//   - wlan1:某些固件版本上是 5G 别名,作为兜底
//
// 这里聚合三个候选接口的结果,任意一个失败/缺失都跳过,不影响其他接口。
package device

import (
	"context"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/shell"
)

// wifiIfaces 是 iw 枚举时的候选接口名,与 zte-agent 同步。
var wifiIfaces = []string{"wlan0", "wlan1", "wlan2"}

// WiFiStationMACs 列出所有 WiFi 客户端的 MAC(小写,无去重重复无害)。
//
// `iw <iface> station dump` 输出形如:
//
//	Station aa:bb:cc:dd:ee:ff (on wlan0)
//	  inactive time: 100 ms
//	  ...
//
// 取 "Station " 后第一个字段即 MAC。
func WiFiStationMACs(ctx context.Context) []string {
	if !shell.IsLinuxHost() {
		return nil
	}
	out := []string{}
	seen := make(map[string]struct{})
	for _, iface := range wifiIfaces {
		buf, err := shell.Run(ctx, 2*time.Second, "iw", iface, "station", "dump")
		if err != nil || len(buf) == 0 {
			continue
		}
		for _, line := range strings.Split(string(buf), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "Station ") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			mac := strings.ToLower(fields[1])
			if _, dup := seen[mac]; dup {
				continue
			}
			seen[mac] = struct{}{}
			out = append(out, mac)
		}
	}
	return out
}
