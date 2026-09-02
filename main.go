// Package main 是 ufi-server 的设备端对接示例。
//
// 这一个文件演示了设备端完整生命周期：
//
//	1. 首次启动：生成 UUID（或读已有的），调用 /devices/register 拿到 X-Device-Token，
//	   持久化到本地（示例里是 state.json，真实设备建议放 SQLite）。
//	2. 心跳/拉消息：GET /notifications/{uuid}，顺带把 device_name/model/firmware
//	   塞进 X-Device-* 头里——服务端会 upsert 完整设备信息，省一次单独的 /report。
//	3. 已读：POST /notifications/{uuid}/read。
//	4. 检查更新：GET /updates?uuid=&model=，按 min_version + 当前 app_ver 判断是否需要升级。
//	5. 下载安装包并校验 SHA256，避免半包/中间人篡改。
//
// 复制本文件到设备项目里，按需要替换 baseURL / appVer / model / firmware 即可。
//
// 用法：
//
//	go run ./examples/device-client -server https://your-host -app-ver 1.0.0
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ── 持久化的设备身份 ──

// State 是设备端需要持久化的最少信息。
// 真实设备建议存进设备自带的 SQLite（你贴过的 /data/ufi-tools/data/ufi-tools.db），
// 这里为简洁用 JSON 文件演示。注意 Token 是高敏感字段，文件权限要 0600。
type State struct {
	UUID  string `json:"uuid"`
	Token string `json:"token"` // X-Device-Token 明文；服务端只存 sha256
}

func loadState(path string) (*State, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &State{}, nil
		}
		return nil, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *State) save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(path, b, 0o600)
}

// ── 客户端 ──

// Client 负责与中央服务器通信。
// 所有方法都接受 context.Context 以便上层做超时 / 取消。
type Client struct {
	BaseURL    string // 形如 https://api.example.com，末尾不带 /
	HTTP       *http.Client
	State      *State
	StatePath  string // 用于 token 轮换后回写
	AppVersion string
	DeviceName string
	Model      string
	Firmware   string
}

func NewClient(baseURL string, st *State, statePath string) *Client {
	return &Client{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		State:     st,
		StatePath: statePath,
	}
}

// doJSON 发送 JSON 请求并解析 JSON 响应。
// 自动带上 X-Device-Token（若已有）；非 2xx 时把服务端的 message 包成 error 返回。
func (c *Client) doJSON(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.State != nil && c.State.Token != "" {
		req.Header.Set("X-Device-Token", c.State.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20)) // 4MB 防御
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(respBytes, &e)
		if e.Message == "" {
			e.Message = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("%s %s → %d: %s", method, path, resp.StatusCode, e.Message)
	}
	if out != nil {
		return json.Unmarshal(respBytes, out)
	}
	return nil
}

// ── 设备身份 ──

// Register 首次注册 / token 轮换。
//
// 服务端语义（参考 internal/api/notification.go handleDeviceRegister）：
//   - 该 uuid 未注册过 token：直接发新 token；
//   - 已注册：必须出示当前 X-Device-Token，校验通过后轮换为新 token。
//
// 不带 token 又访问已注册的 uuid 会被 401 拒绝——攻击者抢不走别人的 UUID。
func (c *Client) Register(ctx context.Context) error {
	if c.State.UUID == "" {
		return errors.New("State.UUID 为空，请先生成 UUID")
	}
	var resp struct {
		Code  int    `json:"code"`
		Token string `json:"token"`
	}
	body := map[string]string{"uuid": c.State.UUID}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/devices/register", body, &resp); err != nil {
		return err
	}
	if resp.Token == "" {
		return errors.New("register: 服务端未返回 token")
	}
	c.State.Token = resp.Token
	return c.State.save(c.StatePath)
}

// Report 上报完整设备信息。
//
// GetMessage 已经能顺带带这些字段进 X-Device-* 头，所以这个端点通常不必单独调；
// 留作"主动刷一次"的兜底（设备改名、固件升级后立刻上报）。
func (c *Client) Report(ctx context.Context) error {
	body := map[string]string{
		"uuid":        c.State.UUID,
		"device_name": c.DeviceName,
		"model":       c.Model,
		"firmware":    c.Firmware,
		"app_ver":     c.AppVersion,
	}
	var resp struct {
		Code int `json:"code"`
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/devices/report", body, &resp)
}

// ── 消息 ──

// Message 是服务端推送的一条通知。
type Message struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}

// GetMessage 拉取最新未读消息（同时顺带 upsert 本设备信息）。
//
// 返回 (msg=nil, ok=true) 表示没有未读；(msg!=nil, ok=true) 表示有新消息。
// 把 device_name / model / firmware 放进 X-Device-* 头，服务端会做完整 upsert，
// 这样 admin 端的"设备管理"立刻能看到最新字段。
func (c *Client) GetMessage(ctx context.Context) (*Message, bool, error) {
	if c.State.UUID == "" {
		return nil, false, errors.New("尚未注册")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		c.BaseURL+"/api/v1/notifications/"+url.PathEscape(c.State.UUID), nil)
	req.Header.Set("X-Device-Token", c.State.Token)
	if c.DeviceName != "" {
		req.Header.Set("X-Device-Name", c.DeviceName)
	}
	if c.Model != "" {
		req.Header.Set("X-Device-Model", c.Model)
	}
	if c.Firmware != "" {
		req.Header.Set("X-Device-Firmware", c.Firmware)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("GET notifications → %d", resp.StatusCode)
	}
	var body struct {
		Message         *Message `json:"message"`
		HasReadMessage  bool     `json:"has_read_message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, false, err
	}
	return body.Message, true, nil
}

// MarkAllRead 一次性把本设备所有未读消息标记为已读。
func (c *Client) MarkAllRead(ctx context.Context) error {
	var resp struct {
		Code int `json:"code"`
	}
	return c.doJSON(ctx, http.MethodPost,
		"/api/v1/notifications/"+url.PathEscape(c.State.UUID)+"/read", nil, &resp)
}

// ── 更新 ──

// UpdatePackage 对应服务端 updateFile（参考 internal/api/updates.go）。
type UpdatePackage struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Modified    string `json:"modified"`
	Version     string `json:"version"`
	Description string `json:"description"`
	SHA256      string `json:"sha256"`
	Mandatory   bool   `json:"mandatory"`
	MinVersion  string `json:"min_version"`
	DownloadURL string `json:"download_url"`
}

// CheckUpdates 查询面向本设备的更新包列表。
//
// 服务端的优先级（高→低）：target_uuid 命中 > target_model 命中 > 全广播。
// 所以一定要把 uuid 带上，否则 UUID 定向的更新看不到。
func (c *Client) CheckUpdates(ctx context.Context) ([]UpdatePackage, error) {
	q := url.Values{}
	if c.State.UUID != "" {
		q.Set("uuid", c.State.UUID)
	}
	if c.Model != "" {
		q.Set("model", c.Model)
	}
	var resp struct {
		Code int             `json:"code"`
		Data []UpdatePackage `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/updates?"+q.Encode(), nil, &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// PickUpdate 在候选列表里挑出"需要安装"的那个包。
//
// 规则：
//   - mandatory=true 强制更新——只要 version 跟当前不一致就装；
//   - 否则若 min_version 比当前版本新，就装最新的那个；
//   - 否则若有任何 version 比当前新，就装最新的（"被动升级"策略，可改成只装强制）。
//
// 返回 nil 表示无需更新。
func PickUpdate(list []UpdatePackage, current string) *UpdatePackage {
	if len(list) == 0 {
		return nil
	}
	var newest *UpdatePackage
	for i := range list {
		u := &list[i]
		if u.Version == "" {
			continue
		}
		if u.Mandatory {
			if cmpVer(u.Version, current) != 0 {
				return u
			}
			continue
		}
		if u.MinVersion != "" && cmpVer(current, u.MinVersion) < 0 {
			if newest == nil || cmpVer(u.Version, newest.Version) > 0 {
				newest = u
			}
			continue
		}
		if cmpVer(u.Version, current) > 0 {
			if newest == nil || cmpVer(u.Version, newest.Version) > 0 {
				newest = u
			}
		}
	}
	return newest
}

// cmpVer 比较语义化版本 a vs b：a<b 返回 -1，a==b 返回 0，a>b 返回 1。
// 忽略前缀 "v"；多余部分（如 "1.0.0-beta"）作为字符串后缀比较。
func cmpVer(a, b string) int {
	a = strings.TrimPrefix(strings.TrimSpace(a), "v")
	b = strings.TrimPrefix(strings.TrimSpace(b), "v")
	if a == b {
		return 0
	}
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var ai, bi int
		if i < len(as) {
			ai, _ = strconv.Atoi(numericPrefix(as[i]))
		}
		if i < len(bs) {
			bi, _ = strconv.Atoi(numericPrefix(bs[i]))
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	if a < b {
		return -1
	}
	return 1
}

func numericPrefix(s string) string {
	for i, r := range s {
		if r < '0' || r > '9' {
			return s[:i]
		}
	}
	return s
}

// DownloadUpdate 把更新包下载到 dst 并校验 SHA256。
// dst 是绝对路径，函数会创建中间目录、原子写入（先写 dst+".part" 再 rename）。
func (c *Client) DownloadUpdate(ctx context.Context, u UpdatePackage, dst string) error {
	if u.DownloadURL == "" {
		return errors.New("更新包无 download_url")
	}
	if u.SHA256 == "" {
		return errors.New("更新包无 sha256，拒绝下载（防中间人）")
	}
	// download_url 可能是相对路径（本地模式）或绝对（OpenList 模式）。
	dlURL := u.DownloadURL
	if strings.HasPrefix(dlURL, "/") {
		dlURL = c.BaseURL + dlURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败 %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	part := dst + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	// io.MultiWriter 让磁盘写入和哈希计算同步完成，避免读两遍。
	if _, err := io.Copy(io.MultiWriter(f, h), resp.Body); err != nil {
		f.Close()
		os.Remove(part)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	want := strings.ToLower(strings.TrimSpace(u.SHA256))
	if got != want {
		os.Remove(part)
		return fmt.Errorf("SHA256 不匹配：got %s, want %s", got, want)
	}
	return os.Rename(part, dst)
}

// GetChangelog 拉取全局更新日志（changelog.txt 的原始内容）。
func (c *Client) GetChangelog(ctx context.Context) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		c.BaseURL+"/api/v1/updates/changelog", nil)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("changelog → %d", resp.StatusCode)
	}
	var body struct {
		Code    int    `json:"code"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	return body.Content, nil
}

// ── UUID 生成（首次启动用） ──

// newUUIDv4 用 crypto/rand 生成 RFC 4122 UUID v4。
// 真实设备建议用一个稳定来源（MAC 派生、出厂烧录、TPM）以便重装系统后 UUID 不变。
func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant RFC4122
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// ── main 示例 ──

func main() {
	var (
		server     = flag.String("server", "http://localhost:8080", "中央服务器地址")
		statePath  = flag.String("state", "./state.json", "本地身份文件路径")
		appVer     = flag.String("app-ver", "1.0.0", "当前 app 版本")
		model      = flag.String("model", "UFI-DEMO", "设备机型")
		firmware   = flag.String("firmware", "fw-1.0", "固件版本")
		deviceName = flag.String("device-name", "demo-"+runtime.GOOS, "设备显示名")
		download   = flag.String("download-dir", "./downloads", "更新包下载目录")
		dryRun     = flag.Bool("dry-run", false, "只检查不下载")
	)
	flag.Parse()

	st, err := loadState(*statePath)
	must(err)

	// 1. 第一次跑生成 UUID 并注册；之后跑只会跳过这一段。
	if st.UUID == "" {
		uuid, err := newUUIDv4()
		must(err)
		st.UUID = uuid
		must(st.save(*statePath))
		fmt.Println("生成新 UUID:", st.UUID)
	}

	c := NewClient(*server, st, *statePath)
	c.AppVersion = *appVer
	c.Model = *model
	c.Firmware = *firmware
	c.DeviceName = *deviceName

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if st.Token == "" {
		fmt.Println("注册设备 ...")
		must(c.Register(ctx))
		fmt.Println("token 已下发并保存到", *statePath)
	}

	// 2. 主动上报一次（GetMessage 也会带上 X-Device-*，但这里展示 /report）。
	if err := c.Report(ctx); err != nil {
		// token 失效（401）的典型恢复：重新 Register；这里只演示日志。
		fmt.Fprintln(os.Stderr, "report 失败：", err)
	}

	// 3. 拉一次最新未读消息。
	msg, ok, err := c.GetMessage(ctx)
	must(err)
	if ok && msg != nil {
		fmt.Printf("[消息] %s\n  → %s\n  （%s）\n", msg.Title, msg.Content, msg.CreatedAt)
		// 演示已读流程；真实设备应在用户确认后再标已读。
		must(c.MarkAllRead(ctx))
		fmt.Println("已标记全部已读")
	} else {
		fmt.Println("没有未读消息")
	}

	// 4. 检查更新。
	pkgs, err := c.CheckUpdates(ctx)
	must(err)
	fmt.Printf("候选更新包：%d 个\n", len(pkgs))
	target := PickUpdate(pkgs, *appVer)
	if target == nil {
		fmt.Println("当前已是最新")
		return
	}
	fmt.Printf("待升级 → %s v%s (mandatory=%v size=%d sha256=%s)\n",
		target.Name, target.Version, target.Mandatory, target.Size, target.SHA256)
	if *dryRun {
		return
	}

	// 5. 下载 + SHA256 校验。
	dst := filepath.Join(*download, target.Name)
	fmt.Println("下载到", dst, "...")
	must(c.DownloadUpdate(ctx, *target, dst))
	fmt.Println("下载并校验完成")
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "致命错误：", err)
		os.Exit(1)
	}
}