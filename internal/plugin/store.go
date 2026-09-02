package plugin

import (
	"encoding/json"
	"fmt"

	"github.com/local/ufi-tools-u60pro/internal/store"
)

// DBStore 基于 SQLite 的插件存储实现
type DBStore struct {
	db *store.DB
}

// NewDBStore 创建 DBStore
func NewDBStore(db *store.DB) (*DBStore, error) {
	s := &DBStore{db: db}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *DBStore) migrate() error {
	// 使用 store.DB 的底层连接执行迁移
	// 由于 store.DB 没有暴露 db 字段，我们需要通过配置表来实现
	// 或者修改 store.DB 添加 Exec 方法
	// 暂时使用配置表来标记已迁移
	migrated, _ := s.db.ConfigGet("plugin_migrated")
	if migrated == "1" {
		return nil
	}

	// 表已经在 store.DB 的 migrate 中创建，这里只需要标记
	return s.db.ConfigSet("plugin_migrated", "1")
}

// GetToken 获取设备令牌
func (s *DBStore) GetToken() (string, error) {
	token, _ := s.db.ConfigGet("plugin_device_token")
	return token, nil
}

// SetToken 保存设备令牌
func (s *DBStore) SetToken(token string) error {
	return s.db.ConfigSet("plugin_device_token", token)
}

// ListInstalledPlugins 列出已安装插件
func (s *DBStore) ListInstalledPlugins() ([]InstalledPlugin, error) {
	// 从配置中读取已安装插件列表（JSON 格式）
	data, _ := s.db.ConfigGet("plugin_installed_list")
	if data == "" {
		return []InstalledPlugin{}, nil
	}

	var plugins []InstalledPlugin
	if err := json.Unmarshal([]byte(data), &plugins); err != nil {
		return nil, err
	}
	return plugins, nil
}

// SavePlugin 保存插件信息
func (s *DBStore) SavePlugin(name, version, path string) error {
	plugins, err := s.ListInstalledPlugins()
	if err != nil {
		return err
	}

	// 查找是否已存在
	found := false
	for i := range plugins {
		if plugins[i].Name == name {
			plugins[i].Version = version
			plugins[i].Path = path
			found = true
			break
		}
	}

	if !found {
		plugins = append(plugins, InstalledPlugin{
			Name:    name,
			Version: version,
			Path:    path,
		})
	}

	data, err := json.Marshal(plugins)
	if err != nil {
		return err
	}

	return s.db.ConfigSet("plugin_installed_list", string(data))
}

// DeletePlugin 删除插件
func (s *DBStore) DeletePlugin(name string) error {
	plugins, err := s.ListInstalledPlugins()
	if err != nil {
		return err
	}

	newPlugins := make([]InstalledPlugin, 0, len(plugins))
	for _, p := range plugins {
		if p.Name != name {
			newPlugins = append(newPlugins, p)
		}
	}

	data, err := json.Marshal(newPlugins)
	if err != nil {
		return err
	}

	return s.db.ConfigSet("plugin_installed_list", string(data))
}

// SaveNotification 保存单条通知
func (s *DBStore) SaveNotification(notification *Notification) error {
	data, err := json.Marshal(notification)
	if err != nil {
		return err
	}
	return s.db.ConfigSet("plugin_notification", string(data))
}

// GetUnreadNotifications 获取未读通知
func (s *DBStore) GetUnreadNotifications() ([]Notification, error) {
	data, _ := s.db.ConfigGet("plugin_notification")
	if data == "" {
		return []Notification{}, nil
	}

	var notification Notification
	if err := json.Unmarshal([]byte(data), &notification); err != nil {
		return nil, err
	}

	return []Notification{notification}, nil
}

// DeleteNotification 清空本地缓存的通知。
// 通常在 MarkNotificationRead 远端写入成功之后调用。
func (s *DBStore) DeleteNotification() error {
	return s.db.ConfigSet("plugin_notification", "")
}

// SetDismissedNotificationID 记录用户最近一次主动 dismiss 的通知 ID。
// 设计这个的原因是: 远端服务端可能在收到 mark-read 后没有真正落地已读状态,
// 下次拉取仍然返回同一条 has_read_message=false 的通知。
// 加一层本地"我点过这个 ID"的兜底, GetNotifications 拿到同 ID 直接当无未读处理。
func (s *DBStore) SetDismissedNotificationID(id int) error {
	return s.db.ConfigSet("plugin_notification_dismissed_id", fmt.Sprintf("%d", id))
}

// GetDismissedNotificationID 读取上次 dismiss 的通知 ID;无记录返回 0。
func (s *DBStore) GetDismissedNotificationID() (int, error) {
	raw, _ := s.db.ConfigGet("plugin_notification_dismissed_id")
	if raw == "" {
		return 0, nil
	}
	var id int
	if _, err := fmt.Sscanf(raw, "%d", &id); err != nil {
		return 0, err
	}
	return id, nil
}

// --- 后台自动升级配置 ---

// 后台自动升级的默认值. 未持久化时按这两个值用.
// 默认开启 + 15 分钟无操作即可装, 跟设计文档对齐.
const (
	defaultAutoUpdateEnabled = true
	defaultAutoUpdateIdleMin = 15
)

// GetAutoUpdateEnabled 返回自动升级开关.
// 未持久化时返回默认值(true).
func (s *DBStore) GetAutoUpdateEnabled() bool {
	raw, _ := s.db.ConfigGet("auto_update_enabled")
	if raw == "" {
		return defaultAutoUpdateEnabled
	}
	return raw == "1"
}

func (s *DBStore) SetAutoUpdateEnabled(v bool) error {
	val := "0"
	if v {
		val = "1"
	}
	return s.db.ConfigSet("auto_update_enabled", val)
}

// GetAutoUpdateIdleMin 返回"下载完成后等多少分钟无活动再装"的阈值.
// 未持久化或非法值时回退到默认 15.
func (s *DBStore) GetAutoUpdateIdleMin() int {
	raw, _ := s.db.ConfigGet("auto_update_idle_min")
	if raw == "" {
		return defaultAutoUpdateIdleMin
	}
	var n int
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n <= 0 {
		return defaultAutoUpdateIdleMin
	}
	return n
}

func (s *DBStore) SetAutoUpdateIdleMin(n int) error {
	if n <= 0 {
		n = defaultAutoUpdateIdleMin
	}
	return s.db.ConfigSet("auto_update_idle_min", fmt.Sprintf("%d", n))
}

// GetLastAttemptedVersion 返回最近一次自动升级尝试过的版本号(无论成败).
// 用于去重: 同一版本失败后不应该反复重试浪费带宽.
func (s *DBStore) GetLastAttemptedVersion() string {
	v, _ := s.db.ConfigGet("auto_update_last_attempted")
	return v
}

func (s *DBStore) SetLastAttemptedVersion(v string) error {
	return s.db.ConfigSet("auto_update_last_attempted", v)
}

// GetLastInstalledVersion 返回最近一次自动升级成功装上的版本号.
// 用于冷却兜底: 进程刚自重启后, 当前版本应该 == last_installed, 短时间内不应再升.
func (s *DBStore) GetLastInstalledVersion() string {
	v, _ := s.db.ConfigGet("auto_update_last_installed")
	return v
}

func (s *DBStore) SetLastInstalledVersion(v string) error {
	return s.db.ConfigSet("auto_update_last_installed", v)
}
