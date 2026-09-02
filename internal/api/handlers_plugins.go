package api

import (
	"net/http"
	"net/url"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// handlePluginsStore: GET /api/plugins_store (需鉴权)
//
// 从新的插件商店服务器获取插件列表（兼容旧前端）
func (h *Deps) handlePluginsStore(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeError(w, "插件商店服务未启用")
		return
	}

	plugins, err := h.Plugin.GetPlugins("", "")
	if err != nil {
		log.Warn("plugins_store error", "err", err)
		writeError(w, "请求出错")
		return
	}

	serverURL := h.Plugin.GetServerURL()
	// 为每个插件添加完整的下载 URL（使用 public_name）
	pluginsWithURL := make([]map[string]any, len(plugins))
	for i, p := range plugins {
		pluginMap := map[string]any{
			"id":           p.ID,
			"name":         p.Name,
			"public_name":  p.PublicName,
			"size":         p.Size,
			"modified":     p.Modified,
			"likes":        p.Likes,
			"dislikes":     p.Dislikes,
			"meta":         p.Meta,
			"download_url": serverURL + "/api/v1/plugins/" + url.PathEscape(p.PublicName) + "/download",
		}
		pluginsWithURL[i] = pluginMap
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
		"data":   pluginsWithURL,
	})
}

// handlePluginList: GET /api/plugin/list
func (h *Deps) handlePluginList(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "插件商店服务未启用",
		})
		return
	}

	pluginType := r.URL.Query().Get("type")
	search := r.URL.Query().Get("search")

	plugins, err := h.Plugin.GetPlugins(pluginType, search)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": err.Error(),
		})
		return
	}

	serverURL := h.Plugin.GetServerURL()
	// 为每个插件添加完整的下载 URL（使用 public_name）
	pluginsWithURL := make([]map[string]any, len(plugins))
	for i, p := range plugins {
		pluginMap := map[string]any{
			"id":           p.ID,
			"name":         p.Name,
			"public_name":  p.PublicName,
			"size":         p.Size,
			"modified":     p.Modified,
			"likes":        p.Likes,
			"dislikes":     p.Dislikes,
			"meta":         p.Meta,
			"download_url": serverURL + "/api/v1/plugins/" + url.PathEscape(p.PublicName) + "/download",
		}
		pluginsWithURL[i] = pluginMap
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
		"data":   pluginsWithURL,
	})
}

// handlePluginInstall: POST /api/plugin/install
func (h *Deps) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "插件商店服务未启用",
		})
		return
	}

	var req struct {
		PublicName string `json:"public_name"` // 插件公开下载名，如 "12.lua"
		InstallDir string `json:"install_dir"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "参数错误",
		})
		return
	}

	if req.PublicName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "插件公开名称不能为空",
		})
		return
	}

	if req.InstallDir == "" {
		req.InstallDir = h.Cfg.DataDir + "/plugins"
	}

	if err := h.Plugin.InstallPlugin(req.PublicName, req.InstallDir); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
	})
}

// handlePluginUninstall: POST /api/plugin/uninstall
func (h *Deps) handlePluginUninstall(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "插件商店服务未启用",
		})
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "参数错误",
		})
		return
	}

	if err := h.Plugin.UninstallPlugin(req.Name); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
	})
}

// proxyWrite 把上游(中央服务器)响应原样写回本地调用方: 状态码 + Content-Type + Body.
// 供 /api/plugin/* 的通知/更新/changelog 纯透传代理使用.
func proxyWrite(w http.ResponseWriter, status int, contentType string, body []byte) {
	if contentType == "" {
		contentType = "application/json; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// handlePluginNotifications: GET /api/plugin/notifications
//
// 纯透传代理: 原样返回中央服务器 GET /api/v1/notifications/{uuid} 的响应
// (形如 {message:{...}|null, has_read_message:bool}), 不再改写成 {result,data}.
func (h *Deps) handlePluginNotifications(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "插件商店服务未启用"})
		return
	}
	status, ct, body, err := h.Plugin.ProxyNotifications()
	if err != nil {
		log.Warn("proxy notifications error", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	proxyWrite(w, status, ct, body)
}

// handlePluginNotificationRead: POST /api/plugin/notification/read
//
// 纯透传代理: 转发 POST /api/v1/notifications/{uuid}/read (按契约不带 body, 服务端整设备标记已读).
func (h *Deps) handlePluginNotificationRead(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "插件商店服务未启用"})
		return
	}
	status, ct, body, err := h.Plugin.ProxyNotificationRead()
	if err != nil {
		log.Warn("proxy notification read error", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	proxyWrite(w, status, ct, body)
}

// handlePluginCheckUpdate: GET /api/plugin/update/check
//
// 纯透传代理: 原样返回中央服务器 GET /api/v1/updates?uuid=&model= 的响应.
func (h *Deps) handlePluginCheckUpdate(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "插件商店服务未启用"})
		return
	}
	status, ct, body, err := h.Plugin.ProxyCheckUpdate()
	if err != nil {
		log.Warn("proxy check update error", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	proxyWrite(w, status, ct, body)
}

// handlePluginChangelog: GET /api/plugin/changelog
//
// 纯透传代理: 原样返回中央服务器 GET /api/v1/updates/changelog 的响应.
func (h *Deps) handlePluginChangelog(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "插件商店服务未启用"})
		return
	}
	status, ct, body, err := h.Plugin.ProxyChangelog()
	if err != nil {
		log.Warn("proxy changelog error", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	proxyWrite(w, status, ct, body)
}

// handlePluginDownload: GET /api/plugin/download?public_name=xxx
//
// 代理下载插件文件，从远程服务器获取并返回给客户端
func (h *Deps) handlePluginDownload(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "插件商店服务未启用",
		})
		return
	}

	publicName := r.URL.Query().Get("public_name")
	if publicName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "插件公开名称不能为空",
		})
		return
	}

	// URL 解码插件名称
	decodedName, err := url.QueryUnescape(publicName)
	if err != nil {
		decodedName = publicName
	}

	data, filename, err := h.Plugin.DownloadPlugin(decodedName)
	if err != nil {
		log.Warn("plugin download error", "public_name", decodedName, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "下载失败: " + err.Error(),
		})
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// handleUpdateDownload: GET /api/plugin/update/download?path=xxx
//
// 代理下载更新包文件，使用服务器返回的签名下载路径
func (h *Deps) handleUpdateDownload(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "插件商店服务未启用",
		})
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "下载路径不能为空",
		})
		return
	}

	// URL 解码路径
	decodedPath, err := url.QueryUnescape(path)
	if err != nil {
		decodedPath = path
	}

	data, filename, err := h.Plugin.DownloadUpdateByPath(decodedPath)
	if err != nil {
		log.Warn("update download error", "path", decodedPath, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "下载失败: " + err.Error(),
		})
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}
