// firmware.go — 探测 ZTE 私有固件版本号字符串。
//
// 背景:U60Pro 上"用户期望的版本号"形如 BD_CNMU5250V1.0.0B28(中兴 OEM 编号),
// 但它不在任何标准 OpenWrt 接口里:
//   - ubus `system board` 的 release.description 是 OpenWrt 自己的描述
//     "OpenWrt 23.05.4 r24012-d8dd03c46f";
//   - UCI `zwrt_tr069.DeviceInfo.SoftwareVersion` 在某些固件上被填成硬件简写
//     "MU5250_SWV01"(不是真实软件版本)。
//
// 实际带 ZTE OEM 编号的字符串只在文件层散落,本模块按优先级扫几个常见位置,
// 用正则抓 `BD_*` / `CN_ZTE_*` 模式的串作为权威固件号。扫不到返回空串,
// 调用方(mapper)继续走原有兜底链。
package device

import (
	"os"
	"regexp"
	"runtime"
	"strings"
)

// zteFwPattern 匹配 ZTE 私有固件号:
//   - 前缀 BD_ 或 CN_ZTE_ 或裸 CN
//   - 后接 字母数字混合的型号串 + V<x.y.z> + B<数字>
//
// 例子:BD_CNMU5250V1.0.0B28 / CN_ZTE_MU5250V1.0.0B27 / CNMU5250V1.0.0B28
var zteFwPattern = regexp.MustCompile(`(?:BD_|CN_ZTE_)?CN[A-Z0-9_]*V\d+(?:\.\d+)+B\d+`)

// firmwareCandidates 是按优先级排列的扫描位置。
// /etc/banner 在 ZTE 固件上通常被改写,含设备 OEM 串,故首选。
var firmwareCandidates = []string{
	"/etc/banner",
	"/etc/openwrt_version",
	"/etc/openwrt_release",
	"/usr/lib/os-release",
	"/etc/os-release",
}

// FirmwareVersion 扫描多个常见位置,返回第一个匹配 ZTE 私有版本模式的字符串。
// 找不到或非 Linux 平台返回空串,调用方应继续走自己的兜底逻辑。
func FirmwareVersion() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	for _, p := range firmwareCandidates {
		buf, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if m := zteFwPattern.FindString(string(buf)); m != "" {
			return strings.TrimSpace(m)
		}
	}
	return ""
}
