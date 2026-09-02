// Package config 加载并保存 UFI-TOOLS-U60Pro 运行配置。
//
// 配置来源优先级：环境变量 > 配置文件 > 内置默认值。
// 文件路径可通过环境变量 UFI_TOOLS_CONFIG 覆盖，默认 /data/ufi-tools/config.json。
// 任意字段缺失时回退到默认值；首次启动自动落地一个空配置。
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

// Config 是运行期可用的全部应用配置。
type Config struct {
	// HTTPAddr 是 HTTP 服务监听地址（含端口）。
	HTTPAddr string `json:"http_addr"`

	// WebDir 是静态前端资源目录。
	WebDir string `json:"web_dir"`

	// DataDir 是可写持久化目录（上传、主题、UUID、定时任务等）。
	DataDir string `json:"data_dir"`

	// LoginTokenEnabled 是否启用密码校验。
	LoginTokenEnabled bool `json:"login_token_enabled"`

	// LoginTokenSHA256 是已存储的密码 sha256-hex（小写）。
	LoginTokenSHA256 string `json:"login_token_sha256"`

	// SignSecret 是请求签名使用的 HMAC 密钥（与 UFI-TOOLS 前端固定值保持一致）。
	SignSecret string `json:"sign_secret"`

	// SignClockSkewSeconds 是允许的 kano-t 时间偏差秒数；0 表示不做时间窗校验。
	SignClockSkewSeconds int64 `json:"sign_clock_skew_seconds"`

	// LogLevel: debug / info / warn / error。
	LogLevel string `json:"log_level"`

	// Nickname 是设备昵称（前端显示用）。
	Nickname string `json:"nickname"`

	// ResServerURL 是 OTA/插件资源服务器（alist）。
	ResServerURL string `json:"res_server_url"`

	// PluginServerURL 是插件商店服务器地址。
	PluginServerURL string `json:"plugin_server_url"`

	// DeviceToken 是系统预设身份口令（设备级密钥），首次启动自动生成。
	// 前端必须同时提供此 Token 和用户密码才能通过认证。
	DeviceToken string `json:"device_token"`

	// path 记录加载时的文件路径，便于 Save() 回写。
	path string `json:"-"`

	// useDB 标记是否使用 SQLite 存储。
	useDB bool `json:"-"`

	// getFn 从 SQLite 读取配置。
	getFn func(string) (string, bool) `json:"-"`

	// setFn 写入配置到 SQLite。
	setFn func(string, string) error `json:"-"`
}

const (
	defaultHTTPAddr     = "0.0.0.0:2333"
	defaultSignSecret   = "minikano_kOyXz0Ciz4V7wR0IeKmJFYFQ20jd"
	defaultResServer    = ""                           // 默认为空，需用户自行配置
	defaultPluginServer = "https://ufitools.ikuns.top" // 插件商店默认服务器
	defaultLogLevel     = "info"
	// DefaultLoginTokenSHA256 是 sha256("admin")（小写 hex），
	// 与 UFI-TOOLS 原默认弱口令保持一致。前端登录时输入 "admin" 即可。
	DefaultLoginTokenSHA256 = "8c6976e5b5410415bde908bd4dee15dfb167a9c873fc4bb8a81f6f2ab448a918"

	envConfigPath        = "UFI_TOOLS_CONFIG"
	envWebDir            = "UFI_TOOLS_WEB_DIR"
	envDataDir           = "UFI_TOOLS_DATA_DIR"
	envHTTPAddr          = "UFI_TOOLS_HTTP_ADDR"
	envLogLevel          = "UFI_TOOLS_LOG_LEVEL"
	envSignClockSkew     = "UFI_TOOLS_SIGN_CLOCK_SKEW"
	envSignSecret        = "UFI_TOOLS_SIGN_SECRET"
	envLoginTokenEnabled = "UFI_TOOLS_LOGIN_TOKEN_ENABLED"
)

// Default 返回内置默认配置。其中部分路径在非 Linux 环境下回退到当前工作目录，便于开发时本机跑。
func Default() Config {
	dataDir := "/data/ufi-tools"
	webDir := "/usr/share/ufi-tools/web-page-main"
	if runtime.GOOS != "linux" {
		// 开发/调试环境：相对路径
		dataDir = "./.runtime-data"
		webDir = "./web-page-main"
	}
	return Config{
		HTTPAddr:             defaultHTTPAddr,
		WebDir:               webDir,
		DataDir:              dataDir,
		LoginTokenEnabled:    true,
		LoginTokenSHA256:     DefaultLoginTokenSHA256, // sha256("admin")，首次启动即可登录
		SignSecret:           defaultSignSecret,
		SignClockSkewSeconds: 0,
		LogLevel:             defaultLogLevel,
		Nickname:             "",
		ResServerURL:         defaultResServer,
		PluginServerURL:      defaultPluginServer,
		DeviceToken:          generateDeviceToken(),
	}
}

// LoadFromDB 从 SQLite 加载配置。如果数据库中没有配置，使用默认值并写入。
// getFn 用于读取配置，setFn 用于写入配置。
func LoadFromDB(getFn func(string) (string, bool), setFn func(string, string) error) (*Config, error) {
	cfg := Default()
	cfg.useDB = true
	cfg.getFn = getFn
	cfg.setFn = setFn

	const configKey = "app_config"

	if val, ok := getFn(configKey); ok {
		if err := json.Unmarshal([]byte(val), &cfg); err != nil {
			return nil, err
		}
		cfg.useDB = true
		cfg.getFn = getFn
		cfg.setFn = setFn
	} else {
		if err := cfg.saveToDB(); err != nil {
			return nil, err
		}
	}

	applyEnv(&cfg)
	return &cfg, nil
}

// Load 读取磁盘配置；如果文件不存在则用默认值并落地一次。
// 之后逐项应用环境变量覆盖。
func Load() (*Config, error) {
	path := os.Getenv(envConfigPath)
	if path == "" {
		path = defaultConfigPath()
	}

	cfg := Default()
	cfg.path = path

	buf, err := os.ReadFile(path)
	switch {
	case err == nil:
		// 文件存在，合并字段
		if err := json.Unmarshal(buf, &cfg); err != nil {
			return nil, err
		}
	case errors.Is(err, fs.ErrNotExist):
		// 首次启动：写入默认配置
		if err := cfg.save(); err != nil {
			// 写失败不致命，记得让上层 logger 输出 warning。
			cfg.path = path
		}
	default:
		return nil, err
	}

	applyEnv(&cfg)
	return &cfg, nil
}

// Save 把当前配置写回存储。线程安全。
func (c *Config) Save() error {
	saveMu.Lock()
	defer saveMu.Unlock()
	if c.useDB {
		return c.saveToDB()
	}
	return c.save()
}

// Path 返回配置文件路径。
func (c *Config) Path() string { return c.path }

// EnsureDataDir 确保 data 目录及常用子目录存在。
func (c *Config) EnsureDataDir() error {
	for _, sub := range []string{"", "uploads"} {
		if err := os.MkdirAll(filepath.Join(c.DataDir, sub), 0o755); err != nil {
			return err
		}
	}
	return nil
}

var saveMu sync.Mutex

func (c *Config) save() error {
	if c.path == "" {
		return errors.New("config: path is empty, cannot save")
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	buf, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

func (c *Config) saveToDB() error {
	if c.setFn == nil {
		return errors.New("config: setFn is nil, cannot save to DB")
	}
	buf, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return c.setFn("app_config", string(buf))
}

func defaultConfigPath() string {
	if runtime.GOOS != "linux" {
		return "./.runtime-data/config.json"
	}
	return "/data/ufi-tools/config.json"
}

func applyEnv(c *Config) {
	if v := os.Getenv(envHTTPAddr); v != "" {
		c.HTTPAddr = v
	}
	if v := os.Getenv(envWebDir); v != "" {
		c.WebDir = v
	}
	if v := os.Getenv(envDataDir); v != "" {
		c.DataDir = v
	}
	if v := os.Getenv(envLogLevel); v != "" {
		c.LogLevel = v
	}
	if v := os.Getenv(envSignSecret); v != "" {
		c.SignSecret = v
	}
	if v := os.Getenv(envSignClockSkew); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			c.SignClockSkewSeconds = n
		}
	}
	if v := os.Getenv(envLoginTokenEnabled); v != "" {
		switch v {
		case "0", "false", "off", "no":
			c.LoginTokenEnabled = false
		case "1", "true", "on", "yes":
			c.LoginTokenEnabled = true
		}
	}
}

// generateDeviceToken 生成 32 字节随机设备令牌（64 字符 hex）。
func generateDeviceToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		// 极端情况下回退到固定值（不应发生）。
		return "fallback_device_token_please_regenerate"
	}
	return hex.EncodeToString(b)
}
