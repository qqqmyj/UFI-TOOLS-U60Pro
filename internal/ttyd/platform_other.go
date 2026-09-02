//go:build !linux

// 非 Linux 平台只为本地开发/单元测试编译通过; 真正运行 ttyd 仍只支持 linux/arm64.
// 这里的 fallback 不去 setsid, 也不发进程组信号 —— 本机跑只是为了编译.

package ttyd

import (
	"os"
	"os/exec"
)

func applyDetach(cmd *exec.Cmd) { _ = cmd }

func terminateGroup(pid int) {
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = p.Kill()
}

func killGroup(pid int) {
	terminateGroup(pid)
}

// processAlive: 非 Linux 平台不细究, 一律返回 true 让上层走 Kill 路径.
// 反正 U60Pro 实际只跑 linux/arm64.
func processAlive(pid int) bool { return true }
