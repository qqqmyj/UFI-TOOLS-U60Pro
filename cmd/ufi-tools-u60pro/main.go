package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/acl"
	"github.com/local/ufi-tools-u60pro/internal/api"
	"github.com/local/ufi-tools-u60pro/internal/cellular"
	"github.com/local/ufi-tools-u60pro/internal/config"
	"github.com/local/ufi-tools-u60pro/internal/device"
	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/middleware"
	"github.com/local/ufi-tools-u60pro/internal/plugin"
	"github.com/local/ufi-tools-u60pro/internal/proxy"
	"github.com/local/ufi-tools-u60pro/internal/scheduler"
	"github.com/local/ufi-tools-u60pro/internal/server"
	servicefile "github.com/local/ufi-tools-u60pro/internal/service"
	"github.com/local/ufi-tools-u60pro/internal/shell"
	"github.com/local/ufi-tools-u60pro/internal/sms"
	"github.com/local/ufi-tools-u60pro/internal/smsforward"
	"github.com/local/ufi-tools-u60pro/internal/speedtest"
	"github.com/local/ufi-tools-u60pro/internal/store"
	"github.com/local/ufi-tools-u60pro/internal/timesync"
	"github.com/local/ufi-tools-u60pro/internal/ttyd"
	"github.com/local/ufi-tools-u60pro/internal/ubus"
	"github.com/local/ufi-tools-u60pro/internal/uci"
	"github.com/local/ufi-tools-u60pro/internal/webembed"
)

func main() {
	// 进 mount namespace, 让 daemon 拥有自己的 /sdcard 视图 (持久化到 /data/ufi-tools/sdcard).
	// 必须在任何其他初始化之前: 函数内部成功路径会 syscall.Exec re-exec 自身,
	// 在它之前做的任何 flag.Parse / log init / 打开文件等副作用都会跑两次,
	// 所以这里只能调它和 RunPluginBoot, 不能塞别的东西.
	// 非 linux 平台 (开发机) 是空实现, 详见 namespace_other.go.
	// 注: 这套挂载会占用分区, 可能阻塞官方"恢复出厂"; 由 watchFactoryReset 检测到复位标记后
	// 主动退出释放挂载/占用来配合 (见下方 run())。
	EnterMountNamespace()

	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

// cellularStoreAdapter 适配 store.DB 到 cellular.CellularStore 接口。
type cellularStoreAdapter struct {
	db *store.DB
}

func (a *cellularStoreAdapter) CellularLoadRecent() ([]cellular.Sample, error) {
	samples, err := a.db.CellularLoadRecent()
	if err != nil {
		return nil, err
	}
	out := make([]cellular.Sample, len(samples))
	for i, s := range samples {
		out[i] = cellular.Sample{TS: s.TS, Total: s.Total}
	}
	return out, nil
}

func (a *cellularStoreAdapter) CellularAddRecent(ts int64, total int64) error {
	return a.db.CellularAddRecent(ts, total)
}

func (a *cellularStoreAdapter) CellularTrimRecent(maxCount int) error {
	return a.db.CellularTrimRecent(maxCount)
}

func (a *cellularStoreAdapter) CellularLoadDaily() (map[string]int64, error) {
	return a.db.CellularLoadDaily()
}

func (a *cellularStoreAdapter) CellularSaveDaily(date string, total int64) error {
	return a.db.CellularSaveDaily(date, total)
}

func (a *cellularStoreAdapter) CellularTrimDaily(maxDays int) error {
	return a.db.CellularTrimDaily(maxDays)
}

// deviceInfoAdapter 适配 device.Collector 到 smsforward.DeviceInfoProvider 接口。
type deviceInfoAdapter struct {
	collector *device.Collector
}

func (a *deviceInfoAdapter) GetDeviceInfo() map[string]any {
	info := a.collector.UCIDeviceInfo()
	if info == nil {
		info = map[string]any{}
	} else {
		// 浅拷贝，避免污染 collector 缓存
		cp := make(map[string]any, len(info)+4)
		for k, v := range info {
			cp[k] = v
		}
		info = cp
	}
	// 补电池电流/电压，供短信转发 {{battery-current}}/{{battery-voltage}} 使用
	bat := device.ReadBattery()
	if bat.CurrentUA != 0 {
		info["battery_current_ma"] = fmt.Sprintf("%dmA", bat.CurrentUA/1000)
		info["battery_current_ma_num"] = int64(bat.CurrentUA / 1000)
	}
	if bat.VoltageUV > 0 {
		info["battery_voltage_v"] = fmt.Sprintf("%.2fV", float64(bat.VoltageUV)/1_000_000.0)
		info["battery_voltage_uv"] = int64(bat.VoltageUV)
	}
	if bat.Capacity > 0 {
		if _, ok := info["battery_percent"]; !ok {
			info["battery_percent"] = fmt.Sprintf("%d", bat.Capacity)
		}
	}
	return info
}

func (a *deviceInfoAdapter) GetCPUUsage() float64 {
	totalCPU, _ := device.CPUUsageSnapshot(200 * time.Millisecond)
	return totalCPU
}

func (a *deviceInfoAdapter) GetMemUsage() float64 {
	return device.MemUsagePercent()
}

func (a *deviceInfoAdapter) GetCPUTemperature() float64 {
	_, maxTemp := device.ReadThermalZones()
	if maxTemp > 0 {
		// 转换为摄氏度（千分之一摄氏度 -> 摄氏度）
		return float64(maxTemp) / 1000.0
	}
	return 0
}

func (a *deviceInfoAdapter) GetBatteryTemperature() float64 {
	info := a.collector.UCIDeviceInfo()
	if v, ok := info["battery_temperature"].(string); ok && v != "" {
		var temp float64
		fmt.Sscanf(v, "%f", &temp)
		// 电池温度通常是千分之一摄氏度
		if temp > 1000 {
			return temp / 1000.0
		}
		return temp
	}
	return 0
}

func (a *deviceInfoAdapter) GetUptime() string {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return ""
	}
	var uptimeSeconds float64
	fmt.Sscanf(string(data), "%f", &uptimeSeconds)

	days := int(uptimeSeconds) / 86400
	hours := (int(uptimeSeconds) % 86400) / 3600
	minutes := (int(uptimeSeconds) % 3600) / 60

	if days > 0 {
		return fmt.Sprintf("%d天%d小时%d分钟", days, hours, minutes)
	} else if hours > 0 {
		return fmt.Sprintf("%d小时%d分钟", hours, minutes)
	} else {
		return fmt.Sprintf("%d分钟", minutes)
	}
}

func (a *deviceInfoAdapter) GetAppVersion() string {
	return api.AppVersion
}

// batteryInfoAdapter 适配 device.Collector 到 smsforward.BatteryInfo 接口。
type batteryInfoAdapter struct {
	collector *device.Collector
}

func (a *batteryInfoAdapter) getBatteryInfo() map[string]any {
	return a.collector.UCIDeviceInfo()
}

func (a *batteryInfoAdapter) GetBatteryPercent() int {
	info := a.getBatteryInfo()
	if v, ok := info["battery_percent"].(string); ok {
		var percent int
		fmt.Sscanf(v, "%d", &percent)
		return percent
	}
	return 0
}

func (a *batteryInfoAdapter) GetBatteryChargeState() int {
	// 第一/兜底来源: sysfs status 文本节点 + 充电口 online(见 device.ReadChargeState)。
	if s := device.ReadChargeState(); s != device.ChargeNA {
		return s
	}
	// 再兜底: 旧的 ubus battery_charging(1=充电中)。
	info := a.getBatteryInfo()
	if v, ok := info["battery_charging"].(string); ok {
		lv := strings.ToLower(strings.TrimSpace(v))
		if lv == "1" || lv == "true" || strings.HasPrefix(lv, "charg") {
			return device.ChargeCharging
		}
		return device.ChargeDischarging
	}
	return device.ChargeNA
}

func (a *batteryInfoAdapter) GetBatteryVoltage() int {
	info := a.getBatteryInfo()
	if v, ok := info["battery_voltage"].(string); ok {
		var voltage int
		fmt.Sscanf(v, "%d", &voltage)
		return voltage
	}
	return 0
}

func (a *batteryInfoAdapter) GetBatteryCurrent() int {
	return 0
}

func run() error {
	// service.sh 与主程序一同发布。新版本首次运行（包括 OTA Exec 后）即会
	// 原子替换旧脚本并修正权限，避免持久化旧 PID 导致开机误判服务已启动。
	serviceInstall, serviceInstallErr := servicefile.Install()
	if serviceInstallErr != nil {
		fmt.Fprintf(os.Stderr, "[ufi-tools] service.sh self-repair failed: %v\n", serviceInstallErr)
	} else if serviceInstall.Updated {
		fmt.Fprintf(os.Stderr, "[ufi-tools] embedded service.sh installed: %s\n", serviceInstall.Path)
	}

	// 1. 先加载基础配置（从 JSON 文件，用于获取 DataDir/LogLevel 等启动参数）。
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	log.Init(cfg.LogLevel)

	if err := cfg.EnsureDataDir(); err != nil {
		log.Warn("ensure data dir failed (continuing)", "err", err)
	}

	// 2. 数据库打开前检查恢复出厂状态。确认命中后先清空插件和应用数据，
	//    再重新加载基础配置，确保不会继续使用已打开但已从目录中删除的旧 SQLite 文件。
	resetTracker := newFactoryResetTracker(cfg.DataDir)
	resetDetection, resetStateErr := resetTracker.Startup()
	if resetStateErr != nil {
		log.Warn("初始化恢复出厂检测状态失败", "err", resetStateErr)
	}
	if resetDetection != nil {
		message := "疑似检测到设备曾恢复出厂"
		confirmed := resetDetection.Confidence == factoryResetConfidenceConfirmed
		if confirmed {
			message = "确认检测到设备已完成恢复出厂重启"
		}
		log.Warn(message,
			"confidence", resetDetection.Confidence,
			"reason", resetDetection.Reason,
			"previous_boot_id", resetDetection.PreviousBootID,
			"current_boot_id", resetDetection.CurrentBootID,
			"previous_slot", resetDetection.PreviousBootSlot,
			"current_slot", resetDetection.CurrentBootSlot,
			"missing_sentinels", strings.Join(resetDetection.MissingSentinels, ","),
		)

		if confirmed {
			if err := cleanupAfterConfirmedFactoryReset(cfg.DataDir); err != nil {
				return fmt.Errorf("cleanup data after confirmed factory reset: %w", err)
			}
			cfg, err = config.Load()
			if err != nil {
				return fmt.Errorf("regenerate config after confirmed factory reset: %w", err)
			}
			log.Init(cfg.LogLevel)
			if err := cfg.EnsureDataDir(); err != nil {
				return fmt.Errorf("recreate data dir after confirmed factory reset: %w", err)
			}

			// 清理会移除旧检测状态；重新建立基线，避免本次启动再次把已处理事件当成恢复出厂。
			resetTracker = newFactoryResetTracker(cfg.DataDir)
			if detection, err := resetTracker.Startup(); err != nil {
				return fmt.Errorf("recreate factory reset baseline: %w", err)
			} else if detection != nil {
				return fmt.Errorf("unexpected factory reset detection while recreating baseline: %s", detection.Reason)
			}
			log.Warn("恢复出厂关联数据清理完成，正在使用默认配置重新启动服务",
				"data_dir", cfg.DataDir,
				"plugins_dir", defaultFactoryResetPluginsDir,
			)
		}
	}

	// 恢复确认和数据清理完成后再执行插件开机脚本；被清空的旧插件不会在本次开机继续运行。
	RunPluginBoot()

	// 3. 打开统一 SQLite 数据库。恢复出厂清理后，这里会创建一个全新的数据库。
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("open SQLite store: %w", err)
	}
	defer db.Close()

	// 4. 从 SQLite 加载完整配置（新数据库会写入默认配置）。
	cfg, err = config.LoadFromDB(db.ConfigGet, db.ConfigSet)
	if err != nil {
		return fmt.Errorf("load config from DB: %w", err)
	}

	// 还原 /api/set_log_status 上一次的选择 (持久化在 store key log_status):
	//   "1" → debug 级别, 其它一律 info. 这样 reboot 后开发者菜单里的开关状态对得上行为.
	if v := db.GetDefault("log_status", "0"); v == "1" {
		log.SetLevel("debug")
		log.Info("debug logging restored from store")
	}

	log.Info("ufi-tools-u60pro starting",
		"http_addr", cfg.HTTPAddr,
		"data_dir", cfg.DataDir,
	)

	// 5. 前端资源：始终使用 embed，不依赖本地磁盘文件。
	webfs, err := webembed.FS()
	if err != nil {
		log.Warn("web assets unavailable (embed failed)", "err", err)
	}

	ubusClient := ubus.New(0)
	uciClient := uci.New(0)
	collector := device.New(ubusClient, uciClient)
	smsClient := sms.New(ubusClient)

	// 设备信息提供者适配器
	devInfoProvider := &deviceInfoAdapter{collector: collector}

	fwd, err := smsforward.NewManager(db, ubusClient, devInfoProvider)
	if err != nil {
		return fmt.Errorf("open sms_forward store: %w", err)
	}
	fwd.SetSMSSender(smsClient) // "转发到手机号"通道用设备自身发短信

	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM)
	defer stop()

	runner := &taskActionRunner{collector: collector, sms: smsClient, fwd: fwd}
	sched, err := scheduler.New(db, runner, 0)
	if err != nil {
		return fmt.Errorf("init scheduler: %w", err)
	}
	sched.Start(ctx)

	sms.NewPoller(smsClient, fwd, 0).Start(ctx)

	// 启动电源状态监控
	powerMonitor := smsforward.NewPowerMonitor(fwd, &batteryInfoAdapter{collector: collector}, 30*time.Second)
	powerMonitor.Start(ctx)

	sampler, err := cellular.New(&cellularStoreAdapter{db: db}, collector, 0)
	if err != nil {
		log.Warn("init cellular sampler failed", "err", err)
	} else {
		// 时钟就绪(开机校时完成)且年份合理才采样, 避免开机校时窗口把流量记到错误日期。
		sampler.SetClockReady(func() bool {
			return timesync.ClockReady() && time.Now().Year() >= 2024
		})
		go sampler.Run(ctx.Done())
	}

	// 初始化插件商店(强制启用,无开关)。
	var pluginMgr *plugin.Manager
	pluginServerURL := cfg.PluginServerURL

	// 获取设备信息(也用于派生稳定设备 UUID)
	deviceInfo := collector.UCIDeviceInfo()

	// 设备 UUID: 始终优先用 modem_msn 确定性派生(稳定硬件标识),
	// 设备恢复出厂/刷机/清数据后 UUID 不变, 服务端按 target_uuid 的定向更新推送仍命中同一台设备。
	// 不做向后兼容: 只要 modem_msn 可用就覆盖旧的(随机)值, 旧设备记录由服务端清理逻辑处理。
	// 仅当 modem_msn 暂不可用(调制解调器未就绪)时沿用已持久化值, 再没有才回退随机
	// (下次开机 modem_msn 就绪会被覆盖为稳定值)。
	existingUUID, _ := db.ConfigGet("device_uuid")
	// modem_msn 是稳定 UUID 的来源。开机早期调制解调器可能还没把它写进 uci,
	// 这里短暂重试(最多 ~1.5s)等它就绪, 避免一上来就回退随机/沿用旧值。
	msn := collector.ModemMSN()
	for i := 0; msn == "" && i < 5; i++ {
		time.Sleep(300 * time.Millisecond)
		msn = collector.ModemMSN()
	}
	deviceUUID := plugin.DeviceUUIDFromMSN(msn)
	if deviceUUID == "" {
		if existingUUID != "" {
			deviceUUID = existingUUID
		} else {
			deviceUUID = plugin.GenerateDeviceUUID()
			log.Warn("modem_msn unavailable at boot; device_uuid is a temporary random value until modem is ready")
		}
	}
	if deviceUUID != existingUUID {
		db.ConfigSet("device_uuid", deviceUUID)
		log.Info("device_uuid updated", "uuid", deviceUUID, "stable_from_modem_msn", msn != "")
	}

	deviceModel := "U60Pro"
	if v, ok := deviceInfo["device_model"].(string); ok && v != "" {
		deviceModel = v
	}
	// 上报给服务端用商品友好名(MU5250 → U60Pro),与管理后台展示一致。
	deviceModel = plugin.FriendlyModelName(deviceModel)

	// 固件版本优先级（与 mapper cr_version 链一致）:
	//   (1) 文件层扫描的 ZTE 私有串（BD_CN.../CN_ZTE_...）
	//   (2) uci wa_inner_version
	//   (3) uci software_version
	firmware := device.FirmwareVersion()
	if firmware == "" {
		if v, ok := deviceInfo["wa_inner_version"].(string); ok && v != "" {
			firmware = v
		} else if v, ok := deviceInfo["software_version"].(string); ok && v != "" {
			firmware = v
		}
	}

	// 设备名称：用户昵称，未设置时回落到型号
	deviceName := cfg.Nickname
	if deviceName == "" {
		deviceName = deviceModel
	}

	appVersion := api.AppVersion

	// 创建插件存储
	pluginStore, err := plugin.NewDBStore(db)
	if err != nil {
		log.Warn("init plugin store failed", "err", err)
	} else {
		// 创建插件管理器
		pluginMgr, err = plugin.NewManager(&plugin.Config{
			ServerURL:      pluginServerURL,
			DeviceUUID:     deviceUUID,
			DeviceName:     deviceName,
			DeviceModel:    deviceModel,
			Firmware:       firmware,
			AppVersion:     appVersion,
			HeartbeatInt:   10 * time.Minute,
			UpdateCheckInt: 15 * time.Minute, // 检查要够勤, "空闲N分钟后安装"才有意义(否则发现新版本就要等到下个 24h tick)
			NotifyCheckInt: 10 * time.Minute,
		}, pluginStore)

		if err != nil {
			log.Warn("init plugin manager failed", "err", err)
		} else {
			// 后台静默升级要把固件落到 data 目录,跟前端走 /api/download_update
			// 的目标路径一致 (handlers_ota.go 里 filepath.Join(Cfg.DataDir, "upgrade.bin")).
			pluginMgr.SetDataDir(cfg.DataDir)
			// 启动后台服务
			go pluginMgr.Start(ctx)
			log.Info("plugin store started", "server", pluginServerURL)
		}
	}

	aclMgr := acl.New(ubusClient)

	// ttyd web 终端 (linux/arm64 实际跑, 其它平台只为编译通过).
	//
	// 启动行为按用户决策:
	//   - 默认拉 DefaultPort=1146, 不做端口探测/重试
	//   - 端口被占用直接失败, 通过 /api/ttyd/status 把原因显示给用户
	//   - 用户改密码后 SyncAuth 把 login_token_sha256 同步给 login.sh
	ttydDir := filepath.Join(cfg.DataDir, "ttyd")
	ttydMgr, err := ttyd.New(ttydDir, &ttydLogger{})
	if err != nil {
		log.Warn("ttyd install failed (terminal disabled)", "err", err)
	} else {
		if err := ttydMgr.SyncAuth(cfg.LoginTokenSHA256); err != nil {
			log.Warn("ttyd sync initial auth failed", "err", err)
		}
		// 永久启停: 开发者菜单"禁用 TTYD"会把 ttyd_enabled 置 "0", 设备/程序重启后不再自动拉起。
		// 配置缺省(老设备/从未切换)视为启用, 保持原有默认行为。
		ttydEnabled := true
		if v, _ := db.ConfigGet("ttyd_enabled"); v == "0" || v == "false" {
			ttydEnabled = false
		}
		if !ttydEnabled {
			log.Info("ttyd disabled by config (ttyd_enabled=0), not starting")
		} else if err := ttydMgr.Start(ttyd.DefaultPort); err != nil {
			log.Warn("ttyd start failed (Status.error will surface to UI)", "err", err)
		} else {
			log.Info("ttyd started", "port", ttyd.DefaultPort)
		}
		// 后台静默升级在 syscall.Exec 之前要先停 ttyd, 避免它带着 Setsid 独立活下来
		// 占住端口让新进程拉不起.
		if pluginMgr != nil {
			pluginMgr.SetProcessSupervisor(ttydMgr)
		}
	}

	deps := &api.Deps{
		Cfg:        cfg,
		Store:      db,
		Collector:  collector,
		SMSForward: fwd,
		Scheduler:  sched,
		Speedtest:  speedtest.New(),
		Proxy:      proxy.New(),
		SMS:        smsClient,
		WebFS:      webfs,
		Sampler:    sampler,
		ACL:        aclMgr,
		APN:        &api.ApnHandler{Ubus: ubusClient},
		ADB:        &api.ADBHandler{},
		Plugin:     pluginMgr,
		TTYD:       ttydMgr,
	}

	handler := middleware.Chain(
		api.New(deps),
		middleware.Recover,
		middleware.Log,
		middleware.CORS,
	)

	api.StartRebootScheduler(ctx, db, collector)

	// 开机静默校时: 直接试 NTP, 每 3s 一次, 网络一就绪即命中; 90s 内仍无网则放弃(RTC 兜底)。
	deps.StartBootTimeSync(ctx)

	// 日志定时清除(默认关, 用户在开发者菜单里设置)。
	deps.StartLogCleaner(ctx)

	// 首次运行内置 ZTE 更新屏蔽 hosts(只做一次, 可在开发者菜单永久取消)。
	deps.StartHostsInit(ctx)

	// 进程退出前优雅关 ttyd 子进程, 避免 OpenWrt 端口悬挂.
	if ttydMgr != nil {
		defer func() { _ = ttydMgr.Stop() }()
	}

	// 自动配合官方"恢复出厂"。复位是 zte_topsw_mc 的多模块握手: 每个订阅模块要各自上报"复位完成",
	// 全完成(get_reset_info.success_flag=1)后才写 /tmp/factory_reset_flag 并重启擦写。
	// 实测有时会卡在某模块(如 devui/zte_topsw_led) 迟迟不上报 → flag 永不写出 → 复位失败。
	// watchFactoryReset 轮询 get_reset_info, 卡住就重启该模块放行握手(复刻手动重启 devui 的修法);
	// flag 出现则主动退出释放"有人在用", 让被门槛挡住的复位重启放行。
	watchFactoryReset(ctx, stop, ubusClient, resetTracker)

	srv := server.New(cfg.HTTPAddr, handler)
	return srv.Run(ctx)
}

// watchFactoryReset 后台配合官方恢复出厂:
//  1. 轮询 ubus get_reset_info, 其 detailInfo 列出"还没上报复位完成"的模块; 某模块卡住(连续几轮
//     仍在列)就 /etc/init.d/<module> restart 把它踢一下, 让它重新上报完成、放行握手——复刻用户
//     手动重启 devui 的修法。否则握手不完成, factory_reset_flag 永不写出, 复位就卡死。
//  2. 一旦 factory_reset_flag 出现(握手已完成, 即将擦写重启), 主动取消 ctx 优雅退出, 释放对 /data
//     的占用和"有人在用"信号, 让被固件门槛(check user using, don't reboot)挡住的重启得以放行。
//
// 固件标记可能跨进程启动残留, 故先记基线, 只对"启动后新出现"的标记作出反应。
// 非 Linux 平台这些文件/ubus 都不在, watcher 实际不会动作。
func watchFactoryReset(ctx context.Context, stop func(), ubusClient *ubus.Client, resetTracker *factoryResetTracker) {
	flags := []string{"/tmp/factory_reset_flag", "/etc_rw/factory_reset_flag", "/etc_rw/reset_success_flag"}
	preFlag := make(map[string]bool, len(flags))
	for _, f := range flags {
		if _, err := os.Stat(f); err == nil {
			preFlag[f] = true
		}
	}
	newFlag := func() string {
		for _, f := range flags {
			if !preFlag[f] {
				if _, err := os.Stat(f); err == nil {
					return f
				}
			}
		}
		return ""
	}

	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		stuck := map[string]int{}      // 模块 -> 连续在列轮数
		restarted := map[string]bool{} // 模块 -> 本次复位周期已踢过
		maxN := 0                      // 本周期见过的最大"待上报模块数"
		progressed := false            // 待上报数是否曾下降(=确有复位握手在推进, 而非开机静态列表)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// 1) 握手完成、写出 flag -> 退出让路
				if f := newFlag(); f != "" {
					if err := resetTracker.MarkFirmwareFlag(f); err != nil {
						log.Warn("记录恢复出厂固件标记失败", "flag", f, "err", err)
					}
					log.Warn("检测到恢复出厂标记, 主动退出让出资源以放行复位重启", "flag", f)
					stop()
					return
				}
				// 2) 看复位握手卡在哪些模块上
				res := ubusClient.Call("zwrt_mc.device.manager", "get_reset_info", map[string]any{})
				if ubus.HasError(res) {
					continue
				}
				detail, _ := res["detailInfo"].(string)
				mods := dedupCSV(detail)
				if len(mods) == 0 {
					stuck = map[string]int{}
					restarted = map[string]bool{}
					maxN, progressed = 0, false
					continue
				}
				// 关键: 区分"真有复位在进行" vs "开机静态的全模块列表"。真实复位握手中, 模块会陆续
				// 上报完成, 待上报数从峰值往下降; 开机/空闲时 get_reset_info 返回的是恒定不变的全列表,
				// 永远不下降。只有观察到下降(progressed)才认定握手在进行, 才去踢卡住的模块 —— 否则会
				// 像之前那样每次开机误重启一堆模块(含 zte_time_manager, 把时间又拨回 +8h)。
				switch {
				case len(mods) > maxN:
					maxN = len(mods)
				case len(mods) < maxN:
					if !progressed {
						if err := resetTracker.MarkHandshakeStarted(mods); err != nil {
							log.Warn("记录恢复出厂握手状态失败", "err", err)
						}
						log.Warn("检测到恢复出厂握手正在进行", "pending", strings.Join(mods, ","))
					}
					progressed = true
				}
				if !progressed {
					continue // 列表还没推进过, 可能只是开机静态列表, 不动手
				}
				for _, m := range mods {
					stuck[m]++
					if stuck[m] >= 2 && !restarted[m] {
						restarted[m] = true
						log.Warn("恢复出厂握手卡在模块, 重启它放行", "module", m)
						_, _ = shell.Run(ctx, 8*time.Second, "/etc/init.d/"+m, "restart")
					}
				}
			}
		}
	}()
}

// dedupCSV 把 "a,a,b" 拆成去重去空的 [a b]。
func dedupCSV(s string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// ttydLogger 把 internal/log 适配成 ttyd.Logger 接口, 避免 ttyd 包反向 import api/log.
type ttydLogger struct{}

func (ttydLogger) Info(msg string, kv ...any)  { log.Info("[ttyd] "+msg, kv...) }
func (ttydLogger) Warn(msg string, kv ...any)  { log.Warn("[ttyd] "+msg, kv...) }
func (ttydLogger) Error(msg string, kv ...any) { log.Error("[ttyd] "+msg, kv...) }
