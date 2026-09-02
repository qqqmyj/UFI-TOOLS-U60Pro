//go:build linux

package ttyd

import (
	"os/exec"
	"syscall"
)

// applyDetach 让子进程独立成 session, 配合 terminateGroup/killGroup 干净收尾.
func applyDetach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// terminateGroup 对子进程所在进程组发 SIGTERM.
func terminateGroup(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
}

// killGroup 对子进程所在进程组发 SIGKILL.
func killGroup(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

// processAlive 用 kill(pid, 0) 探活, 不影响目标进程.
// 仅在 Linux 实现, 其它平台保守返回 true 让上层走 os.Process.Kill 路径.
func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
