// Package api 是 HTTP 路由总入口，负责把每条业务路径挂到对应的 handler 上。
//
// 阶段 0/1：静态资源 + 健康检查
// 阶段 2：鉴权 + 基础接口（version_info / need_token / set_token / theme / custom_head ...）
// 阶段 3：goform 协议合成 + 字段映射（/api/goform/goform_get_cmd_process 等）
// 后续阶段：SMS / scheduler / OTA / 测速 / 反向代理 ...
//
// U60Pro 是 OpenWrt 默认 root 运行，原来 Android 时代的 "高级功能 / 提权链路"
// (smbPath / root_shell / disable_fota / adb_*) 整体移除, 相关前端 UI 也一并精简.
//
// ttyd 终端按用户要求恢复: 由 internal/ttyd.Manager 直接拉起子进程,
// 鉴权由 login.sh 在 PTY 内做 (复刻原 Android 项目体验), 见 internal/ttyd/.
//
// 例外: /api/run_shell 是为兼容 minikano 浏览器插件 (runShellWithRoot) 重新加回的，
// 保护层只剩 auth 中间件 (kano-sign + X-Device-Token + Authorization)，
// 调用方必须已经登录管理面才能用。详见 handlers_shell.go。
package api

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/acl"
	"github.com/local/ufi-tools-u60pro/internal/auth"
	"github.com/local/ufi-tools-u60pro/internal/cellular"
	"github.com/local/ufi-tools-u60pro/internal/config"
	"github.com/local/ufi-tools-u60pro/internal/device"
	"github.com/local/ufi-tools-u60pro/internal/plugin"
	"github.com/local/ufi-tools-u60pro/internal/proxy"
	"github.com/local/ufi-tools-u60pro/internal/scheduler"
	"github.com/local/ufi-tools-u60pro/internal/sms"
	"github.com/local/ufi-tools-u60pro/internal/smsforward"
	"github.com/local/ufi-tools-u60pro/internal/speedtest"
	"github.com/local/ufi-tools-u60pro/internal/store"
	"github.com/local/ufi-tools-u60pro/internal/ttyd"
)

// AppVersion / AppVersionCode 是返回给 /api/version_info 的字段，
// 在 build 时可用 -ldflags="-X 'package.AppVersion=...'" 注入。
var (
	AppVersion     = "0.3.0"
	AppVersionCode = "20260719"
)

// DeviceModelDefault 是 uci 不可用时的占位型号。
const DeviceModelDefault = "U60Pro"

// Deps 是所有 handler 共享的依赖集合。
//
// 由 main 装配好后传给 New。后续阶段（SMS / scheduler 等）新增依赖时，
// 在本结构体追加字段即可，handler 通过 h.XXX 访问。
type Deps struct {
	Cfg       *config.Config
	Store     *store.DB
	Collector *device.Collector

	// SMSForward 短信转发配置管理（阶段 5）。
	SMSForward *smsforward.Manager

	// Scheduler 定时任务调度器（阶段 5）。
	Scheduler *scheduler.Manager

	// Speedtest 测速服务（阶段 6）。
	Speedtest *speedtest.Server

	// Proxy 通用反向代理（阶段 6）。
	Proxy *proxy.Server

	// SMS 是基于 ubus zwrt_wms.* 的短信客户端,
	// 用于在 goform POST SEND_SMS / DELETE_SMS / SET_MSG_READ 路径真实执行。
	SMS *sms.Client

	// Sampler 蜂窝流量历史采样器, 供 /api/cellularUsage 查询历史数据。
	Sampler *cellular.Sampler

	// ACL 接入设备访问控制 (MAC 黑/白名单) 管理器。
	ACL *acl.Manager

	// WebFS 是前端静态资源的 fs.FS（embed 或磁盘均可）。
	// 由 main 决定优先级：磁盘 WebDir 存在则用 os.DirFS，否则 fallback 到 embedded。
	WebFS fs.FS

	// Goform 协议状态（LD/RD 旋转字段）；由 New 初始化。
	Goform *goformState

	// APN 是基于 ubus zwrt_apn_object 的 APN 管理客户端。
	APN *ApnHandler

	// ADB 是基于 ubus zwrt_bsp.usb 的 ADB 管理客户端。
	ADB *ADBHandler

	// Plugin 插件商店管理器，对接远程插件服务器。
	Plugin *plugin.Manager

	// TTYD web 终端管理器, nil 表示未初始化 (例如非 linux 调试构建).
	TTYD *ttyd.Manager

	// AuthSessions 保存某兴后台密码登录后签发的 Web 会话。
	AuthSessions *auth.Sessions
}

// New 构建带所有业务路由的 http.Handler。
//
// 中间件链（自外向内）：
//
//	(外层挂) Recover → Log → CORS  →  auth.Middleware (本函数挂) → mux
//
// auth 中间件内置白名单（详见 internal/auth/middleware.go）。
// /api/goform/* 不在白名单内，前端登录页设置 KANO_TOKEN 后才会调到。
func New(deps *Deps) http.Handler {
	if deps.Goform == nil {
		deps.Goform = newGoformState()
	}
	if deps.AuthSessions == nil {
		deps.AuthSessions = auth.NewSessions()
	}

	mux := http.NewServeMux()

	// 健康检查
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"service": "ufi-tools-u60pro",
		})
	})

	// --- 鉴权相关 ---
	mux.HandleFunc("GET /api/need_token", deps.handleNeedToken)
	mux.HandleFunc("GET /api/login_token/config", deps.handleLoginTokenConfigGet)
	mux.HandleFunc("POST /api/login_token/config", deps.handleLoginTokenConfigPost)
	mux.HandleFunc("GET /api/is_weak_token", deps.handleIsWeakToken)
	mux.HandleFunc("POST /api/set_token", deps.handleSetToken)
	mux.HandleFunc("POST /api/update_admin_pwd", deps.handleUpdateAdminPwd)

	// --- 杂项 / 设备信息 ---
	mux.HandleFunc("GET /api/version_info", deps.handleVersionInfo)
	mux.HandleFunc("GET /api/SELinux", deps.handleSELinux)
	mux.HandleFunc("POST /api/accept_terms", deps.handleAcceptTerms)
	mux.HandleFunc("GET /api/device_id", deps.handleDeviceID)
	mux.HandleFunc("POST /api/set_nickname", deps.handleSetNickname)
	mux.HandleFunc("GET /api/get_log_status", deps.handleGetLogStatus)
	mux.HandleFunc("POST /api/set_log_status", deps.handleSetLogStatus)
	mux.HandleFunc("POST /api/set_wakelock_status", deps.handleSetWakelockStatus)
	mux.HandleFunc("GET /api/get_res_server", deps.handleGetResServer)
	mux.HandleFunc("POST /api/set_res_server", deps.handleSetResServer)
	// minikano 浏览器插件兼容: 已登录会话才能执行任意 shell。
	mux.HandleFunc("POST /api/run_shell", deps.handleRunShell)

	// --- 主题 / 自定义头部 ---
	mux.HandleFunc("GET /api/get_theme", deps.handleGetTheme)
	mux.HandleFunc("POST /api/set_theme", deps.handleSetTheme)
	mux.HandleFunc("GET /api/get_custom_head", deps.handleGetCustomHead)
	mux.HandleFunc("POST /api/set_custom_head", deps.handleSetCustomHead)

	// --- goform 协议合成（阶段 3 核心）---
	// 同时挂 /api/goform/* 与 /goform/*，与 UFI-TOOLS 前端 fetch 调用兼容。
	mux.HandleFunc("GET /api/goform/goform_get_cmd_process", deps.handleGoformGet)
	mux.HandleFunc("POST /api/goform/goform_set_cmd_process", deps.handleGoformPost)
	mux.HandleFunc("GET /goform/goform_get_cmd_process", deps.handleGoformGet)
	mux.HandleFunc("POST /goform/goform_set_cmd_process", deps.handleGoformPost)

	// --- 阶段 4：设备综合信息 ---
	mux.HandleFunc("GET /api/baseDeviceInfo", deps.handleBaseDeviceInfo)
	mux.HandleFunc("GET /api/device_uuid", deps.handleDeviceUUID)
	mux.HandleFunc("GET /api/connInfo", deps.handleConnInfo)
	mux.HandleFunc("GET /api/usb_status", deps.handleUsbStatus)

	// --- 系统时间校正 (NTP) ---
	// 从 NTP 取真实 UTC, syscall 设置时钟 + 文件 I/O 设时区, 全程不走 shell。详见 handlers_time.go。
	mux.HandleFunc("GET /api/time/status", deps.handleTimeStatus)
	mux.HandleFunc("POST /api/time/sync", deps.handleTimeSync)
	mux.HandleFunc("POST /api/time/config", deps.handleTimeConfig)

	// --- WiFi 二维码 ---
	// chip 参数 0=2.4G, 1=5G; 后端按当前 SSID/密码生成 WIFI:T;S;P 标准二维码 PNG。
	mux.HandleFunc("GET /api/wifi/qrcode", deps.handleWifiQRCode)

	// --- 阶段 5：SMS 转发 ---
	mux.HandleFunc("GET /api/sms_forward_method", deps.handleSmsForwardMethod)
	mux.HandleFunc("GET /api/sms_forward_enabled", deps.handleSmsForwardEnabledGet)
	mux.HandleFunc("POST /api/sms_forward_enabled", deps.handleSmsForwardEnabledPost)
	mux.HandleFunc("GET /api/sms_forward_mail", deps.handleSmsForwardMailGet)
	mux.HandleFunc("POST /api/sms_forward_mail", deps.handleSmsForwardMailPost)
	mux.HandleFunc("GET /api/sms_forward_curl", deps.handleSmsForwardCurlGet)
	mux.HandleFunc("POST /api/sms_forward_curl", deps.handleSmsForwardCurlPost)
	mux.HandleFunc("GET /api/sms_forward_dingtalk", deps.handleSmsForwardDingtalkGet)
	mux.HandleFunc("POST /api/sms_forward_dingtalk", deps.handleSmsForwardDingtalkPost)
	mux.HandleFunc("GET /api/sms_forward_sms", deps.handleSmsForwardSmsGet)
	mux.HandleFunc("POST /api/sms_forward_sms", deps.handleSmsForwardSmsPost)
	mux.HandleFunc("GET /api/log_clear", deps.handleLogClearGet)
	mux.HandleFunc("POST /api/log_clear", deps.handleLogClearPost)
	mux.HandleFunc("GET /api/hosts", deps.handleHostsGet)
	mux.HandleFunc("POST /api/hosts", deps.handleHostsPost)
	mux.HandleFunc("POST /api/hosts_restore", deps.handleHostsRestore)
	mux.HandleFunc("GET /api/sms_forward_blacklist", deps.handleSmsForwardBlacklistGet)
	mux.HandleFunc("POST /api/sms_forward_blacklist", deps.handleSmsForwardBlacklistPost)
	mux.HandleFunc("GET /api/power_status_forward_enabled", deps.handlePowerStatusForwardGet)
	mux.HandleFunc("POST /api/power_status_forward_enabled", deps.handlePowerStatusForwardPost)

	// --- 阶段 5：定时任务 ---
	mux.HandleFunc("POST /api/add_task", deps.handleAddTask)
	mux.HandleFunc("POST /api/remove_task", deps.handleRemoveTask)
	mux.HandleFunc("POST /api/clear_task", deps.handleClearTask)
	mux.HandleFunc("GET /api/list_tasks", deps.handleListTasks)
	mux.HandleFunc("GET /api/get_task", deps.handleGetTask)

	// --- 阶段 6：上传 / 测速 / 反向代理 / 插件商店 ---
	mux.HandleFunc("POST /api/upload_img", deps.handleUploadImg)
	mux.HandleFunc("POST /api/upload_file", deps.handleUploadFile)
	mux.HandleFunc("POST /api/delete_img", deps.handleDeleteImg)
	mux.HandleFunc("POST /api/delete_all_uploads_data", deps.handleDeleteAllUploads)
	mux.HandleFunc("GET /api/list_uploads", deps.handleListUploads)
	mux.HandleFunc("GET /api/uploads/{name}", deps.handleServeUpload)
	mux.HandleFunc("GET /api/plugins_store", deps.handlePluginsStore)
	if deps.Speedtest != nil {
		mux.Handle("GET /api/speedtest", deps.Speedtest)
	}
	// 反向代理 /api/proxy/ 不挂到 ServeMux 上：ServeMux 会对 URL.Path 调用 path.Clean，
	// 把 /api/proxy/--http://host/x 里的 // 折叠成 / 后 301 重定向到 /api/proxy/--http:/host/x。
	// 浏览器跟随重定向时复用旧的 kano-sign（按原 // 路径算好的），新路径算出的期望签名不一致，
	// 直接报 "bad signature"。所以在 mux 外层手动 dispatch，让代理拿到原始路径。

	// --- 阶段 7：OTA / 蜂窝流量 ---
	mux.HandleFunc("GET /api/check_update", deps.handleCheckUpdate)
	mux.HandleFunc("POST /api/download_update", deps.handleDownloadUpdate)
	mux.HandleFunc("GET /api/download_update_status", deps.handleDownloadUpdateStatus)
	mux.HandleFunc("POST /api/install_update", deps.handleInstallUpdate)
	mux.HandleFunc("GET /api/cellularUsage", deps.handleCellularUsage)

	// 后台自动静默升级配置 (开发者菜单暴露给用户).
	// 仅当插件商店模块启用时才挂; 没启用时拿不到 Manager 也就无意义.
	if deps.Plugin != nil {
		mux.HandleFunc("GET /api/auto_update/config", deps.handleAutoUpdateConfigGet)
		mux.HandleFunc("POST /api/auto_update/config", deps.handleAutoUpdateConfigPost)
		mux.HandleFunc("POST /api/auto_update/check_now", deps.handleAutoUpdateCheckNow)
	}

	// --- APN 管理 ---
	if deps.APN != nil {
		mux.HandleFunc("GET /api/apn/all", deps.APN.handleGetAllApnData)
		mux.HandleFunc("GET /api/apn/mode", deps.APN.handleGetApnMode)
		mux.HandleFunc("POST /api/apn/mode", deps.APN.handleSetApnMode)
		mux.HandleFunc("GET /api/apn/auto", deps.APN.handleGetAutoApnList)
		mux.HandleFunc("GET /api/apn/manual", deps.APN.handleGetManuApnList)
		mux.HandleFunc("POST /api/apn/manual", deps.APN.handleAddManuApn)
		mux.HandleFunc("PUT /api/apn/manual", deps.APN.handleModifyManuApn)
		mux.HandleFunc("DELETE /api/apn/manual", deps.APN.handleDeleteManuApn)
		mux.HandleFunc("POST /api/apn/manual/enable", deps.APN.handleEnableManuApn)
		mux.HandleFunc("GET /api/apn/manual/enabled", deps.APN.handleGetEnabledManuApnId)
		mux.HandleFunc("GET /api/apn/cid", deps.APN.handleGetApnAtCid)
	}

	// --- USB 调试 (ADB) ---
	// 所有固件版本统一: 后端直接读写 sysfs /sys/.../usb_op (见 handlers_adb.go), 不再依赖 ubus。
	if deps.ADB != nil {
		mux.HandleFunc("GET /api/adb/status", deps.ADB.handleGetADBStatus)
		mux.HandleFunc("GET /api/adb_alive", deps.ADB.handleADBAlive)
		mux.HandleFunc("POST /api/adb/mode", deps.ADB.handleSetADBMode)
	}

	// --- ttyd 终端 ---
	if deps.TTYD != nil {
		mux.HandleFunc("GET /api/hasTTYD", deps.handleHasTTYD)
		mux.HandleFunc("GET /api/ttyd/status", deps.handleTTYDStatus)
		mux.HandleFunc("POST /api/ttyd/start", deps.handleTTYDStart)
		mux.HandleFunc("POST /api/ttyd/stop", deps.handleTTYDStop)
	}

	// --- 插件商店 ---
	if deps.Plugin != nil {
		mux.HandleFunc("GET /api/plugin/list", deps.handlePluginList)
		mux.HandleFunc("POST /api/plugin/install", deps.handlePluginInstall)
		mux.HandleFunc("POST /api/plugin/uninstall", deps.handlePluginUninstall)
		mux.HandleFunc("GET /api/plugin/notifications", deps.handlePluginNotifications)
		mux.HandleFunc("POST /api/plugin/notification/read", deps.handlePluginNotificationRead)
		mux.HandleFunc("GET /api/plugin/update/check", deps.handlePluginCheckUpdate)
		mux.HandleFunc("GET /api/plugin/changelog", deps.handlePluginChangelog)
		mux.HandleFunc("GET /api/plugin/download", deps.handlePluginDownload)
		mux.HandleFunc("GET /api/plugin/update/download", deps.handleUpdateDownload)
	}

	// Service Worker: 动态注入构建号到 CACHE_NAME (比静态兜底更具体, 优先匹配)
	mux.HandleFunc("GET /service-worker.js", deps.handleServiceWorker)

	// --- 静态资源兜底 ---
	mux.Handle("/", StaticHandler(deps.WebFS))

	var root http.Handler = mux
	if deps.Proxy != nil {
		proxyHandler := deps.Proxy
		root = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/proxy/") {
				proxyHandler.ServeHTTP(w, r)
				return
			}
			mux.ServeHTTP(w, r)
		})
	}

	return auth.Middleware(deps.Cfg, deps.AuthSessions)(root)
}
