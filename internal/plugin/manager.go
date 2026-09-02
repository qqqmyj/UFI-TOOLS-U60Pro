// Package plugin 插件商店后台服务
package plugin

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/util"
)

// 注: 这里用 math/rand v1 (Int63n) 而不是 math/rand/v2 (Int64N), 是因为项目用了
// cross-file-obfuscator 做发布构建, 该工具按导入路径末段 "v2" 推断包名,
// 把 import 别名改成了 pXXX 但没改 rand. 的引用, 触发编译错误.
// v1 的全局函数从 Go 1.20 起自动安全 seed, 用作非加密抖动完全够用.

// heartbeatJitter 是心跳间隔的随机抖动上限。
// 多设备同时上线时,固定间隔会形成"尖峰",叠加 5 分钟内的随机抖动后请求被打散,
// 服务端 QPS 曲线变平,也避免被反爬误判为机器人流量。
const heartbeatJitter = 5 * time.Minute

// deviceModelAlias 将设备 SoC 内部代号映射为对外商品友好名,
// 与 internal/smsforward/manager.go 中的映射保持一致。
var deviceModelAlias = map[string]string{
	"MU5250": "U60Pro",
}

// FriendlyModelName 将原始型号(如 MU5250)转换为商品友好名(如 U60Pro)。
// 无映射时原样返回;空串返回空串。
func FriendlyModelName(model string) string {
	if model == "" {
		return ""
	}
	key := strings.ToUpper(strings.TrimSpace(model))
	if alias, ok := deviceModelAlias[key]; ok {
		return alias
	}
	return strings.TrimSpace(model)
}

// notifyCacheTTL 是前端 GET /api/plugin/notifications 触发的远端拉取防抖窗口。
// 窗口内多次请求只打一次远端,失败/边缘情况会回退到本地 DB。
const notifyCacheTTL = 30 * time.Second

// ProcessSupervisor 是 ttyd 等子进程的最小化抽象.
// 自动升级在 syscall.Exec 之前需要把 ttyd 等长生命周期子进程先停掉,
// 否则它带着 Setsid 独立活下来, 新进程起来后端口仍被占用.
// 用接口而不是直接 import internal/ttyd, 是为了避免 plugin -> ttyd 的不必要依赖,
// 也让单元测试好替身.
type ProcessSupervisor interface {
	Stop() error
}

// Manager 插件商店管理器
type Manager struct {
	client       *Client
	store        Store
	deviceUUID   string
	deviceName   string
	deviceModel  string
	firmware     string
	appVersion   string
	heartbeatInt time.Duration
	updateInt    time.Duration
	notifyInt    time.Duration
	dataDir      string
	ttyd         ProcessSupervisor

	// bootTime 是进程启动时刻, 自动升级用它做"启动后冷却"判断,
	// 避免装失败 → 自重启 → 又装 → 又失败的死循环.
	bootTime time.Time

	// 前端读取通知时的内存级防抖。GetNotifications 是 web handler 入口,
	// 用户连续刷新 / 多 tab 时会高频触发,这里只让 30 秒内首次请求打远端。
	notifyCacheMu   sync.Mutex
	notifyCacheTime time.Time
	notifyCacheData []Notification
}

// SetProcessSupervisor 在 NewManager 之后注入 ttyd 引用.
// 单独设置而不是构造参数, 是因为 ttyd Manager 可能在 plugin Manager 之后才初始化,
// 或在某些构建里根本不存在 (nil 表示跳过 Stop 调用).
func (m *Manager) SetProcessSupervisor(s ProcessSupervisor) {
	m.ttyd = s
}

// SetDataDir 在 NewManager 之后告诉 Manager 升级包要落在哪个目录,
// 跟 cfg.DataDir 对齐. 单独设置避免 plugin.Config 与 api.Config 耦合.
func (m *Manager) SetDataDir(dir string) {
	m.dataDir = dir
}

// Store 本地存储接口
type Store interface {
	// Token 管理
	GetToken() (string, error)
	SetToken(token string) error

	// 插件管理
	ListInstalledPlugins() ([]InstalledPlugin, error)
	SavePlugin(name, version, path string) error
	DeletePlugin(name string) error

	// 通知管理
	SaveNotification(notification *Notification) error
	GetUnreadNotifications() ([]Notification, error)
	DeleteNotification() error
	// dismiss 状态:用户主动点过"不再显示"的通知 ID。
	// 远端服务端不靠谱时本地兜底,避免同一条 ID 反复刷出来。
	SetDismissedNotificationID(id int) error
	GetDismissedNotificationID() (int, error)

	// --- 后台自动升级配置 ---
	// 持久化到本地 KV,设备重启后保持.
	// enabled / idleMin 由用户在开发者菜单切换;
	// last_attempted / last_installed 由自动升级流程内部写入,做去重 + 冷却兜底.
	GetAutoUpdateEnabled() bool
	SetAutoUpdateEnabled(bool) error
	GetAutoUpdateIdleMin() int
	SetAutoUpdateIdleMin(int) error
	GetLastAttemptedVersion() string
	SetLastAttemptedVersion(string) error
	GetLastInstalledVersion() string
	SetLastInstalledVersion(string) error
}

// InstalledPlugin 已安装的插件
type InstalledPlugin struct {
	Name    string
	Version string
	Path    string
}

// Config 插件商店配置
type Config struct {
	ServerURL      string        // 服务器地址
	DeviceUUID     string        // 设备唯一标识
	DeviceName     string        // 设备名称
	DeviceModel    string        // 设备型号
	Firmware       string        // 固件版本
	AppVersion     string        // 应用版本
	HeartbeatInt   time.Duration // 心跳基线间隔（默认 10 分钟，实际每次 +rand(0,5min) 抖动）
	UpdateCheckInt time.Duration // 更新检查间隔（默认 24 小时）
	NotifyCheckInt time.Duration // 通知检查间隔（默认 10 分钟）
}

// NewManager 创建插件商店管理器
func NewManager(cfg *Config, store Store) (*Manager, error) {
	if cfg.HeartbeatInt == 0 {
		cfg.HeartbeatInt = 10 * time.Minute
	}
	if cfg.UpdateCheckInt == 0 {
		// 15min: 让"发现新版本"的延迟小于用户设的空闲安装窗口, 否则该设置形同虚设.
		cfg.UpdateCheckInt = 15 * time.Minute
	}
	if cfg.NotifyCheckInt == 0 {
		cfg.NotifyCheckInt = 10 * time.Minute
	}

	// 从存储中获取 token
	token, _ := store.GetToken()

	client := NewClient(cfg.ServerURL, cfg.DeviceUUID, token)
	client.SetDeviceInfo(cfg.DeviceName, cfg.DeviceModel, cfg.Firmware)

	return &Manager{
		client:       client,
		store:        store,
		deviceUUID:   cfg.DeviceUUID,
		deviceName:   cfg.DeviceName,
		deviceModel:  cfg.DeviceModel,
		firmware:     cfg.Firmware,
		appVersion:   cfg.AppVersion,
		heartbeatInt: cfg.HeartbeatInt,
		updateInt:    cfg.UpdateCheckInt,
		notifyInt:    cfg.NotifyCheckInt,
		bootTime:     time.Now(),
	}, nil
}

// Start 启动后台服务
func (m *Manager) Start(ctx context.Context) {
	// 立即执行一次注册/心跳
	m.doHeartbeat()

	// 心跳定时器: 每次 fire 后用 nextHeartbeatInterval() 重排,
	// 实现"基线 + 随机抖动"的非固定间隔,减轻服务端尖峰压力.
	heartbeatTimer := time.NewTimer(m.nextHeartbeatInterval())
	defer heartbeatTimer.Stop()

	// 更新检查间隔 = "空闲 N 分钟后安装" 设置(idle_window_min): 用户设几分钟, 就几分钟查一次,
	// 一个旋钮控制全部, 不再有隐藏的固定周期. 用每轮重读设置的 Timer(而非固定 Ticker),
	// 用户在 UI 改了 idle_window_min, 下一轮即生效. (m.updateInt 默认值不再驱动周期, 仅作历史保留.)
	// 注意: 这只决定"多久发现一次", 真正自动安装仍受 30min 启动冷却约束; 想立即装用 UI 的"立即检查更新".
	updateInterval := func() time.Duration {
		n := m.store.GetAutoUpdateIdleMin()
		if n < 1 {
			n = 1
		}
		return time.Duration(n) * time.Minute
	}
	updateTimer := time.NewTimer(updateInterval())
	defer updateTimer.Stop()

	// 启动通知检查定时器
	notifyTicker := time.NewTicker(m.notifyInt)
	defer notifyTicker.Stop()

	// 首次检查通知
	go m.checkNotifications()

	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeatTimer.C:
			m.doHeartbeat()
			heartbeatTimer.Reset(m.nextHeartbeatInterval())
		case <-updateTimer.C:
			m.checkUpdates()
			updateTimer.Reset(updateInterval()) // 跟随当前 idle_window_min, 改了下轮生效
		case <-notifyTicker.C:
			m.checkNotifications()
		}
	}
}

// nextHeartbeatInterval 返回下次心跳的等待时长。
// 基线 m.heartbeatInt 加上 [0, heartbeatJitter) 的随机抖动;
// 多台设备同时刻上线时,抖动把请求打散,服务端不会被周期性尖峰打到.
func (m *Manager) nextHeartbeatInterval() time.Duration {
	return m.heartbeatInt + time.Duration(rand.Int63n(int64(heartbeatJitter)))
}

// AutoUpdateEnabled 暴露给 web handler 用.
func (m *Manager) AutoUpdateEnabled() bool {
	return m.store.GetAutoUpdateEnabled()
}

// SetAutoUpdateEnabled 暴露给 web handler 用.
func (m *Manager) SetAutoUpdateEnabled(v bool) error {
	return m.store.SetAutoUpdateEnabled(v)
}

// AutoUpdateIdleMin 暴露给 web handler 用.
func (m *Manager) AutoUpdateIdleMin() int {
	return m.store.GetAutoUpdateIdleMin()
}

// SetAutoUpdateIdleMin 暴露给 web handler 用.
func (m *Manager) SetAutoUpdateIdleMin(n int) error {
	return m.store.SetAutoUpdateIdleMin(n)
}

// LastAttemptedVersion 暴露给 web handler 用.
func (m *Manager) LastAttemptedVersion() string {
	return m.store.GetLastAttemptedVersion()
}

// LastInstalledVersion 暴露给 web handler 用.
func (m *Manager) LastInstalledVersion() string {
	return m.store.GetLastInstalledVersion()
}

// doHeartbeat 执行心跳上报。
// 字段对齐《设备对接API文档》POST /api/v1/devices/report，
// 服务端按 uuid upsert 并自动更新最后在线时间。
func (m *Manager) doHeartbeat() {
	// 首次启动(或本地无 token)必须先 register 换取 X-Device-Token。
	// 否则 report / 通知 / 更新都会被服务端 401 拒绝(report 本身不发 token, 只有 register 发)。
	// 已有 token 则跳过——register 会轮换 token, 不能每次心跳都调。
	if m.client.Token() == "" {
		if err := m.registerDevice(); err != nil {
			log.Printf("[plugin] register failed (will retry next heartbeat): %v", err)
			return
		}
	}

	req := &DeviceReportRequest{
		UUID:       m.deviceUUID,
		DeviceName: m.deviceName,
		AppVer:     m.appVersion,
		Firmware:   m.firmware,
		Model:      m.deviceModel,
	}

	resp, err := m.client.ReportDevice(req)
	if err != nil {
		// token 失效: 清掉本地 token, 下次心跳重新 register 轮换(契约第 2 节 401 处理)。
		if errors.Is(err, ErrUnauthorized) {
			m.client.SetToken("")
			if e := m.store.SetToken(""); e != nil {
				log.Printf("[plugin] clear token failed: %v", e)
			}
			log.Printf("[plugin] report unauthorized, will re-register next heartbeat")
			return
		}
		log.Printf("[plugin] heartbeat failed: %v", err)
		return
	}

	// 兼容: 若服务端在 report 响应里仍带 token, 顺手保存
	// (新契约下 report 不发 token, 此分支为 no-op)。
	if resp.Token != "" {
		if err := m.store.SetToken(resp.Token); err != nil {
			log.Printf("[plugin] save token failed: %v", err)
		} else {
			m.client.SetToken(resp.Token)
		}
	}
}

// registerDevice 首次注册换取 X-Device-Token 并持久化。
func (m *Manager) registerDevice() error {
	token, err := m.client.Register()
	if err != nil {
		return err
	}
	if token == "" {
		return errors.New("register: server returned empty token")
	}
	if err := m.store.SetToken(token); err != nil {
		log.Printf("[plugin] save token failed: %v", err)
	} else {
		log.Printf("[plugin] device registered, token saved")
	}
	return nil
}

// DownloadPlugin 下载插件文件（必须使用 public_name）
func (m *Manager) DownloadPlugin(publicName string) ([]byte, string, error) {
	return m.client.DownloadPlugin(publicName)
}

// DownloadUpdateByName 通过名称下载更新包
func (m *Manager) DownloadUpdateByName(name string) ([]byte, string, error) {
	return m.client.DownloadUpdateByName(name)
}

// DownloadUpdateByPath 通过签名路径下载更新包
func (m *Manager) DownloadUpdateByPath(path string) ([]byte, string, error) {
	return m.client.DownloadUpdateByPath(path)
}

// GetServerURL 获取服务器地址
func (m *Manager) GetServerURL() string {
	return m.client.GetBaseURL()
}

// DeviceUUID 返回当前设备 UUID(供开发者菜单显示/复制)。
func (m *Manager) DeviceUUID() string {
	return m.deviceUUID
}

// IsRegistered 报告设备是否已拿到中央服务器令牌(即注册是否成功, 能否正常上报)。
func (m *Manager) IsRegistered() bool {
	return m.client.Token() != ""
}

// ── /api/plugin/* 纯透传代理 ──
// 把中央服务器响应(状态码/Content-Type/Body)原样回给本地调用方, 不做结构改写.
// 路径与设备信息在 client 内构造(client 持有 deviceUUID/deviceModel).

func (m *Manager) ProxyNotifications() (int, string, []byte, error) {
	return m.client.ProxyNotifications()
}

func (m *Manager) ProxyNotificationRead() (int, string, []byte, error) {
	return m.client.ProxyNotificationRead()
}

func (m *Manager) ProxyCheckUpdate() (int, string, []byte, error) {
	return m.client.ProxyCheckUpdate()
}

func (m *Manager) ProxyChangelog() (int, string, []byte, error) {
	return m.client.ProxyChangelog()
}

// checkUpdates 检查更新（按设备型号过滤，API 文档第 7 节）
//
// 拿到新版本后会尝试触发后台静默升级 (tryAutoUpdate),
// 实际是否真升取决于一连串守卫: 用户开关 / 启动冷却 / 同版本去重 /
// 与前端互斥 / 等用户空闲. 任意一关失败就静默 return,下次 tick 再来.
func (m *Manager) checkUpdates() {
	updates, err := m.client.GetUpdates()
	if err != nil {
		log.Printf("[plugin] check updates failed: %v", err)
		return
	}

	if len(updates) > 0 {
		latest := updates[0]
		log.Printf("[plugin] new update available: %s (force=%v)", latest.Version, latest.ForceUpdate)
		// 静默升级编排见 autoupdate.go.
		// 用独立 goroutine: tryAutoUpdate 内部会阻塞等下载和空闲窗口,
		// 不能卡住 Start 的主 select 循环.
		go m.tryAutoUpdate(&latest, false)
	}
}

// CheckUpdateNow 立即向服务器查一次更新(供开发者菜单"立即检查更新"手动触发 + 诊断)。
// 返回结构化结果: 当前版本 / 最新版本 / 是否可更新 / 服务器是否可达 / 错误。
// 若发现更新版本, 在后台触发一次 tryAutoUpdate(manual=true, 跳过启动冷却与去重);
// 是否真装仍取决于用户开关(关闭且非 force 不装)与空闲窗口。
func (m *Manager) CheckUpdateNow() map[string]any {
	out := map[string]any{
		"current_version":  m.appVersion,
		"server_reachable": true,
		"has_update":       false,
	}
	updates, err := m.client.GetUpdates()
	if err != nil {
		out["server_reachable"] = false
		out["error"] = err.Error()
		return out
	}
	if len(updates) == 0 {
		return out
	}
	latest := updates[0]
	out["latest_version"] = latest.Version
	out["force"] = latest.ForceUpdate
	if isNewerVersion(latest.Version, m.appVersion) {
		out["has_update"] = true
		go m.tryAutoUpdate(&latest, true)
	}
	return out
}

// checkNotifications 检查通知
func (m *Manager) checkNotifications() {
	notification, err := m.client.GetNotifications()
	if err != nil {
		log.Printf("[plugin] check notifications failed: %v", err)
		return
	}

	if notification != nil {
		if err := m.store.SaveNotification(notification); err != nil {
			log.Printf("[plugin] save notification failed: %v", err)
		} else {
			log.Printf("[plugin] new notification: %s", notification.Title)
		}
	}
}

// GetPlugins 获取插件列表
func (m *Manager) GetPlugins(pluginType, search string) ([]Plugin, error) {
	return m.client.GetPlugins(pluginType, search)
}

// InstallPlugin 安装插件（publicName 为插件公开下载名，如 "12.lua"）
func (m *Manager) InstallPlugin(publicName, installDir string) error {
	// 1. 使用 public_name 下载插件
	data, filename, err := m.client.DownloadPlugin(publicName)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}

	// 2. 保存到本地
	if err := os.MkdirAll(installDir, 0755); err != nil {
		return fmt.Errorf("mkdir failed: %w", err)
	}

	pluginPath := filepath.Join(installDir, filename)
	if err := os.WriteFile(pluginPath, data, 0644); err != nil {
		return fmt.Errorf("write file failed: %w", err)
	}

	// 3. 计算 MD5 校验（可选）
	hash := md5.Sum(data)
	log.Printf("[plugin] installed %s, md5=%x", publicName, hash)

	// 4. 保存到数据库
	version := "unknown" // 从插件元数据提取
	if err := m.store.SavePlugin(publicName, version, pluginPath); err != nil {
		return fmt.Errorf("save to db failed: %w", err)
	}

	return nil
}

// UninstallPlugin 卸载插件
func (m *Manager) UninstallPlugin(name string) error {
	// 1. 从数据库获取插件信息
	installed, err := m.store.ListInstalledPlugins()
	if err != nil {
		return fmt.Errorf("list plugins failed: %w", err)
	}

	var plugin *InstalledPlugin
	for _, p := range installed {
		if p.Name == name {
			plugin = &p
			break
		}
	}

	if plugin == nil {
		return fmt.Errorf("plugin not found: %s", name)
	}

	// 2. 删除文件
	if err := os.Remove(plugin.Path); err != nil && !os.IsNotExist(err) {
		log.Printf("[plugin] remove file failed: %v", err)
	}

	// 3. 从数据库删除
	if err := m.store.DeletePlugin(name); err != nil {
		return fmt.Errorf("delete from db failed: %w", err)
	}

	return nil
}

// LikePlugin 为插件点赞
func (m *Manager) LikePlugin(name string) error {
	return m.client.LikePlugin(name)
}

// GetNotifications 获取通知列表。
//
// 流程:
//  1. 命中 30s 内存缓存 → 直接返回
//  2. 拉远端服务端:
//     - 远端说"无未读 / 已读" → 顺手清本地 DB,返回空
//     - 远端返回通知 → 写回本地 DB(让后台 ticker / 离线场景的一致性也跟上),返回结果
//  3. 远端调用失败 → 回退到本地 DB 缓存,避免服务端临时挂掉时前端啥也看不到
//
// 这样修改后,服务端通知改动最多 30 秒后可见,而不再依赖 10 分钟 ticker。
func (m *Manager) GetNotifications() ([]Notification, error) {
	m.notifyCacheMu.Lock()
	if time.Since(m.notifyCacheTime) < notifyCacheTTL {
		out := append([]Notification(nil), m.notifyCacheData...)
		m.notifyCacheMu.Unlock()
		return out, nil
	}
	m.notifyCacheMu.Unlock()

	fresh, err := m.client.GetNotifications()
	if err != nil {
		// 远端失败: 回退到本地兜底, 不更新缓存时间(下次还要再试)
		log.Printf("[plugin] live fetch notifications failed, fallback to local: %v", err)
		return m.store.GetUnreadNotifications()
	}

	// 本地兜底: 用户已经 dismiss 过这条 ID 的通知, 远端无论怎么报都当无未读处理。
	// 避免远端服务端没真正落地 has_read_message=true 时, 同一条永远刷不掉。
	if fresh != nil {
		dismissedID, _ := m.store.GetDismissedNotificationID()
		if dismissedID > 0 && fresh.ID == dismissedID {
			fresh = nil
		}
	}

	var result []Notification
	if fresh == nil {
		// 远端/本地任一确认"无未读" → 清本地缓存 + 返回空列表
		if err := m.store.DeleteNotification(); err != nil {
			log.Printf("[plugin] clear stale local notification failed: %v", err)
		}
		result = []Notification{}
	} else {
		if err := m.store.SaveNotification(fresh); err != nil {
			log.Printf("[plugin] save fresh notification failed: %v", err)
		}
		result = []Notification{*fresh}
	}

	m.notifyCacheMu.Lock()
	m.notifyCacheTime = time.Now()
	m.notifyCacheData = result
	m.notifyCacheMu.Unlock()
	return result, nil
}

// invalidateNotifyCache 让下次 GetNotifications 必定打远端。
// MarkNotificationRead 之后调用,避免点了已读还在 30s 缓存里。
func (m *Manager) invalidateNotifyCache() {
	m.notifyCacheMu.Lock()
	m.notifyCacheTime = time.Time{}
	m.notifyCacheData = nil
	m.notifyCacheMu.Unlock()
}

// GetInstalledPlugins 获取已安装插件列表
func (m *Manager) GetInstalledPlugins() ([]InstalledPlugin, error) {
	return m.store.ListInstalledPlugins()
}

// MarkNotificationRead 标记通知为已读。
//
// 三件事按顺序做:
//  1. 同步到远端服务端 —— 让其他设备也看到已读
//  2. 取出本地缓存里这条通知的 ID, 写到 dismissed_id 字段。
//     远端可能拖延落地或者根本忘记持久化, GetNotifications 拿到同 ID 时本地兜底跳过。
//  3. 清本地 + 失效 30s 内存缓存,避免点了已读还从缓存里冒出来。
func (m *Manager) MarkNotificationRead() error {
	if err := m.client.MarkNotificationRead(); err != nil {
		return err
	}
	// 拿到当前本地缓存的 ID, 写进 dismissed_id; 即便远端忘了, 我们也会本地兜底
	if local, _ := m.store.GetUnreadNotifications(); len(local) > 0 && local[0].ID > 0 {
		if err := m.store.SetDismissedNotificationID(local[0].ID); err != nil {
			log.Printf("[plugin] save dismissed notification id failed: %v", err)
		}
	}
	if err := m.store.DeleteNotification(); err != nil {
		log.Printf("[plugin] clear local notification failed: %v", err)
	}
	m.invalidateNotifyCache()
	return nil
}

// GetAnnouncement 获取公告
func (m *Manager) GetAnnouncement() (*SiteAnnouncement, error) {
	return m.client.GetAnnouncement()
}

// GetStats 获取统计信息
func (m *Manager) GetStats() (*SiteStats, error) {
	return m.client.GetSiteStats()
}

// GetChangelog 获取更新日志
func (m *Manager) GetChangelog() (string, error) {
	return m.client.GetChangelog()
}

// CheckUpdate 手动检查更新
func (m *Manager) CheckUpdate() ([]Update, error) {
	return m.client.GetUpdates()
}

// DownloadUpdate 下载更新包
func (m *Manager) DownloadUpdate(id int, savePath string) error {
	data, filename, err := m.client.DownloadUpdate(id)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}

	// 保存到指定路径
	if savePath == "" {
		savePath = filename
	}

	if err := os.WriteFile(savePath, data, 0644); err != nil {
		return fmt.Errorf("write file failed: %w", err)
	}

	log.Printf("[plugin] update downloaded: %s", savePath)
	return nil
}

// GenerateDeviceUUID 生成随机设备 UUID(回退用; 优先用 DeviceUUIDFromMSN 派生稳定 UUID)。
func GenerateDeviceUUID() string {
	return util.NewUUID()
}

// DeviceUUIDFromMSN 由 modem_msn(调制解调器序列号, 稳定硬件标识)确定性派生设备 UUID。
// 同一 modem_msn 永远得到同一 UUID —— 设备恢复出厂/刷机/清数据后 UUID 不变,
// 服务端按 target_uuid 的定向更新推送在重装后依旧命中同一台设备。
// msn 去空白后为空(如开机时调制解调器尚未就绪)返回 "", 交由调用方回退随机 UUID。
func DeviceUUIDFromMSN(msn string) string {
	msn = strings.TrimSpace(msn)
	if msn == "" {
		return ""
	}
	// 带字段名命名空间: 既避免与其它硬件 ID 数值碰撞, 也表明派生来源。
	return util.DeterministicUUID("ufi-device:modem_msn:" + msn)
}
