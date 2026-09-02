// Package ota 承载固件下载/校验/原子替换/自重启的核心逻辑。
//
// 之前所有代码都嵌在 internal/api/handlers_ota.go 里。抽包是为了让
// 后台自动升级（internal/plugin）能直接复用同一份下载状态机和安装
// 流程，而不必走 HTTP 自调用。状态对象 state 是进程单例，
// HTTP 入口和后台自动升级共享同一份 → 天然互斥。
//
// 公开 API：
//
//	StartDownload(url, dst)       异步下载, 立即返回
//	WaitDownload(ctx)             阻塞等当前下载结束
//	GetStatus()                   查询进度
//	Install(src)                  校验/备份/原子替换，不含 exec
//	Restart()                     syscall.Exec 替换 process image
//	BinaryPath()                  目标可执行文件路径
package ota

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// MinUpgradeBytes 是 sanity 校验下限。小于这个尺寸的产物直接判失败,
// 避免下载到 HTML 错误页 / 部分文件就拿去覆盖二进制。
const MinUpgradeBytes = 1 * 1024 * 1024

// state 是进程内单例。HTTP 入口与后台自动升级共享同一份,
// 任意一方在跑下载时,另一方调用 StartDownload 会拿到 "another in progress" 错误.
type state struct {
	mu      sync.Mutex
	status  string // "idle" / "downloading" / "done" / "error"
	percent int
	errMsg  string
	dlPath  string // 下载产物路径

	// done 在每次下载结束时关闭, WaitDownload 用它等待.
	// 同一份 state 复用, 每次 StartDownload 会 make 一个新的.
	done chan struct{}
}

var singleton = &state{status: "idle"}

// Status 是 GetStatus 的返回结构.
type Status struct {
	Status  string // idle / downloading / done / error
	Percent int    // 0-100
	Error   string // 错误信息(仅 status=error 时填)
	DLPath  string // 下载产物完整路径(仅 status=done 时有意义)
}

// GetStatus 返回当前下载状态的快照.
func GetStatus() Status {
	singleton.mu.Lock()
	defer singleton.mu.Unlock()
	return Status{
		Status:  singleton.status,
		Percent: singleton.percent,
		Error:   singleton.errMsg,
		DLPath:  singleton.dlPath,
	}
}

// StartDownload 在后台 goroutine 启动下载, 立即返回.
// 若已有下载在跑, 返回 "another download in progress".
//
// 前端入口直接调它; 自动升级路径调 StartDownload + WaitDownload 串成同步语义.
func StartDownload(downloadURL, dst string) error {
	downloadURL = strings.TrimSpace(downloadURL)
	if !strings.HasPrefix(downloadURL, "http://") && !strings.HasPrefix(downloadURL, "https://") {
		return errors.New("url must start with http(s)://")
	}
	if dst == "" {
		return errors.New("dst path required")
	}

	singleton.mu.Lock()
	if singleton.status == "downloading" {
		singleton.mu.Unlock()
		return errors.New("another download in progress")
	}
	singleton.status = "downloading"
	singleton.percent = 0
	singleton.errMsg = ""
	singleton.dlPath = dst
	singleton.done = make(chan struct{})
	singleton.mu.Unlock()

	go runDownload(downloadURL, dst)
	return nil
}

// WaitDownload 阻塞到当前下载结束(成功 / 失败 / 没有进行中下载).
// 成功返回 nil, 失败返回错误信息, ctx 取消返回 ctx.Err().
//
// 没有进行中下载(状态非 downloading)直接立即返回, 按当前 status 决定:
//   - status=done   → nil
//   - status=error  → errors.New(errMsg)
//   - status=idle   → nil (没下过也没失败)
func WaitDownload(ctx context.Context) error {
	singleton.mu.Lock()
	st := singleton.status
	errMsg := singleton.errMsg
	done := singleton.done
	singleton.mu.Unlock()

	if st != "downloading" || done == nil {
		if st == "error" {
			return errors.New(errMsg)
		}
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
	}

	singleton.mu.Lock()
	defer singleton.mu.Unlock()
	if singleton.status == "error" {
		return errors.New(singleton.errMsg)
	}
	return nil
}

// runDownload 在后台完成 HTTP 下载;持续把进度写回 state.
//
// 实现:shell out 到 busybox curl。
// 为什么不用 net/http:U60Pro 上 Go client 跟云端前置的 Cloudflare/WAF 谈不拢
// (Go 的 TLS 指纹 + 默认 HTTP/2 SETTINGS frame 都会被识别为 bot),无论换 UA、
// 关 HTTP/2、补 Accept-* 都救不回来,最终拿到 "http 400: Bad Request"。
// 同一条 URL 用 busybox curl(原生 OpenSSL TLS 栈)就能下,设备的 install 脚本
// 本来就依赖 curl,所以直接复用。
func runDownload(downloadURL, dst string) {
	finish := func(status, errMsg string) {
		singleton.mu.Lock()
		singleton.status = status
		singleton.errMsg = errMsg
		ch := singleton.done
		singleton.done = nil
		singleton.mu.Unlock()
		if ch != nil {
			close(ch)
		}
	}

	// 删除旧文件
	_ = os.Remove(dst)
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)

	curlPath, err := exec.LookPath("curl")
	if err != nil {
		finish("error", "curl 不可用: "+err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, curlPath,
		"-fSL",                 // 失败即非零退出 / stderr 显示错误 / 跟 302 重定向
		"--connect-timeout", "30",
		"--max-time", "1800", // 30 分钟,跟 ctx 同步
		"--retry", "2", // 网络抖动重试 2 次
		"--retry-delay", "2",
		"-A", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		"-o", dst,
		downloadURL,
	)
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	cmd.Stdout = io.Discard

	if err := cmd.Start(); err != nil {
		finish("error", "curl start: "+err.Error())
		return
	}

	// 后台 goroutine 监视 dst 文件大小,粗算 percent 写回状态。
	// curl 没法直接拿 Content-Length(除非用 --write-out + 后处理),
	// 这里按 1MB/1% 累加封顶 99,等 curl 真正退出再设 100。
	progressDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-progressDone:
				return
			case <-ticker.C:
				fi, statErr := os.Stat(dst)
				if statErr != nil {
					continue
				}
				size := fi.Size()
				if size <= 0 {
					continue
				}
				pct := int(size / (1024 * 1024))
				if pct > 99 {
					pct = 99
				}
				singleton.mu.Lock()
				if pct > singleton.percent {
					singleton.percent = pct
				}
				singleton.mu.Unlock()
			}
		}
	}()

	waitErr := cmd.Wait()
	close(progressDone)

	if waitErr != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = waitErr.Error()
		}
		// 限长,避免一条几 KB 的 curl 错误把前端弹窗撑爆。
		if len(errMsg) > 512 {
			errMsg = errMsg[:512] + "..."
		}
		log.Warn("ota curl download failed", "url", downloadURL, "stderr", errMsg)
		finish("error", "curl: "+errMsg)
		return
	}

	fi, err := os.Stat(dst)
	if err != nil || fi.Size() == 0 {
		finish("error", "下载完成但产物为空")
		return
	}

	singleton.mu.Lock()
	singleton.percent = 100
	singleton.mu.Unlock()
	log.Info("ota curl download done", "bytes", fi.Size(), "dst", dst)
	finish("done", "")
}

// BinaryPath 返回要被替换的目标二进制路径。
//
// 优先使用 env UFI_TOOLS_BIN_PATH;
// 否则使用当前可执行文件的路径(支持就地升级).
func BinaryPath() string {
	if v := os.Getenv("UFI_TOOLS_BIN_PATH"); v != "" {
		return v
	}
	exePath, err := os.Executable()
	if err != nil {
		return "/usr/sbin/ufi-tools-u60pro"
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		return resolved
	}
	return exePath
}

// remountRootRW 尝试将根文件系统重新挂载为读写,
// 针对 OpenWrt 等使用 squashfs 的只读文件系统.
func remountRootRW() {
	cmd := exec.Command("mount", "-o", "remount,rw", "/")
	if err := cmd.Run(); err != nil {
		log.Warn("remount root rw failed (non-fatal)", "err", err)
	}
}

// Install 校验 src 是合法 ELF, 备份当前二进制, 原子替换为 src.
// 替换后再次校验, 失败自动回滚.
// 调用方拿到 nil 后, 需要自己调 Restart() 来 syscall.Exec 重启进程.
func Install(src string) error {
	st, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("upgrade.bin missing: %w", err)
	}
	if st.Size() < MinUpgradeBytes {
		return errors.New("upgrade.bin too small (corrupted?)")
	}
	target := BinaryPath()
	tmp := target + ".new"
	backup := target + ".bak"

	// 0. 尝试重新挂载根文件系统为读写
	remountRootRW()

	// 1. 先复制到临时文件
	if err := copyFile(src, tmp); err != nil {
		return fmt.Errorf("copy to temp: %w", err)
	}

	// 2. 先验证临时文件
	if err := verifyBinary(tmp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("verification failed: %w", err)
	}

	// 3. 验证通过,备份当前二进制
	if _, err := os.Stat(target); err == nil {
		_ = os.Remove(backup)
		if err := copyFile(target, backup); err != nil {
			log.Warn("backup failed, continuing anyway", "err", err)
		} else {
			log.Info("backup created", "path", backup)
		}
	}

	// 4. 原子替换
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename: %w", err)
	}

	// 5. 替换后再次验证
	if err := verifyBinary(target); err != nil {
		log.Warn("post-install verification failed, auto rolling back", "err", err)
		if rbErr := rollbackBinary(backup, target); rbErr != nil {
			return fmt.Errorf("install failed and rollback failed: %w, rollback: %v", err, rbErr)
		}
		return fmt.Errorf("install failed, auto rolled back: %w", err)
	}

	_ = os.Remove(src)
	return nil
}

// Restart 用 syscall.Exec 替换当前 process image.
// 调用方必须先把会跟新进程抢资源的子进程(如 ttyd)停掉.
// 正常情况下本函数不返回; 失败时返回 error, 调用方决定是否 os.Exit.
func Restart() error {
	binPath := BinaryPath()
	log.Info("ota restart self", "path", binPath)
	if err := syscall.Exec(binPath, os.Args, os.Environ()); err != nil {
		log.Warn("syscall.Exec failed", "err", err)
		return err
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func verifyBinary(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	if st.Size() < MinUpgradeBytes {
		return fmt.Errorf("size %d too small", st.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer f.Close()
	header := make([]byte, 4)
	if _, err := f.Read(header); err != nil {
		return fmt.Errorf("read header: %w", err)
	}
	// ELF magic: 7f 45 4c 46
	if header[0] != 0x7f || header[1] != 0x45 || header[2] != 0x4c || header[3] != 0x46 {
		return errors.New("not a valid ELF binary")
	}
	return nil
}

func rollbackBinary(backup, target string) error {
	if _, err := os.Stat(backup); err != nil {
		return fmt.Errorf("backup not found: %w", err)
	}
	if err := os.Rename(backup, target); err != nil {
		return fmt.Errorf("rollback rename: %w", err)
	}
	log.Info("auto rollback successful", "path", target)
	return nil
}
