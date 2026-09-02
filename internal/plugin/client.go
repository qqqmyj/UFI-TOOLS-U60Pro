// Package plugin 实现插件商店客户端，对接远程插件服务器。
package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// ErrUnauthorized 表示中央服务器以 401 拒绝(通常是设备 token 失效/未注册).
// 上层据此触发重新注册(register 轮换 token), 而不是当成普通错误打日志了事.
var ErrUnauthorized = errors.New("device unauthorized (401)")

// Client 插件商店客户端
type Client struct {
	baseURL    string
	httpClient *http.Client
	deviceUUID string
	token      string

	// 设备信息，用于拉取通知/检查更新时通过 X-Device-* 请求头顺带上报
	deviceName  string
	deviceModel string
	firmware    string
}

// NewClient 创建插件商店客户端
func NewClient(baseURL, deviceUUID, token string) *Client {
	return &Client{
		baseURL:    baseURL,
		deviceUUID: deviceUUID,
		token:      token,
		httpClient: &http.Client{
			Timeout:   30 * time.Second,
			Transport: defaultUARoundTripper(http.DefaultTransport),
		},
	}
}

// uaTransport 在每个出站请求上补齐 User-Agent/Accept,
// 避免 Cloudflare/部分 WAF 因 "Go-http-client/1.1" 直接 400/403。
// 已显式设置的请求头不会被覆盖。
type uaTransport struct{ base http.RoundTripper }

func (t uaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") == "" {
		r.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux aarch64) AppleWebKit/537.36 (KHTML, like Gecko) UFI-TOOLS Safari/537.36")
	}
	if r.Header.Get("Accept") == "" {
		r.Header.Set("Accept", "*/*")
	}
	return t.base.RoundTrip(r)
}

func defaultUARoundTripper(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return uaTransport{base: base}
}

// SetToken 设置设备令牌
func (c *Client) SetToken(token string) {
	c.token = token
}

// Token 返回当前设备令牌(供上层判断是否已注册)。
func (c *Client) Token() string {
	return c.token
}

// Register 设备注册 / token 轮换: POST /api/v1/devices/register, body {uuid}。
//
// 服务端语义(参考契约):
//   - 该 uuid 未注册过: 不带 token 直接换发新 token;
//   - 已注册: 必须带上当前 X-Device-Token, 校验通过后轮换为新 token。
//
// 关键: 注册一次即可, 不要每次启动/心跳都调——register 会轮换 token。
// 上层(doHeartbeat)用 Token()=="" 做"首次"判断, 已注册就跳过。
func (c *Client) Register() (string, error) {
	reqBody, err := json.Marshal(map[string]string{"uuid": c.deviceUUID})
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}
	httpReq, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/v1/devices/register", bytes.NewReader(reqBody))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		httpReq.Header.Set("X-Device-Token", c.token) // 轮换需带旧 token
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	var result struct {
		Code  int    `json:"code"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("unmarshal response: %w", err)
	}
	if result.Token != "" {
		c.token = result.Token
	}
	return result.Token, nil
}

// SetDeviceInfo 设置设备信息，用于 X-Device-* 请求头
func (c *Client) SetDeviceInfo(name, model, firmware string) {
	c.deviceName = name
	c.deviceModel = model
	c.firmware = firmware
}

// setDeviceHeaders 按 API 文档附加可选设备信息请求头。
// 浏览器化 UA/Accept 已经在 httpClient.Transport(uaTransport) 里统一加,
// 这里只关心 X-Device-* 上报头。
func (c *Client) setDeviceHeaders(req *http.Request) {
	if c.deviceName != "" {
		req.Header.Set("X-Device-Name", c.deviceName)
	}
	if c.deviceModel != "" {
		req.Header.Set("X-Device-Model", c.deviceModel)
	}
	if c.firmware != "" {
		req.Header.Set("X-Device-Firmware", c.firmware)
	}
}

// GetBaseURL 获取服务器基础 URL
func (c *Client) GetBaseURL() string {
	return c.baseURL
}

// ── 纯透传代理 ──
// 设备端 /api/plugin/* 的通知/更新/changelog 接口改为"仅做请求代理":
// 把中央服务器的响应(状态码 / Content-Type / Body)原样回给本地调用方, 不再改写成
// {result,data} 之类的结构. 服务端契约即唯一事实来源, 设备只注入鉴权头后转发.

// proxyRequest 向中央服务器发起一次请求, 原样返回 (状态码, Content-Type, Body)。
// 仅注入设备鉴权头: X-Device-Token + X-Device-Name/Model/Firmware。
func (c *Client) proxyRequest(method, path string, query url.Values, body io.Reader) (int, string, []byte, error) {
	reqURL := c.baseURL + path
	if len(query) > 0 {
		reqURL += "?" + query.Encode()
	}
	req, err := http.NewRequest(method, reqURL, body)
	if err != nil {
		return 0, "", nil, fmt.Errorf("create request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("X-Device-Token", c.token)
	}
	c.setDeviceHeaders(req)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, "", nil, fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20)) // 8MB 防御
	if err != nil {
		return 0, "", nil, fmt.Errorf("read response: %w", err)
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), b, nil
}

// ProxyNotifications 透传 GET /api/v1/notifications/{uuid}（原样返回 {message,has_read_message}）。
func (c *Client) ProxyNotifications() (int, string, []byte, error) {
	return c.proxyRequest(http.MethodGet, "/api/v1/notifications/"+url.PathEscape(c.deviceUUID), nil, nil)
}

// ProxyNotificationRead 透传 POST /api/v1/notifications/{uuid}/read（按契约不带 body）。
func (c *Client) ProxyNotificationRead() (int, string, []byte, error) {
	return c.proxyRequest(http.MethodPost, "/api/v1/notifications/"+url.PathEscape(c.deviceUUID)+"/read", nil, nil)
}

// ProxyCheckUpdate 透传 GET /api/v1/updates?uuid=（必带 uuid 以命中定向下发; 不再带 model)。
func (c *Client) ProxyCheckUpdate() (int, string, []byte, error) {
	q := url.Values{}
	if c.deviceUUID != "" {
		q.Set("uuid", c.deviceUUID)
	}
	return c.proxyRequest(http.MethodGet, "/api/v1/updates", q, nil)
}

// ProxyChangelog 透传 GET /api/v1/updates/changelog（原样返回服务端内容）。
func (c *Client) ProxyChangelog() (int, string, []byte, error) {
	return c.proxyRequest(http.MethodGet, "/api/v1/updates/changelog", nil, nil)
}

// PluginMeta 插件元信息
type PluginMeta struct {
	ID            string `json:"id"`
	PluginNo      int    `json:"plugin_no"`
	PublicName    string `json:"public_name"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Version       string `json:"version"`
	Author        string `json:"author"`
	Icon          string `json:"icon"`
	Enabled       bool   `json:"enabled"`
	Category      string `json:"category"`
	DownloadCount int    `json:"download_count"`
}

// Plugin 插件信息
type Plugin struct {
	ID         int         `json:"id"`
	Name       string      `json:"name"`
	PublicName string      `json:"public_name"`
	Size       int64       `json:"size"`
	Modified   string      `json:"modified"`
	Likes      int         `json:"likes"`
	Dislikes   int         `json:"dislikes"`
	Meta       *PluginMeta `json:"meta,omitempty"`
}

// Update 更新包信息
type Update struct {
	ID          int       `json:"id"`
	Name        string    `json:"name,omitempty"`
	Version     string    `json:"version"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Platform    string    `json:"platform"`
	Size        int64     `json:"size"`
	MD5         string    `json:"md5"`
	ForceUpdate bool      `json:"force_update"`
	CreatedAt   time.Time `json:"created_at"`
	DownloadURL string    `json:"download_url,omitempty"`
}

// Notification 消息通知
type Notification struct {
	ID         int    `json:"id"`
	Title      string `json:"title"`
	Content    string `json:"content"`
	TargetUUID string `json:"target_uuid"`
	CreatedAt  string `json:"created_at"`
}

// NotificationResponse 通知接口响应
type NotificationResponse struct {
	Message        *Notification `json:"message"`
	HasReadMessage bool          `json:"has_read_message"`
}

// DeviceReportRequest 设备上报请求。
// 字段名严格对齐《设备对接API文档》POST /api/v1/devices/report:
// uuid / device_name / app_ver / firmware / model。
type DeviceReportRequest struct {
	UUID       string `json:"uuid"`
	DeviceName string `json:"device_name,omitempty"`
	AppVer     string `json:"app_ver,omitempty"`
	Firmware   string `json:"firmware,omitempty"`
	Model      string `json:"model,omitempty"`
}

// DeviceReportResponse 设备上报响应
type DeviceReportResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Token   string `json:"token,omitempty"`
}

// SiteAnnouncement 站点公告
type SiteAnnouncement struct {
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SiteStats 站点统计
type SiteStats struct {
	UserCount      int    `json:"user_count"`
	DeviceCount    int    `json:"device_count"`
	PluginCount    int    `json:"plugin_count"`
	TotalDownloads int    `json:"total_downloads"`
	Storage        string `json:"storage"`
}

// APIResponse 通用 API 响应包装
type APIResponse struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// ReportDevice 上报设备信息
func (c *Client) ReportDevice(req *DeviceReportRequest) (*DeviceReportResponse, error) {
	data, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequest("POST", c.baseURL+"/api/v1/devices/report", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		httpReq.Header.Set("X-Device-Token", c.token)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		// 401: token 失效/未注册 → 包成 ErrUnauthorized, 上层据此重新 register。
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("%w: %s", ErrUnauthorized, string(body))
		}
		return nil, fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	var result DeviceReportResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	// 保存新的 token
	if result.Token != "" {
		c.token = result.Token
	}

	return &result, nil
}

// GetPlugins 获取插件列表
func (c *Client) GetPlugins(pluginType, search string) ([]Plugin, error) {
	url := c.baseURL + "/api/v1/plugins"
	if pluginType != "" || search != "" {
		url += "?"
		if pluginType != "" {
			url += "type=" + pluginType
		}
		if search != "" {
			if pluginType != "" {
				url += "&"
			}
			url += "search=" + search
		}
	}

	resp, err := c.httpClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("get plugins: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	// 解析包装响应
	var apiResp APIResponse
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	var plugins []Plugin
	if err := json.Unmarshal(apiResp.Data, &plugins); err != nil {
		return nil, fmt.Errorf("unmarshal data: %w", err)
	}

	return plugins, nil
}

// DownloadPlugin 下载插件（必须使用 public_name，如 "12.lua"）
func (c *Client) DownloadPlugin(publicName string) ([]byte, string, error) {
	// 根据 API 文档：文件名出现在 URL 路径中时必须 URL 编码
	encodedName := url.PathEscape(publicName)
	downloadURL := c.baseURL + "/api/v1/plugins/" + encodedName + "/download"

	resp, err := c.httpClient.Get(downloadURL)
	if err != nil {
		return nil, "", fmt.Errorf("download plugin: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read response: %w", err)
	}

	// 从响应头获取文件名
	filename := publicName
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		// 简单解析 Content-Disposition
		// 完整实现应该使用 mime.ParseMediaType
		if idx := bytes.Index([]byte(cd), []byte("filename=")); idx >= 0 {
			fn := cd[idx+9:]
			filename = string(bytes.Trim([]byte(fn), `"`))
		}
	}

	return data, filename, nil
}

// LikePlugin 为插件点赞
func (c *Client) LikePlugin(name string) error {
	url := c.baseURL + "/api/v1/plugins/" + name + "/reactions"

	reqData := map[string]string{"type": "like"}
	data, err := json.Marshal(reqData)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequest("POST", url, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Device-Token", c.token)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	return nil
}

// GetPluginLikes 获取插件点赞数
func (c *Client) GetPluginLikes(name string) (int, error) {
	url := c.baseURL + "/api/v1/plugins/" + name + "/reactions"

	resp, err := c.httpClient.Get(url)
	if err != nil {
		return 0, fmt.Errorf("get likes: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	var result map[string]int
	if err := json.Unmarshal(body, &result); err != nil {
		return 0, fmt.Errorf("unmarshal response: %w", err)
	}

	return result["like_count"], nil
}

// GetUpdates 获取更新列表。
// 按 GET /api/v1/updates?uuid=<设备UUID>，服务端按 target_uuid 定向 / 广播下发。
// 不再带 model: 服务端已移除 target_model 过滤(本工具只适配 U60Pro 单一机型)。
func (c *Client) GetUpdates() ([]Update, error) {
	// 必须带 uuid, 否则 admin 端"指定 UUID 定向下发"的更新这台设备根本看不到.
	q := url.Values{}
	if c.deviceUUID != "" {
		q.Set("uuid", c.deviceUUID)
	}
	reqURL := c.baseURL + "/api/v1/updates"
	if len(q) > 0 {
		reqURL += "?" + q.Encode()
	}

	httpReq, err := http.NewRequest("GET", reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	// 检查更新时附带设备信息头，用于设备识别与更新包筛选（API 文档第 2 节）
	c.setDeviceHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("get updates: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	// 解析包装响应
	var apiResp APIResponse
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	var updates []Update
	if err := json.Unmarshal(apiResp.Data, &updates); err != nil {
		return nil, fmt.Errorf("unmarshal data: %w", err)
	}

	// 为每个更新包构造下载 URL（如果服务器没有返回）。
	// 服务端路由是 /api/v1/updates/{name}/download,要按 name 拼;之前按 id 拼会拿到
	// {name}=0 → 服务端 verifyDownload 失败/或 validateFileName 直接 400。
	// 名字必须 url.PathEscape,避免文件名含空格/中文时 URL 不合法。
	for i := range updates {
		if updates[i].Name == "" {
			updates[i].Name = fmt.Sprintf("ufi-tools-v%s.bin", updates[i].Version)
		}
		if updates[i].DownloadURL == "" && updates[i].Name != "" {
			updates[i].DownloadURL = fmt.Sprintf("%s/api/v1/updates/%s/download",
				c.baseURL, url.PathEscape(updates[i].Name))
		}
	}

	return updates, nil
}

// DownloadUpdate 下载更新包
func (c *Client) DownloadUpdate(id int) ([]byte, string, error) {
	url := fmt.Sprintf("%s/api/v1/updates/%d/download", c.baseURL, id)

	resp, err := c.httpClient.Get(url)
	if err != nil {
		return nil, "", fmt.Errorf("download update: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read response: %w", err)
	}

	// 从响应头获取文件名
	filename := fmt.Sprintf("update-%d.bin", id)
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if idx := bytes.Index([]byte(cd), []byte("filename=")); idx >= 0 {
			fn := cd[idx+9:]
			filename = string(bytes.Trim([]byte(fn), `"`))
		}
	}

	return data, filename, nil
}

// DownloadUpdateByName 通过名称下载更新包
func (c *Client) DownloadUpdateByName(name string) ([]byte, string, error) {
	url := c.baseURL + "/api/v1/updates/" + name + "/download"

	resp, err := c.httpClient.Get(url)
	if err != nil {
		return nil, "", fmt.Errorf("download update: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read response: %w", err)
	}

	filename := name
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if idx := bytes.Index([]byte(cd), []byte("filename=")); idx >= 0 {
			fn := cd[idx+9:]
			filename = string(bytes.Trim([]byte(fn), `"`))
		}
	}

	return data, filename, nil
}

// DownloadUpdateByPath 通过签名路径下载更新包（路径包含 token 和 expires）
func (c *Client) DownloadUpdateByPath(path string) ([]byte, string, error) {
	// path 是服务器返回的签名 URL，如 /api/v1/updates/xxx/download?token=...&expires=...
	fullURL := c.baseURL + path

	resp, err := c.httpClient.Get(fullURL)
	if err != nil {
		return nil, "", fmt.Errorf("download update: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read response: %w", err)
	}

	filename := "update.bin"
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if idx := bytes.Index([]byte(cd), []byte("filename=")); idx >= 0 {
			fn := cd[idx+9:]
			filename = string(bytes.Trim([]byte(fn), `"`))
		}
	}

	return data, filename, nil
}

// GetChangelog 获取更新日志
func (c *Client) GetChangelog() (string, error) {
	url := c.baseURL + "/api/v1/updates/changelog"

	resp, err := c.httpClient.Get(url)
	if err != nil {
		return "", fmt.Errorf("get changelog: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	return string(body), nil
}

// GetNotifications 获取最新未读通知
func (c *Client) GetNotifications() (*Notification, error) {
	url := fmt.Sprintf("%s/api/v1/notifications/%s", c.baseURL, url.PathEscape(c.deviceUUID))

	httpReq, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	httpReq.Header.Set("X-Device-Token", c.token)
	// 拉取通知时顺带补充设备名称/型号/固件（API 文档第 2、5 节）
	c.setDeviceHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("get notifications: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	var result NotificationResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	// 服务端按 device_uuid 维护已读状态。如果当前用户已读过这条消息,
	// 视作"无未读通知",避免轮询时把已读消息又灌回本地缓存。
	if result.HasReadMessage {
		return nil, nil
	}
	return result.Message, nil
}

// MarkNotificationRead 标记当前设备最新未读消息为已读
func (c *Client) MarkNotificationRead() error {
	url := fmt.Sprintf("%s/api/v1/notifications/%s/read", c.baseURL, url.PathEscape(c.deviceUUID))

	httpReq, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}

	httpReq.Header.Set("X-Device-Token", c.token)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	return nil
}

// GetAnnouncement 获取站点公告
func (c *Client) GetAnnouncement() (*SiteAnnouncement, error) {
	url := c.baseURL + "/api/v1/site/announcement"

	resp, err := c.httpClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("get announcement: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	var announcement SiteAnnouncement
	if err := json.Unmarshal(body, &announcement); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	return &announcement, nil
}

// GetSiteStats 获取站点统计
func (c *Client) GetSiteStats() (*SiteStats, error) {
	url := c.baseURL + "/api/v1/site/stats"

	resp, err := c.httpClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("get stats: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server error: %d %s", resp.StatusCode, string(body))
	}

	var stats SiteStats
	if err := json.Unmarshal(body, &stats); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	return &stats, nil
}
