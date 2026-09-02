package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/device"
	"github.com/local/ufi-tools-u60pro/internal/log"
)

// ADBHandler 负责 USB 调试(ZTE "flash protect")开关。
//
// 历史上低版本固件走 ubus zwrt_bsp.usb, 但 B28 起该 ubus 已不可用。现统一改为直接读写
// sysfs 节点 /sys/class/android_usb/android0/usb_op (0=关闭 1=开启), 所有固件版本共用同一套
// 接口(见 device.SetUSBDebug/ReadUSBDebug), 前端不再按版本分流, 也不经过 run_shell。
type ADBHandler struct{}

// readUsbOpState 读取当前状态: "0"=关闭 "1"=开启 ""=其他值或读取失败(不确定)。
func readUsbOpState() string { return device.ReadUSBDebug() }

// writeUsbOp 写入开关: enable=true 写 1(开启), false 写 0(关闭)。
func writeUsbOp(enable bool) error { return device.SetUSBDebug(enable) }

// rcLocalPath 是开机自启脚本; adbAutostartLine 是写进去的 ADB 开机开启指令。
const rcLocalPath = "/etc/rc.local"
const adbAutostartLine = "echo 1 > " + device.USBDebugSysfsPath

// setADBAutostart 维护 /etc/rc.local 里的 ADB 开机自启行:
// enable=true 确保在最后一个 "exit 0" 之前存在该行; false 则移除。
// 先无条件删掉已存在的同一行(避免重复), 再按需插入。
func setADBAutostart(enable bool) error {
	data, err := os.ReadFile(rcLocalPath)
	if err != nil {
		return err
	}
	return os.WriteFile(rcLocalPath, rcLocalWithADB(data, enable), 0755)
}

// rcLocalWithADB 是纯函数: 返回把 ADB 自启行按 enable 维护后的 rc.local 内容。
// 无条件先去掉已存在的同一行(避免重复), enable 时再插到最后一个 "exit 0" 之前
// (没有 exit 0 则追加末尾)。
func rcLocalWithADB(data []byte, enable bool) []byte {
	lines := strings.Split(string(data), "\n")
	kept := make([]string, 0, len(lines)+1)
	for _, ln := range lines {
		if strings.TrimSpace(ln) == adbAutostartLine {
			continue
		}
		kept = append(kept, ln)
	}
	if enable {
		idx := -1
		for i, ln := range kept {
			if strings.TrimSpace(ln) == "exit 0" {
				idx = i
			}
		}
		if idx < 0 {
			// 没有 exit 0: 插到结尾。若末尾是空行(源文件结尾换行), 插在其之前保持整洁。
			idx = len(kept)
			if idx > 0 && kept[idx-1] == "" {
				idx--
			}
		}
		out := make([]string, 0, len(kept)+1)
		out = append(out, kept[:idx]...)
		out = append(out, adbAutostartLine)
		out = append(out, kept[idx:]...)
		kept = out
	}
	return []byte(strings.Join(kept, "\n"))
}

// handleGetADBStatus: GET /api/adb/status
// 响应 {"success":bool,"state":"0"|"1"|""}; state 为 "" 表示读到其他数值或读取失败(前端忽略)。
func (h *ADBHandler) handleGetADBStatus(w http.ResponseWriter, r *http.Request) {
	state := readUsbOpState()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": state != "",
		"state":   state,
	})
}

// handleADBAlive: GET /api/adb_alive (前端当前未使用, 保留兼容)
// alive=true 表示 USB 调试已开启(usb_op==1)。
func (h *ADBHandler) handleADBAlive(w http.ResponseWriter, r *http.Request) {
	state := readUsbOpState()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": state != "",
		"alive":   state == "1",
		"state":   state,
	})
}

// handleSetADBMode: POST /api/adb/mode  body {"mode":"debug"|"user"} 或 {"enable":bool}
// mode=="debug"(或 enable=true) → 开启写 1; 其余 → 关闭写 0。
func (h *ADBHandler) handleSetADBMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode   string `json:"mode"`
		Enable *bool  `json:"enable"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   "invalid request body",
		})
		return
	}
	// 默认(空 mode) 视为开启, 与旧 ubus 版本语义一致; {enable} 优先。
	enable := req.Mode == "" || req.Mode == "debug"
	if req.Enable != nil {
		enable = *req.Enable
	}
	if err := writeUsbOp(enable); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   err.Error(),
		})
		return
	}
	// 同步开机自启: 开启时把 "echo 1 > usb_op" 写进 /etc/rc.local(exit 0 前),
	// 关闭时移除, 使 USB 调试状态在重启后保持。best-effort, 失败不影响本次开关。
	autostart := true
	if err := setADBAutostart(enable); err != nil {
		autostart = false
		log.Warn("adb autostart rc.local update failed", "enable", enable, "err", err)
	}
	state := "0"
	if enable {
		state = "1"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":   true,
		"state":     state,
		"autostart": autostart,
	})
}
