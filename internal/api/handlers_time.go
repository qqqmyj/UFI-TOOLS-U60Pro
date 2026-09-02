package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/timesync"
)

// ntp_server 持久化 key 与默认值。前端设置页可改, 改后写入 store。
// boot_time_sync_enabled: 开机自动校时开关(默认启用), 部分用户不需要可关。
const (
	ntpServerKey       = "ntp_server"
	defaultNTPServer   = "ntp.aliyun.com"
	bootTimeSyncKey    = "boot_time_sync_enabled"
	timeCalibrationKey = "time_calibration_enabled"
)

// bootTimeSyncEnabled 报告开机自动校时是否启用(默认启用; 仅显式存 "0" 才算关闭)。
func (h *Deps) bootTimeSyncEnabled() bool {
	if h.Store != nil {
		return h.Store.ConfigGetDefault(bootTimeSyncKey, "1") != "0"
	}
	return true
}

// timeCalibrationEnabled 报告"时间校准功能总开关"是否启用(默认关闭/opt-in; 仅显式存 "1" 才算开启)。
// 默认不干预设备时间, 避免强制校时打扰用户; 需要修正底层 UTC(passwall/HTTPS 等)的用户主动开启。
func (h *Deps) timeCalibrationEnabled() bool {
	if h.Store != nil {
		return h.Store.ConfigGetDefault(timeCalibrationKey, "0") == "1"
	}
	return false
}

const timeLayout = "2006-01-02 15:04:05"

// storedNTPServer 返回用户配置的 NTP 服务器, 未配置则用默认。
func (h *Deps) storedNTPServer() string {
	if h.Store != nil {
		if v := strings.TrimSpace(h.Store.ConfigGetDefault(ntpServerKey, "")); v != "" {
			return v
		}
	}
	return defaultNTPServer
}

// toBeijing 把 UTC 时间换算为北京时间(UTC+8)字符串, 不依赖进程时区。
func toBeijing(t time.Time) string {
	return t.UTC().Add(8 * time.Hour).Format(timeLayout)
}

// handleTimeStatus: GET /api/time/status
// 返回设备当前时间(UTC 与北京时间)以及已保存的 NTP 服务器, 供设置页展示。
func (h *Deps) handleTimeStatus(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	writeJSON(w, http.StatusOK, map[string]any{
		"success":           true,
		"epoch":             now.Unix(),
		"utc":               now.Format(timeLayout),
		"beijing":           toBeijing(now),
		"ntp_server":          h.storedNTPServer(),
		"boot_sync_enabled":   h.bootTimeSyncEnabled(),
		"calibration_enabled": h.timeCalibrationEnabled(),
	})
}

// handleTimeConfig: POST /api/time/config  body {"boot_sync_enabled": bool}
// 目前仅持久化"开机自动校时"开关; 下次开机生效。
func (h *Deps) handleTimeConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BootSyncEnabled    *bool `json:"boot_sync_enabled"`
		CalibrationEnabled *bool `json:"calibration_enabled"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   "invalid request body",
		})
		return
	}
	if body.BootSyncEnabled != nil && h.Store != nil {
		val := "0"
		if *body.BootSyncEnabled {
			val = "1"
		}
		if e := h.Store.ConfigSet(bootTimeSyncKey, val); e != nil {
			writeJSON(w, http.StatusOK, map[string]any{"success": false, "error": e.Error()})
			return
		}
	}
	// 时间校准总开关: 改动后立即生效(后台执行, 不阻塞响应)。
	//   开 -> 禁固件授时 + 校时一次(设钟+设锚点, guard 随即生效);
	//   关 -> 恢复固件授时(zte_topsw_ntp), guard 见开关关会自动停纠。
	if body.CalibrationEnabled != nil && h.Store != nil {
		val := "0"
		if *body.CalibrationEnabled {
			val = "1"
		}
		if e := h.Store.ConfigSet(timeCalibrationKey, val); e != nil {
			writeJSON(w, http.StatusOK, map[string]any{"success": false, "error": e.Error()})
			return
		}
		if *body.CalibrationEnabled {
			servers := h.ntpServers("")
			go func() {
				ctx := context.Background()
				timesync.DisableFirmwareTimeService(ctx)
				_, _ = timesync.Sync(ctx, servers, 8*time.Second)
			}()
		} else {
			go timesync.RestoreFirmwareTimeService(context.Background())
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":             true,
		"boot_sync_enabled":   h.bootTimeSyncEnabled(),
		"calibration_enabled": h.timeCalibrationEnabled(),
	})
}

// handleTimeSync: POST /api/time/sync  body {"server":"<可空>"}
// 从 NTP 取真实 UTC → syscall 设置系统时钟 → 设置 Asia/Shanghai 时区。全程不走 shell。
func (h *Deps) handleTimeSync(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Server string `json:"server"`
	}
	_ = readJSON(r, &body) // body 可空(不指定则用已保存/默认服务器)
	server := strings.TrimSpace(body.Server)

	res, err := timesync.Sync(r.Context(), h.ntpServers(server), 8*time.Second)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	// 持久化用户显式指定的服务器。
	if server != "" && h.Store != nil {
		if e := h.Store.ConfigSet(ntpServerKey, server); e != nil {
			log.Warn("save ntp_server failed", "err", e)
		}
	}

	resp := map[string]any{
		"success":       true,
		"server":        res.Server,
		"before_utc":    res.Before.Format(timeLayout),
		"after_utc":     res.After.Format(timeLayout),
		"after_beijing": toBeijing(res.After),
		"drift_sec":     res.DriftSec,
		"tz":            "Asia/Shanghai (UTC+8)",
	}
	if res.TZErr != nil {
		resp["tz_warning"] = res.TZErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

// ntpServers 组装候选 NTP 服务器列表: 指定(或已保存)优先, 再追加内置回退。
func (h *Deps) ntpServers(prefer string) []string {
	servers := make([]string, 0, len(timesync.DefaultServers)+1)
	if prefer != "" {
		servers = append(servers, prefer)
	} else {
		servers = append(servers, h.storedNTPServer())
	}
	return append(servers, timesync.DefaultServers...)
}

// 开机校时参数: 直接试 NTP, 每 3s 一次(网络一就绪即快速命中), 总预算 90s 仍不成则放弃。
const (
	bootSyncPollInterval = 3 * time.Second
	bootSyncMaxWait      = 90 * time.Second
)

// bootSyncRetryOffsets: 首校成功后, 在这些时间点(相对首校)各再"检查"一次, 作为兜底。
// 已禁用固件授时 zte_topsw_ntp(DisableFirmwareTimeService), 正常情况下首校设好真实 UTC 后
// 不再被改回; 这几次只在偏差超阈值时才真正校正(SyncIfDrifted), 时间已正常就跳过不动时钟。
var bootSyncRetryOffsets = []time.Duration{1 * time.Minute, 3 * time.Minute}

// bootResyncDriftThreshold: 兜底重校的偏差阈值。偏差在此之内视为时间正常, 跳过不重设时钟;
// 超过(如固件残留同步造成的 +8h)才校正。NTP 本身亚秒级, 设几秒容差避免被微小漂移触发。
const bootResyncDriftThreshold = 5 * time.Second

// clock-guard 参数: 每 1s 比对一次; 系统钟比"应有 UTC"超前 60s 以上即判为被固件拨歪(+8h 阶跃),
// 立即 settimeofday 拨回。60s 远大于正常漂移与自身校时误差, 不会误触发; 只判"超前"(固件只往
// 前拨 +8h), 不碰"落后"方向, 避免极端情况下误拨。
const (
	clockGuardInterval  = 1 * time.Second
	clockGuardThreshold = 60 * time.Second
)

// StartBootTimeSync 在程序启动后台静默校时。
//
// 首校: 必须确认设备当时有网才执行; 无网则延迟 10s 重试, 最多 5 次, 仍无网就放弃。
// 首校成功后再按 bootSyncRetryOffsets 做几次延迟重校, 盖过固件开机稍晚的坏同步。
func (h *Deps) StartBootTimeSync(ctx context.Context) {
	go h.guardClock(ctx) // 持续纠正固件授时(zte_topsw_ntp 入网时再起等)把钟拨歪的大跳变; 只动时钟, 不影响恢复出厂
	go func() {
		// 总开关未启用(默认关): 不校时, 但必须确保设备处于"原生正确时间"状态——即固件授时
		// zte_topsw_ntp 已启用(它把 epoch 设为本地时间, 设备屏幕直显 epoch = 正确)。
		// 不能"完全不碰": 否则之前若被某次校准 disable 过 zte_topsw_ntp, 关着校准它就一直没启用、
		// 没人授时、时间崩(用户实测的 bug)。RestoreFirmwareTimeService 幂等, 每次开机跑都安全。
		if !h.timeCalibrationEnabled() {
			log.Info("时间校准未启用, 确保固件授时 zte_topsw_ntp 已启用(设备原生正确时间)")
			timesync.RestoreFirmwareTimeService(ctx)
			timesync.MarkClockReady() // 不阻塞流量采样(用设备自身时间兜底)
			return
		}
		if !h.bootTimeSyncEnabled() {
			log.Info("boot time sync: 已被用户关闭, 跳过")
			timesync.MarkClockReady() // 用户关了校时, 不阻塞流量采样(用当前时钟兜底)
			return
		}
		// 根治: 禁掉固件授时 zte_topsw_ntp(它每次把系统时钟塞成本地时间当 UTC -> 永远快8小时)。
		// 停掉后由下面的 NTP 校时把 epoch 设成真实 UTC 并稳住; 时区保持北京显示。
		timesync.DisableFirmwareTimeService(ctx)
		servers := h.ntpServers("")
		if !h.bootTimeSyncInitial(ctx, servers) {
			timesync.MarkClockReady() // 一直没网放弃: 用 RTC 时间兜底采样, 总比完全不记强
			return                    // 后续延迟重校也没意义
		}
		var prev time.Duration
		for _, off := range bootSyncRetryOffsets {
			wait := off - prev // 转成相邻间隔(绝对偏移 +1m/+3m → 间隔 1m/2m)
			prev = off
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			res, applied, err := timesync.SyncIfDrifted(ctx, servers, 8*time.Second, bootResyncDriftThreshold)
			switch {
			case err != nil:
				log.Warn("boot time re-sync 失败", "offset", off.String(), "err", err)
			case applied:
				log.Info("boot time re-sync 校正完成", "offset", off.String(), "drift_sec", res.DriftSec)
			default:
				log.Info("boot time re-sync: 时间已正常, 跳过", "offset", off.String(), "drift_sec", res.DriftSec)
			}
		}
	}()
}

// bootTimeSyncInitial 开机首校: 直接尝试 NTP 校时(并发查询, 自带 IP 兜底), 成功即返回 true。
//
// 不再先用 ping 探测"是否有网": ICMP 可能被运营商屏蔽, 导致网络明明通了却被误判无网而干等;
// NTP 查询本身就是最准确的连通性检验。失败(无网)时每 3s 重试一次, 网络一就绪(常在开机约 10s)
// 即可立刻命中, 不必干等固定 10s 节拍。总预算 bootSyncMaxWait 内仍不成则放弃(交由 RTC 兜底)。
// 计时用 time.Now() 走单调时钟, 不受校时成功那一下拨钟影响。
func (h *Deps) bootTimeSyncInitial(ctx context.Context, servers []string) bool {
	deadline := time.Now().Add(bootSyncMaxWait)
	for attempt := 1; ; attempt++ {
		res, err := timesync.Sync(ctx, servers, 5*time.Second)
		if err == nil {
			log.Info("boot time sync 完成", "server", res.Server, "drift_sec", res.DriftSec, "attempt", attempt)
			return true
		}
		log.Info("boot time sync: 暂未成功(可能无网), 稍后重试", "attempt", attempt, "err", err)
		if time.Now().After(deadline) {
			log.Warn("boot time sync: 超时仍未校时, 放弃(用 RTC 兜底)")
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(bootSyncPollInterval):
		}
	}
}

// guardClock 持续盯防系统钟被固件授时拨歪(zte_topsw_ntp 在入网/换卡时被重新拉起, 把 epoch 设回
// "北京本地时间当 UTC" = 比真实 UTC 快 8h)。注: zte_time_manager 是事件/定时调度器, 不设系统钟。
//
// 以上次 NTP 校准的锚点(真实 UTC + 单调时刻)推算"现在应有的 UTC", 与实际系统钟比对; 系统钟超前
// 阈值以上(识别 +8h 阶跃)就直接 settimeofday 拨回。**只动时钟, 不重启/不禁用 zte_time_manager**
// ——它是恢复出厂多模块握手的参与者, 重启或禁用都会卡死复位。锚点走单调时钟, 不依赖网络, 故离线/
// 换卡也能纠。未校准过(无锚点)则空转。
func (h *Deps) guardClock(ctx context.Context) {
	t := time.NewTicker(clockGuardInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !h.timeCalibrationEnabled() {
				continue // 用户关闭了时间校准, 不纠偏(恢复设备默认时间行为)
			}
			exp, ok := timesync.ExpectedUTC()
			if !ok {
				continue // 还没校准过, 无锚点
			}
			ahead := time.Now().Round(0).Sub(exp) // 纯 wall 比较: 系统钟比应有 UTC 超前多少
			if ahead > clockGuardThreshold {
				if err := timesync.SetClock(exp); err != nil {
					log.Warn("clock-guard 纠正失败", "err", err)
				} else {
					log.Warn("clock-guard: 系统钟被固件拨歪, 已纠回", "ahead_sec", int64(ahead.Seconds()))
				}
			}
		}
	}
}
