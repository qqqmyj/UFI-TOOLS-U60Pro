// Package shell 是项目中所有外部命令调用的统一入口。
//
// 设计目标：
//   - 全部走 context 超时（避免某个 ubus/uci 卡死拖垮 handler）；
//   - 失败时返回的 error 已包含 stdout/stderr 摘要；
//   - 不主动 panic、不写日志（由调用方决定如何记录）。
//
// 不在本包做的事：路径净化、参数白名单。调用方必须保证传入参数不被外部用户控制
// （或者已经做过严格的字符过滤）。
package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"time"
)

// ErrNotLinux 表示当前不在 Linux 上运行，部分设备命令不可用。
// 调用方可以判断这个错误并返回结构化的"service unavailable"，
// 而不是把它当成致命错误冒泡上去。
var ErrNotLinux = errors.New("shell: target command only available on linux")

// IsLinuxHost 报告进程是否在 Linux 上运行。开发期常用于跳过 ubus/uci。
func IsLinuxHost() bool { return runtime.GOOS == "linux" }

// Run 在指定超时内执行命令，返回 stdout（trim 后）与可能的 error。
//
// 注意：stderr 仅在出错时被并入 error 中，正常路径下不会污染 stdout。
func Run(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("%s timeout after %s", name, timeout)
		}
		return nil, fmt.Errorf("%s: %w (stderr=%q)", name, err, bytes.TrimSpace(stderr.Bytes()))
	}
	return bytes.TrimSpace(stdout.Bytes()), nil
}

// RunCombined 在指定超时内执行命令，把 stdout+stderr 合并返回。
// 用于像 ubus 这种正确性也会输出到 stderr 的命令。
func RunCombined(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			return out, fmt.Errorf("%s timeout after %s", name, timeout)
		}
		return out, fmt.Errorf("%s: %w (output=%q)", name, err, bytes.TrimSpace(out))
	}
	return bytes.TrimSpace(out), nil
}

// RunWithStdin 执行命令并将 stdin 写入进程的标准输入，返回合并的 stdout+stderr。
func RunWithStdin(ctx context.Context, timeout time.Duration, stdin []byte, name string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(cctx, name, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			return out, fmt.Errorf("%s timeout after %s", name, timeout)
		}
		return out, fmt.Errorf("%s: %w (output=%q)", name, err, bytes.TrimSpace(out))
	}
	return bytes.TrimSpace(out), nil
}
