package plugin

import (
	"context"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/ota"
)

// 自动升级编排参数. 保守值,避免误升打扰用户.
const (
	// 进程启动后多久才允许自动升级. 只是给系统启动后稍微 settle 一下。
	// 防"装失败→重启→又装→又失败"的死循环其实已由 last_attempted 去重兜住
	// (装之前就写了 last_attempted, 重启后同版本会被 [3] 跳过), 所以这里不必很长。
	// 原来 30min 太久, 导致开机后半小时内后台完全不动, 用户以为坏了。
	autoUpdateBootCooldown = 2 * time.Minute
)

// tryAutoUpdate 是自动静默升级的总入口.
// 在 checkUpdates 拿到新版本后的 goroutine 里调.
//
// 流程见 [设计文档 / 该函数注释]:
//  1. 启动冷却 → 命中 return
//  2. 版本比对 → 不是新版 return
//  3. 同版本去重 → 上次试过且未成功 → return
//  4. 用户开关 → 关闭且非 force_update → return
//  5. 互斥 → 前端正在下载/装 → 让位 return
//  6. SetLastAttemptedVersion (尝试标记, 避免循环)
//  7. ota.StartDownload + WaitDownload (同步)
//  8. 等空闲窗口 (force 跳过)
//  9. ota.Install + SetLastInstalledVersion
//  10. ttyd.Stop + ota.Restart
// manual=true 表示用户在 UI 里"立即检查更新"手动触发: 跳过启动冷却与同版本去重,
// 以便随时测试/重试; 其余守卫(用户开关/互斥/空闲窗口)照常。
func (m *Manager) tryAutoUpdate(latest *Update, manual bool) {
	if latest == nil {
		return
	}

	// [1] 启动冷却 (manual 手动触发时跳过)
	if !manual {
		if since := time.Since(m.bootTime); since < autoUpdateBootCooldown {
			log.Printf("[auto-update] skip: boot cooldown (%.0f min remaining)",
				(autoUpdateBootCooldown - since).Minutes())
			return
		}
	}

	// [2] 版本比对
	if !isNewerVersion(latest.Version, m.appVersion) {
		return
	}

	// [3] 同版本去重: 上次试过这版本就别再试 (失败时也已经写过 last_attempted)。manual 跳过以允许重试。
	if !manual {
		if last := m.store.GetLastAttemptedVersion(); last == latest.Version {
			log.Printf("[auto-update] skip: version %s already attempted", latest.Version)
			return
		}
	}

	// [4] 用户开关; force_update 无视开关
	enabled := m.store.GetAutoUpdateEnabled()
	if !enabled && !latest.ForceUpdate {
		log.Printf("[auto-update] skip: disabled by user (and not force_update)")
		return
	}

	// [5] 与前端 UI 操作互斥
	switch s := ota.GetStatus(); s.Status {
	case "downloading":
		log.Printf("[auto-update] skip: another download in progress")
		return
	case "done":
		// 前端已经下好了但没装 (用户可能在看 changelog). 让位.
		log.Printf("[auto-update] skip: a downloaded artifact awaits manual install")
		return
	}

	// [6] 标记本版本已尝试. 即便后续步骤失败也已经记上,
	// 下次 tick 不会再死磕同一版本.
	if err := m.store.SetLastAttemptedVersion(latest.Version); err != nil {
		log.Printf("[auto-update] save last_attempted failed (continuing): %v", err)
	}

	dst := filepath.Join(m.dataDir, "upgrade.bin")
	if m.dataDir == "" {
		// data dir 没注入时退到 /tmp, 起码能跑.
		dst = "/tmp/upgrade.bin"
		log.Printf("[auto-update] dataDir not set, falling back to %s", dst)
	}

	// [7] 下载
	log.Printf("[auto-update] downloading %s -> %s", latest.DownloadURL, dst)
	if err := ota.StartDownload(latest.DownloadURL, dst); err != nil {
		log.Printf("[auto-update] start download failed: %v", err)
		return
	}
	dlCtx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
	defer cancel()
	if err := ota.WaitDownload(dlCtx); err != nil {
		log.Printf("[auto-update] download failed: %v", err)
		return
	}
	log.Printf("[auto-update] download done")

	// [8] (原"等网页面板空闲再装"逻辑已彻底移除)
	// 那个判断靠 activity.IdleDuration() —— 而 activity.Touch() 会被任何后台 /api 请求刷新:
	// 前端状态轮询(getUFIData 每几秒打一次 /api/goform)、其它连着热点的客户端、甚至别人开着的
	// 旧标签页, 都会让它一直显示"有人在用", 于是面板明明关了也判不出空闲 -> 后台永远装不上。
	// 这就是"我面板关半年了还不更新"的真正根因。现在不再依赖这个不可靠信号: 下载完直接装。
	// 安装频率由"检查间隔"(= idle_window_min 设置)节流, 想错峰把那个值调大即可。
	log.Printf("[auto-update] download ready, installing (force=%v manual=%v)", latest.ForceUpdate, manual)

	// [9] 安装
	log.Printf("[auto-update] installing %s", dst)
	if err := ota.Install(dst); err != nil {
		log.Printf("[auto-update] install failed: %v", err)
		return
	}
	if err := m.store.SetLastInstalledVersion(latest.Version); err != nil {
		log.Printf("[auto-update] save last_installed failed (continuing): %v", err)
	}
	log.Printf("[auto-update] install done, restarting...")

	// [10] 清子进程后 syscall.Exec.
	// ttyd 用 Setsid 独立会话, 父进程 exec 后它不会被自动 kill,
	// 新进程起来时会因端口被占无法重新拉起,所以这里必须先显式 Stop.
	if m.ttyd != nil {
		if err := m.ttyd.Stop(); err != nil {
			log.Printf("[auto-update] ttyd stop failed (continuing): %v", err)
		}
	}
	if err := ota.Restart(); err != nil {
		log.Printf("[auto-update] restart failed: %v", err)
	}
}

// isNewerVersion 报告 candidate 是否严格大于 current (语义化版本, "x.y.z" 段比较).
// 跟前端 main.js 的解析逻辑对齐. 任一格式不规范都按"不算新"处理, 避免误升.
func isNewerVersion(candidate, current string) bool {
	c := parseVersion(candidate)
	r := parseVersion(current)
	if c == nil || r == nil {
		return false
	}
	for i := 0; i < len(c) || i < len(r); i++ {
		var a, b int
		if i < len(c) {
			a = c[i]
		}
		if i < len(r) {
			b = r[i]
		}
		if a > b {
			return true
		}
		if a < b {
			return false
		}
	}
	return false
}

// parseVersion 把 "1.2.3" 或 "v1.2.3" 解析成 []int{1,2,3}.
// 解析失败返回 nil. 容忍前缀 "v"/"V" 与后缀杂字符 (取每段开头数字).
func parseVersion(v string) []int {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		// 取该段开头连续数字, 兼容 "3-rc1" 这种.
		end := 0
		for end < len(p) && p[end] >= '0' && p[end] <= '9' {
			end++
		}
		if end == 0 {
			return nil
		}
		n, err := strconv.Atoi(p[:end])
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
