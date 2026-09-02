// Package ttyd 子进程守护. embed.go 负责把资源落盘, manager.go 负责拉起 ttyd 并维持状态.
//
// 一次只能跑一个 ttyd 子进程; 端口被占用直接返回错误, 不做端口探测/重试 ——
// 这是产品决策: 把"为什么没起来"显式给用户看, 而不是悄悄换端口让用户摸不着头脑.
//
// 退出后自动重启策略 (背压):
//   - 子进程意外退出: 5s 后重启
//   - 连续 3 次在 60s 内退出: 停止自动重启, 把最后一次错误暴露给前端 (Status().Err)
//
// 鉴权: login.sh 比对 TokenFile 里的 sha256 hex. 上层在密码变更时调用 SyncAuth 即可.
package ttyd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultPort 与原 UFI-TOOLS Android 项目保持一致, 前端 localStorage 默认值也是 1146.
const DefaultPort = 1146

// Manager 维护单个 ttyd 子进程.
// 所有公开方法都是线程安全的; 内部通过 mu 串行化对 cmd / state 的修改.
type Manager struct {
	paths  *Paths
	logger Logger

	mu        sync.Mutex
	cmd       *exec.Cmd
	port      int
	startedAt time.Time
	lastErr   error // 上一次启动/守护失败的原因, 供前端展示

	// waitCh 由 spawnLocked 注入: supervise 直接读 spawn 时启动的 wait goroutine 的结果,
	// 避免对同一个 cmd 调用两次 Wait (会返回 "wait already called" 错误).
	waitCh chan error

	// 自动重启背压窗口.
	restartTimes []time.Time

	// supervise goroutine 控制.
	ctx    context.Context
	cancel context.CancelFunc
}

// Logger 是日志注入点, 避免直接依赖 internal/log (循环 import).
type Logger interface {
	Info(msg string, kv ...any)
	Warn(msg string, kv ...any)
	Error(msg string, kv ...any)
}

// nopLogger 在外部没传 logger 时兜底, 避免 nil 调用.
type nopLogger struct{}

func (nopLogger) Info(string, ...any)  {}
func (nopLogger) Warn(string, ...any)  {}
func (nopLogger) Error(string, ...any) {}

// Status 给前端展示用; running=false 时配合 Err 看上次失败原因.
type Status struct {
	Running   bool   `json:"running"`
	Port      int    `json:"port"`
	PID       int    `json:"pid"`
	StartedAt int64  `json:"started_at"` // unix 秒
	Err       string `json:"error,omitempty"`
}

// New 构造一个未启动的 Manager. dir 是 ttyd 资源安装目录 (一般 <DataDir>/ttyd).
//
// 副作用: 如果 PidFile 里存的 PID 仍然存活, 而且 /proc/PID/exe 确实指向我们的 ttyd 二进制,
// 视为上一次实例的孤儿 (常见原因: OTA syscall.Exec 替换 process image 时 defer 不触发,
// 子进程 Setsid 后独立活下来), 在这里发 TERM/KILL 收掉; 否则下一步 mgr.Start(1146)
// 会因端口已被占用而失败.
//
// 必须确认是我们自己的 ttyd 才下手 — 重启后 PID 可能被别的无关进程占了, 不能瞎杀.
func New(dir string, logger Logger) (*Manager, error) {
	if logger == nil {
		logger = nopLogger{}
	}
	p, err := Install(dir)
	if err != nil {
		return nil, err
	}
	reapStale(p, logger)
	return &Manager{paths: p, logger: logger}, nil
}

// reapStale 读 pidFile 里的 PID; 验证是我们的 ttyd 还活着才杀掉整个进程组 (Setsid 后 PGID==PID).
// 不报错: 文件不存在 / PID 已死 / 验证不通过 都是合法情况.
func reapStale(p *Paths, logger Logger) {
	if p == nil || p.PidFile == "" {
		return
	}
	defer os.Remove(p.PidFile) // 不论存活与否都清掉, 防止下次又重复 reap

	buf, err := os.ReadFile(p.PidFile)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(buf)))
	if err != nil || pid <= 1 {
		return
	}
	if !processAlive(pid) {
		return
	}
	// 重启后 PID 复用风险: 只有 /proc/PID/exe 指向我们这个 ttyd 二进制时才认账.
	if !isOurTTYD(pid, p.Ttyd) {
		logger.Warn("pid file points to unrelated process, skipping reap", "pid", pid)
		return
	}
	logger.Warn("reaping stale ttyd from previous instance", "pid", pid)
	terminateGroup(pid)
	// 短暂等待让进程退出释放端口
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	logger.Warn("stale ttyd did not exit after SIGTERM, escalating to KILL", "pid", pid)
	killGroup(pid)
	// 再等一下让内核回收端口
	time.Sleep(200 * time.Millisecond)
}

// isOurTTYD 通过 /proc/<pid>/exe 软链对比目标二进制 (resolve symlink + realpath).
// Linux 才有 /proc; 其它平台返回 true (本机调试用, 反正实际只跑 linux/arm64).
func isOurTTYD(pid int, ttydPath string) bool {
	link := fmt.Sprintf("/proc/%d/exe", pid)
	target, err := os.Readlink(link)
	if err != nil {
		// 没 /proc 直接放行 (Windows/Mac 调试); Linux 下 readlink 失败也保守不杀.
		// 区分方式: ttydPath 是绝对路径 + 在 Linux 上 ENOENT 才意味着真的拿不到, 不杀.
		return !strings.HasPrefix(ttydPath, "/")
	}
	wantAbs, _ := filepath.Abs(ttydPath)
	// 比较 realpath, 避免 symlink 干扰
	if rp, err := filepath.EvalSymlinks(wantAbs); err == nil {
		wantAbs = rp
	}
	return target == wantAbs || target == ttydPath
}

// Paths 暴露安装路径, 主要给上层写 TokenFile 时用.
func (m *Manager) Paths() *Paths { return m.paths }

// SyncAuth 把当前的登录口令 sha256 hex 写到 TokenFile, login.sh 下次会话即读取新值.
// 上层在 cfg 加载完, 以及每次密码变更后调一次.
//
// 注意: 已建立的 ttyd 会话仍在用旧 hash; 这是预期的, 不强制踢人.
func (m *Manager) SyncAuth(sha256Hex string) error {
	if m.paths == nil || m.paths.TokenFile == "" {
		return errors.New("ttyd: manager not installed")
	}
	tmp := m.paths.TokenFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(sha256Hex+"\n"), 0o600); err != nil {
		return fmt.Errorf("ttyd: write token: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("ttyd: chmod token: %w", err)
	}
	if err := os.Rename(tmp, m.paths.TokenFile); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("ttyd: rename token: %w", err)
	}
	return nil
}

// Start 启动子进程并接管 supervise. port<=0 时用 DefaultPort.
//
// 端口占用 / fork 失败 / ttyd 立即崩溃 都直接返回 error, 前端能从 Status().Err 看到原因.
// 已经在 running 状态时 Start 是 no-op (不视为错误).
func (m *Manager) Start(port int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.cmd != nil && m.cmd.Process != nil {
		// 已在跑, 端口一致就当幂等; 端口不一致由调用方先 Stop 再 Start.
		if m.port == port || port <= 0 {
			return nil
		}
		return fmt.Errorf("ttyd already running on port %d, stop it before changing port", m.port)
	}

	if port <= 0 {
		port = DefaultPort
	}
	if port > 65535 {
		return fmt.Errorf("invalid port %d", port)
	}

	// 提前自检端口, 这样错误能立刻吐回去而不是异步从 supervise 拿.
	if err := checkPortFree(port); err != nil {
		m.lastErr = err
		return err
	}

	if err := m.spawnLocked(port); err != nil {
		m.lastErr = err
		return err
	}

	m.port = port
	m.startedAt = time.Now()
	m.lastErr = nil

	ctx, cancel := context.WithCancel(context.Background())
	m.ctx = ctx
	m.cancel = cancel
	go m.supervise(ctx)
	return nil
}

// spawnLocked 必须在持有 m.mu 时调用; 真正 fork ttyd, 并等 200ms 确认没立即崩.
func (m *Manager) spawnLocked(port int) error {
	cmd := exec.Command(m.paths.Ttyd,
		"--writable",
		"--port", strconv.Itoa(port),
		m.paths.LoginScript,
	)
	cmd.Env = append(os.Environ(),
		"UFI_LOGIN_TOKEN_FILE="+m.paths.TokenFile,
		// 可选的"登录后隐秘脚本"路径; login.sh 检查 -r 才 source, 不存在不报错.
		"UFI_LOGIN_POST_SCRIPT="+m.paths.PostLoginScript,
		// busybox PATH 兜底, login.sh exec /bin/ash 时需要.
		"PATH=/usr/sbin:/usr/bin:/sbin:/bin",
	)
	// 脱离主进程 session, 避免主进程收到信号时把 ttyd 一并带走.
	// 真正的 SysProcAttr 设置在 platform 文件里 (Linux: Setsid=true; 其它: stub).
	applyDetach(cmd)
	cmd.Stdout = nil
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("ttyd: start: %w", err)
	}

	// 给 ttyd 200ms 完成 listen; 如果它在这段时间内就退了, 把退出码挑出来报错.
	deadline := time.NewTimer(200 * time.Millisecond)
	defer deadline.Stop()

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		// 进程已退出, 一般是参数错或者 ttyd 自己 panic.
		if err == nil {
			return errors.New("ttyd: process exited immediately with code 0")
		}
		return fmt.Errorf("ttyd: process exited immediately: %w", err)
	case <-deadline.C:
		// 没退, 真正进入 supervise 阶段; 复用 spawn 阶段启的 wait goroutine.
		m.cmd = cmd
		m.waitCh = done
		// 落地 PID 文件, 用于下次进程启动时 reap 孤儿.
		// 失败只 log 不致命: 即使没有 PID 文件, 主流程下次 Stop 也能正常工作.
		if err := os.WriteFile(m.paths.PidFile, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600); err != nil {
			m.logger.Warn("write pid file failed", "err", err)
		}
		return nil
	}
}

// supervise 在子进程退出后按背压策略重启.
func (m *Manager) supervise(ctx context.Context) {
	for {
		m.mu.Lock()
		ch := m.waitCh
		port := m.port
		m.mu.Unlock()
		if ch == nil {
			return
		}

		select {
		case <-ctx.Done():
			return
		case err := <-ch:
			m.logger.Warn("ttyd exited", "err", err, "port", port)

			m.mu.Lock()
			m.cmd = nil
			m.waitCh = nil

			// 背压窗口 60s 内 >=3 次, 停止自动重启.
			now := time.Now()
			cutoff := now.Add(-60 * time.Second)
			fresh := m.restartTimes[:0]
			for _, t := range m.restartTimes {
				if t.After(cutoff) {
					fresh = append(fresh, t)
				}
			}
			fresh = append(fresh, now)
			m.restartTimes = fresh
			if len(m.restartTimes) >= 3 {
				m.lastErr = fmt.Errorf("ttyd kept crashing (%d times within 60s), auto-restart stopped: %v", len(m.restartTimes), err)
				m.logger.Error("ttyd auto-restart stopped", "reason", m.lastErr.Error())
				m.mu.Unlock()
				return
			}
			m.mu.Unlock()

			// 5s 退避.
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}

			m.mu.Lock()
			if err := m.spawnLocked(port); err != nil {
				m.lastErr = err
				m.logger.Error("ttyd respawn failed", "err", err.Error())
				m.mu.Unlock()
				return
			}
			m.startedAt = time.Now()
			m.mu.Unlock()
		}
	}
}

// Stop 优雅停止: SIGTERM, 1.5s 后还在就 SIGKILL.
// 已经停了是 no-op.
func (m *Manager) Stop() error {
	m.mu.Lock()
	cancel := m.cancel
	cmd := m.cmd
	wait := m.waitCh
	pidFile := m.paths.PidFile
	m.cancel = nil
	m.cmd = nil
	m.waitCh = nil
	m.restartTimes = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	// 不论流程怎么走, PID 文件都清掉 — 确保 reapStale 下次不会误伤
	defer func() {
		if pidFile != "" {
			_ = os.Remove(pidFile)
		}
	}()
	if cmd == nil || cmd.Process == nil {
		return nil
	}

	// Setsid 后 PGID == PID, kill 整个进程组 (terminateGroup) 保证 ttyd 派生的 shell 也走干净.
	terminateGroup(cmd.Process.Pid)

	// 等已有的 wait goroutine 取到结果; 超时就升级强杀.
	select {
	case <-wait:
		return nil
	case <-time.After(1500 * time.Millisecond):
		killGroup(cmd.Process.Pid)
		if wait != nil {
			<-wait
		}
	}
	return nil
}

// Status 给前端展示用.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Status{
		Port: m.port,
	}
	if m.cmd != nil && m.cmd.Process != nil {
		s.Running = true
		s.PID = m.cmd.Process.Pid
		s.StartedAt = m.startedAt.Unix()
	}
	if m.lastErr != nil && !s.Running {
		s.Err = m.lastErr.Error()
	}
	return s
}

// checkPortFree 试着监听一下指定端口, 监听成功立即关掉.
// 失败说明已被占用, 把 net.OpError 直接抛回给上层.
func checkPortFree(port int) error {
	addr := ":" + strconv.Itoa(port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("port %d in use or unavailable: %w", port, err)
	}
	_ = ln.Close()
	return nil
}
