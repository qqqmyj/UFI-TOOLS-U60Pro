//go:build linux

// 把 daemon 关进自己的 mount namespace, 让 /sdcard 只在 daemon 视角可见,
// 持久化落到 /data/ufi-tools/sdcard. 外部 ssh 看不到, daemon 派生的所有子进程
// (插件) 自动继承.
//
// 调用方式: main() 第一行先调 EnterMountNamespace(), 接着 RunPluginBoot()
// (可选, 接管原 service.sh 的 run_plugin_boot).
//
// 做的事:
//  1. unshare(CLONE_NEWNS) 进私有 mount namespace
//  2. overlayfs 把 / 叠出可写视图 (upper/work 放在 /tmp tmpfs)
//  3. 关键目录 /proc /sys /dev /tmp /data /etc rbind 进 overlay 保证写穿透
//  4. mkdir /sdcard + bind 到 /data/ufi-tools/sdcard 做持久化
//  5. pivot_root 进新根
//  6. 通过环境变量 UFI_NS_READY=1 + syscall.Exec re-exec 自身防止递归
//
// 注意:
//   - daemon 必须以 root 启动 (unshare/mount/pivot_root 都要 CAP_SYS_ADMIN)
//   - 任何失败都被吞掉降级为无 /sdcard 模式, 不让 daemon 因此跑不起来
//   - 外部排查从 daemon 视角:
//       ls /proc/<daemon-pid>/root/sdcard
//       nsenter -t <daemon-pid> -m sh

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	nsReadyEnv     = "UFI_NS_READY"
	sdcardBackup   = "/data/ufi-tools/sdcard"
	overlayBase    = "/tmp/.ufi_ns_overlay"
	pluginBootSh   = "/sdcard/ufi_tools_boot.sh"
	pluginBootMark = "/tmp/.ufi_plugin_boot_done"
	pluginBootLog  = "/data/ufi-tools/ufi-tools-u60pro.log"
	// pluginBootReadyDelay: 执行自启脚本前的延迟。RunPluginBoot 在 main() 最开头跑, 那时 WiFi/
	// 各设备服务往往还没起来, "关 WiFi"之类自启项会空跑。延迟到系统起来再执行才生效。
	pluginBootReadyDelay = 20 * time.Second
)

// EnterMountNamespace 必须在 main() 最前面调用.
// 已经进过 namespace 立即返回; 进 namespace 失败也立即返回 (无 /sdcard 模式).
// 进入成功会 syscall.Exec re-exec 自身, 不会从这个函数 return 出去.
func EnterMountNamespace() {
	if os.Getenv(nsReadyEnv) == "1" {
		return
	}
	if err := enterNS(); err != nil {
		fmt.Fprintf(os.Stderr, "[ufi-tools] namespace 设置失败,降级运行: %v\n", err)
		return
	}
	env := append(os.Environ(), nsReadyEnv+"=1")
	if err := syscall.Exec(os.Args[0], os.Args, env); err != nil {
		fmt.Fprintf(os.Stderr, "[ufi-tools] re-exec 失败: %v\n", err)
		os.Exit(1)
	}
}

func enterNS() error {
	if err := syscall.Unshare(syscall.CLONE_NEWNS); err != nil {
		return fmt.Errorf("unshare(CLONE_NEWNS): %w", err)
	}
	// Make / propagation private so our mounts don't leak to host
	if err := syscall.Mount("none", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make-rprivate /: %w", err)
	}

	_ = os.RemoveAll(overlayBase)
	for _, sub := range []string{"upper", "work", "merged"} {
		if err := os.MkdirAll(filepath.Join(overlayBase, sub), 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", sub, err)
		}
	}

	merged := filepath.Join(overlayBase, "merged")
	opts := fmt.Sprintf("lowerdir=/,upperdir=%s/upper,workdir=%s/work", overlayBase, overlayBase)
	if err := syscall.Mount("overlay", merged, "overlay", 0, opts); err != nil {
		return fmt.Errorf("mount overlay: %w", err)
	}

	// rbind live mounts so writes pass through
	for _, d := range []string{"proc", "sys", "dev", "tmp", "data", "etc"} {
		src := "/" + d
		dst := filepath.Join(merged, d)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if _, err := os.Stat(dst); err != nil {
			continue
		}
		if err := syscall.Mount(src, dst, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
			fmt.Fprintf(os.Stderr, "[ufi-tools] rbind %s warning: %v\n", src, err)
		}
	}

	// Ensure sdcard backup dir exists and bind onto overlay/sdcard
	if err := os.MkdirAll(sdcardBackup, 0o755); err != nil {
		return fmt.Errorf("mkdir sdcard backup: %w", err)
	}
	sdcardInMerged := filepath.Join(merged, "sdcard")
	if err := os.MkdirAll(sdcardInMerged, 0o755); err != nil {
		return fmt.Errorf("mkdir overlay/sdcard: %w", err)
	}
	if err := syscall.Mount(sdcardBackup, sdcardInMerged, "", syscall.MS_BIND, ""); err != nil {
		return fmt.Errorf("bind sdcard: %w", err)
	}

	// pivot_root into the overlay
	oldroot := filepath.Join(merged, ".oldroot")
	if err := os.MkdirAll(oldroot, 0o755); err != nil {
		return fmt.Errorf("mkdir oldroot: %w", err)
	}
	if err := syscall.Chdir(merged); err != nil {
		return fmt.Errorf("chdir merged: %w", err)
	}
	if err := syscall.PivotRoot(".", ".oldroot"); err != nil {
		return fmt.Errorf("pivot_root: %w", err)
	}
	if err := syscall.Chdir("/"); err != nil {
		return fmt.Errorf("chdir /: %w", err)
	}
	_ = syscall.Unmount("/.oldroot", syscall.MNT_DETACH)
	_ = os.Remove("/.oldroot")
	return nil
}

// RunPluginBoot 跑 /sdcard/ufi_tools_boot.sh, 同一次开机只跑一次. 异步执行, 立即返回.
// 接管原 service.sh 的 run_plugin_boot. 在 EnterMountNamespace 后调用.
//
// 为什么异步: 之前用同步 cmd.Run() 会一直阻塞到脚本(及其前台子进程)结束 —— 用户脚本里只要
// 有一条没 & 后台化的命令(常驻服务/等网络/卡住的命令), 就会卡死整个 main, run() 永远不执行,
// daemon(设备UI/校时等)起不来; 脚本里那条之后的所有自启项也永不执行。改为后台跑后, daemon
// 必定正常启动, 脚本独立在后台执行, 谁卡住都不连累其它。
//
// 同时:
//   - "本次开机已跑过"用 boot_id 判定, 而非"标记文件是否存在": 本设备 /tmp 重启后不一定被清空,
//     旧标记残留会让脚本之后永不再跑。标记里存当前 boot_id, 不符即视为新开机, 仍是"每次开机一次"。
//   - setsid 让脚本独立成会话: daemon 退出/被杀(如 watchFactoryReset)不连带杀掉自启项。
//   - 带时间戳记日志(开始/结束/错误)到 pluginBootLog, 便于排查是哪条卡住/失败。
func RunPluginBoot() {
	bid := thisBootID()
	if bootAlreadyRan(bid) {
		return // 本次开机已尝试过
	}

	// 选脚本路径: 优先 namespace 内挂载的 /sdcard; 若(挂载失败)看不到, 退回持久化后端目录
	// /data/ufi-tools/sdcard 直接跑 —— 总比一个自启项都不跑强。后端目录就算 /sdcard 没挂上
	// 也仍可见(是 host 的 /data), 脚本内容与 /sdcard 里完全一致。
	script := pluginBootSh
	sdcardMounted := true
	if st, err := os.Stat(script); err != nil || st.Size() == 0 {
		fallback := filepath.Join(sdcardBackup, "ufi_tools_boot.sh")
		if st2, err2 := os.Stat(fallback); err2 == nil && st2.Size() > 0 {
			script = fallback
			sdcardMounted = false
		} else {
			_ = os.WriteFile(pluginBootMark, []byte(bid), 0o644) // 两处都没有脚本, 标记后跳过
			return
		}
	}
	go func() {
		// 延迟到系统就绪再执行: 否则 main() 一开头就跑, WiFi/设备服务还没起来, "关 WiFi"等自启项空跑。
		time.Sleep(pluginBootReadyDelay)
		// mark 放到延迟之后、真正执行前才占位: 若 daemon 在延迟窗口内被重启, 新实例会重新排程,
		// 不至于"窗口内被重启就这次开机永不执行"。同一进程内只会调一次, 不存在并发竞争。
		if bootAlreadyRan(bid) {
			return
		}
		_ = os.WriteFile(pluginBootMark, []byte(bid), 0o644)

		ts := func() string { return time.Now().Format("2006-01-02 15:04:05") }
		f, _ := os.OpenFile(pluginBootLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if f != nil {
			defer f.Close()
			if !sdcardMounted {
				// 大写警告: /sdcard 没挂上, 依赖 /sdcard 路径的插件很可能异常, 提醒排查挂载。
				fmt.Fprintf(f, "[ufi-tools] %s 警告: /sdcard 未挂载! 改用后端目录执行 %s; 依赖 /sdcard 的插件可能失效, 请检查 namespace 挂载\n", ts(), script)
			}
			fmt.Fprintf(f, "[ufi-tools] %s 开始执行 %s\n", ts(), script)
		}
		cmd := exec.Command("sh", script)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // 独立会话, 不随 daemon 退出被杀
		if f != nil {
			cmd.Stdout = f
			cmd.Stderr = f
		}
		runErr := cmd.Run()
		if f != nil {
			if runErr != nil {
				fmt.Fprintf(f, "[ufi-tools] %s 执行结束(有错误): %v\n", ts(), runErr)
			} else {
				fmt.Fprintf(f, "[ufi-tools] %s 执行结束\n", ts())
			}
		}
	}()
}

// thisBootID 返回本次开机的唯一标识: 内核每次开机随机生成的 boot_id(不受系统时钟改动影响)。
// 读不到则返回空串, 调用方退回"标记文件存在即视为已跑"的旧语义。
func thisBootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// bootAlreadyRan 判断本次开机是否已跑过自启脚本: 标记文件内容 == 当前 boot_id 才算跑过。
// 这样即使本设备 /tmp 重启后不清空、旧标记残留, 新开机(boot_id 变了)仍会重新执行。
func bootAlreadyRan(bid string) bool {
	data, err := os.ReadFile(pluginBootMark)
	if err != nil {
		return false // 没有标记 -> 没跑过
	}
	if bid == "" {
		return true // 拿不到 boot_id 时退回旧语义: 标记存在即视为已跑
	}
	return strings.TrimSpace(string(data)) == bid
}
