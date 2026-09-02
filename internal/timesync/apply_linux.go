//go:build linux

package timesync

import (
	"context"
	"encoding/base64"
	"os"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/shell"
	"golang.org/x/sys/unix"
)

// asiaShanghaiTZB64 是 Asia/Shanghai(固定 CST-8, 无夏令时) 的 zoneinfo(TZif) 文件 base64。
// 本固件 /usr/share/zoneinfo 多为空, 所以自带一份, 写入 /etc 持久化。
const asiaShanghaiTZB64 = "VFppZjIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAQAAHCAAABDU1QAVFppZjIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAQAAHCAAABDU1QACkNTVC04Cg=="

// SetClock 把系统时钟设为给定时间(真实 UTC)。直接 syscall, 不调用 date/外部命令。
func SetClock(t time.Time) error {
	tv := unix.NsecToTimeval(t.UnixNano())
	return unix.Settimeofday(&tv)
}

// ApplyTimezone 把时区设为 Asia/Shanghai(UTC+8): 写 zoneinfo + /etc/localtime + /tmp/TZ。
// 文件 I/O 部分不 fork shell。底层时钟保持真实 UTC, libc localtime() 据此显示 UTC+8 = 北京时间。
// 写入 /etc 持久化(OpenWrt overlay), 重启后仍生效。
// 最后再 uci 持久化时区(让重启后仍是 Asia/Shanghai); 不再重启中兴守护进程。
func ApplyTimezone() error {
	raw, err := base64.StdEncoding.DecodeString(asiaShanghaiTZB64)
	if err != nil {
		return err
	}
	if err := os.WriteFile("/etc/localtime.zoneinfo", raw, 0o644); err != nil {
		return err
	}
	// 让 /etc/localtime 指向自带 zoneinfo; 软链失败则直接写文件。
	_ = os.Remove("/etc/localtime")
	if err := os.Symlink("/etc/localtime.zoneinfo", "/etc/localtime"); err != nil {
		if err2 := os.WriteFile("/etc/localtime", raw, 0o644); err2 != nil {
			return err2
		}
	}
	// POSIX TZ: CST-8 表示 UTC+8(符号相反)。部分程序读 /tmp/TZ 或 TZ 环境变量。
	_ = os.WriteFile("/tmp/TZ", []byte("CST-8\n"), 0o644)

	persistTimezoneUCI()
	return nil
}

// persistTimezoneUCI 用 uci 把时区写入 OpenWrt 配置, 使重启后仍是 Asia/Shanghai。
// 只写配置, 不重启任何守护进程(显示刷新交由设备下次读取/重启自然完成)。
// 最佳努力: 失败忽略, 不影响已完成的时钟/时区文件设置。
// 用结构化 exec(显式 argv 调用设备自带 uci), 而非 sh -c 字符串拼接; 参数全为常量。
func persistTimezoneUCI() {
	ctx := context.Background()
	_, _ = shell.Run(ctx, 5*time.Second, "uci", "set", "system.@system[0].zonename=Asia/Shanghai")
	_, _ = shell.Run(ctx, 5*time.Second, "uci", "set", "system.@system[0].timezone=CST-8")
	_, _ = shell.Run(ctx, 5*time.Second, "uci", "commit", "system")
}

// DisableFirmwareTimeService 禁用并停止固件授时 zte_topsw_ntp, 根治"重启后快 8 小时"。
//
// 根因: 该服务每次把系统时钟(epoch)塞成"北京本地时间当 UTC", 使 epoch 永远比真实 UTC 快 8
// 小时(开机/换卡/重连都重做)。这导致 passwall 等依赖真实 UTC 的功能时间错乱, 而物理屏/程序
// 走 epoch+8 又因此显示 +8 错位。
//
// 实测: 停掉它后, 手动把 epoch 设成真实 UTC 能稳住不被改回。故根治方案为——禁掉该服务, 由本
// 工具用 NTP 把系统时钟设成真实 UTC(设一次即稳), 时区保持 Asia/Shanghai; 这样 epoch=真UTC →
// date/程序/物理屏(epoch+8) 显示北京时间正确, passwall 用真实 UTC 也正确。
//
// 只禁 zte_topsw_ntp, 绝不碰 zte_time_manager:
//   - zte_topsw_ntp 不是恢复出厂多模块握手的参与者(不在 get_reset_info.detailInfo 里), 禁它安全;
//   - zte_time_manager 是握手参与者(出现在 detailInfo 里), 一旦 disable/restart 都会让握手卡死、
//     恢复出厂失败(已知问题)。它开机入网那几分钟随 NITZ 把钟拨回 +8h 的问题, 改由上层 guardClock
//     监测到大跳变就 settimeofday 拨回解决——只动时钟, 不动该进程, 不影响恢复出厂。
// disable: 移除开机自启链接; stop: 停当前实例。幂等, 每次开机调用都安全。
func DisableFirmwareTimeService(ctx context.Context) {
	_, _ = shell.Run(ctx, 8*time.Second, "/etc/init.d/zte_topsw_ntp", "disable")
	_, _ = shell.Run(ctx, 8*time.Second, "/etc/init.d/zte_topsw_ntp", "stop")
	log.Info("已禁用固件授时 zte_topsw_ntp(不动 zte_time_manager 以保恢复出厂); 系统钟由本工具维持+guard 纠偏")
}

// RestoreFirmwareTimeService 恢复设备默认时间设置(关闭时间校准总开关时调用), 做两件事:
//
//  1. 重新启用固件授时 zte_topsw_ntp(enable+start): 它会把 epoch 设回"北京本地时间当 UTC"(原厂行为);
//  2. 把时区还原成 UTC: 我们校准时设的 Asia/Shanghai(+8) 是配合"epoch=真UTC"显示北京时间; 一旦
//     固件把 epoch 设回"本地时间当UTC", 这个 +8 就会让显示多偏 8 小时。设 UTC 让 date/屏幕直显
//     epoch(=本地时间), 与原厂一致。
//
// zte_time_manager 是事件/定时调度器(非授时), 全程未动。幂等。
func RestoreFirmwareTimeService(ctx context.Context) {
	// enable 写回开机自启链接; restart 强制重新拉起一次(已停=启动, 已跑=重来), 让它立刻重新授时,
	// 不必干等。记录结果: 若 enable/restart 报错(脚本异常/权限), 日志里能直接看到, 便于排查
	// "关闭校准后还要手动 enable;start" 这类问题。
	outEn, errEn := shell.Run(ctx, 8*time.Second, "/etc/init.d/zte_topsw_ntp", "enable")
	outRe, errRe := shell.Run(ctx, 10*time.Second, "/etc/init.d/zte_topsw_ntp", "restart")
	if errEn != nil || errRe != nil {
		log.Warn("恢复固件授时命令有错(zte_topsw_ntp)",
			"enable_err", errEn, "enable_out", string(outEn),
			"restart_err", errRe, "restart_out", string(outRe))
	}
	// 还原时区到 UTC(去掉我们加的 +8)
	_ = os.Remove("/etc/localtime")
	_ = os.Remove("/etc/localtime.zoneinfo")
	_ = os.WriteFile("/tmp/TZ", []byte("UTC0\n"), 0o644)
	_, _ = shell.Run(ctx, 5*time.Second, "uci", "set", "system.@system[0].timezone=UTC")
	_, _ = shell.Run(ctx, 5*time.Second, "uci", "set", "system.@system[0].zonename=UTC")
	_, _ = shell.Run(ctx, 5*time.Second, "uci", "commit", "system")
	log.Info("已恢复固件授时 zte_topsw_ntp(enable+restart) + 时区还原 UTC")
}

// SaveRTC 把当前系统时钟(真实 UTC)写回硬件 RTC(/dev/rtc0)。
//
// sysfixtime 开机用 hwclock -s -u 从 RTC 载入系统钟; 若 RTC 残留 +8h(被固件写过), 开机初值
// 就是 +8h(联网后才被我们 NTP 拨正; 离线则一直错)。校时成功后写回真 UTC, 下次开机(含离线/
// 频繁换卡重启)初值即为真 UTC, 消除开机 +8h 窗口。-u 按 UTC 写, 与 sysfixtime 读取一致。最佳努力。
func SaveRTC() {
	_, _ = shell.Run(context.Background(), 5*time.Second, "/sbin/hwclock", "-w", "-u", "-f", "/dev/rtc0")
}
