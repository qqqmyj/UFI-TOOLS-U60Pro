package device

import (
	"os"
	"strings"
)

// USBDebugSysfsPath 是 USB 调试(ZTE "flash protect")开关的 sysfs 节点。
// 0=关闭 1=开启。B28 起 ubus zwrt_bsp.usb 已不可用, 所有固件统一直接读写此节点。
const USBDebugSysfsPath = "/sys/class/android_usb/android0/usb_op"

// SetUSBDebug 写 sysfs 开关: enable=true 写 "1"(开启), false 写 "0"(关闭)。
// sysfs 节点已存在, perm 被忽略; 写单字节即可触发内核处理。
func SetUSBDebug(enable bool) error {
	val := "0"
	if enable {
		val = "1"
	}
	return os.WriteFile(USBDebugSysfsPath, []byte(val), 0)
}

// ReadUSBDebug 读当前状态: "0"=关闭 "1"=开启 ""=其他值或读取失败(不确定)。
func ReadUSBDebug() string {
	raw, err := os.ReadFile(USBDebugSysfsPath)
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(raw))
	if v == "0" || v == "1" {
		return v
	}
	return ""
}
