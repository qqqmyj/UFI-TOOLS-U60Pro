package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/shell"
)

// 内置 Hosts 管理 + 首次运行自动添加"ZTE 更新/遥测屏蔽"。
// 备份位置与原插件一致(/data/plugins/hosts/hosts.bak), 迁移无感。
const (
	hostsFile       = "/etc/hosts"
	hostsBackupDir  = "/data/plugins/hosts"
	hostsBackup     = hostsBackupDir + "/hosts.bak"
	hostsZteInitKey = "hosts_zte_initialized" // 首次自动添加已执行(一次性)
	// zteMarkStartPrefix 是屏蔽块起始行前缀, 兼容新旧两种写法:
	//   新 "# --- ZTE 系统更新 / 遥测 屏蔽 ---" 与旧 "... 屏蔽 (按需删改) ---"。
	// 检测/移除按此前缀匹配; 新增时用 zteBlockPreset(新写法)。前端 HOSTS_ZTE_START_PREFIX 需与此一致。
	zteMarkStartPrefix = "# --- ZTE 系统更新 / 遥测 屏蔽"
	zteMarkEnd         = "# --- end ZTE block ---"
)

const zteBlockPreset = `# --- ZTE 系统更新 / 遥测 屏蔽 ---
127.0.0.1  ctm.zte.com.cn
127.0.0.1  report.server.nubia.cn
127.0.0.1  www.myzte.cn
127.0.0.1  myzte.cn
127.0.0.1  ztedevice.com
127.0.0.1  rot-dispatch-asia.ztesmarthome.com
127.0.0.1  ztesmarthome.com
127.0.0.1  61.145.136.87
127.0.0.1  zx.zte.com.cn
127.0.0.1  ztems.com
127.0.0.1  seecom.com.cn
127.0.0.1  ufi.seecom.com.cn
127.0.0.1  dmcn.ztems.com
127.0.0.1  36.133.8.210
# --- end ZTE block ---
`

func hostsHasZte(t string) bool { return strings.Contains(t, zteMarkStartPrefix) }

// hostsStripZte 删掉 ZTE 屏蔽块(含首尾注释)。
func hostsStripZte(t string) string {
	var out []string
	inb := false
	for _, ln := range strings.Split(t, "\n") {
		s := strings.TrimSpace(ln)
		if !inb && strings.HasPrefix(s, zteMarkStartPrefix) {
			inb = true
			continue
		}
		if inb {
			if s == zteMarkEnd {
				inb = false
			}
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

// hostsAppendZte 追加 ZTE 屏蔽块(已存在则原样返回)。
func hostsAppendZte(t string) string {
	if hostsHasZte(t) {
		return t
	}
	if t != "" && !strings.HasSuffix(t, "\n") {
		t += "\n"
	}
	if t != "" {
		t += "\n"
	}
	return t + zteBlockPreset
}

func readHostsFile() string {
	b, err := os.ReadFile(hostsFile)
	if err != nil {
		return ""
	}
	return string(b)
}

// writeHostsFile 先把当前内容备份到 hostsBackup, 再落盘。
func writeHostsFile(text string) error {
	_ = os.MkdirAll(hostsBackupDir, 0o755)
	if cur, err := os.ReadFile(hostsFile); err == nil {
		_ = os.WriteFile(hostsBackup, cur, 0o644)
	}
	return os.WriteFile(hostsFile, []byte(text), 0o644)
}

func dnsmasqPresent() bool {
	_, err := os.Stat("/etc/init.d/dnsmasq")
	return err == nil
}

// reloadDnsmasqIfPresent 有 dnsmasq 就 reload(失败退 restart), 无则不动(libc 直接解析 hosts)。
func reloadDnsmasqIfPresent(ctx context.Context) {
	if !dnsmasqPresent() {
		return
	}
	if _, err := shell.Run(ctx, 8*time.Second, "/etc/init.d/dnsmasq", "reload"); err != nil {
		_, _ = shell.Run(ctx, 8*time.Second, "/etc/init.d/dnsmasq", "restart")
	}
}

// StartHostsInit 首次运行内置"ZTE 更新屏蔽": 未初始化过 且 当前 hosts 里还没有屏蔽块,
// 就把屏蔽块写进 /etc/hosts 并刷新 dnsmasq。**一次性**(用 config 标记 hosts_zte_initialized),
// 之后开机永不再动 hosts —— 用户日后手动移除也不会被二次添加。后台执行, 不阻塞启动。
func (h *Deps) StartHostsInit(ctx context.Context) {
	go func() {
		if h.Store == nil {
			return
		}
		if h.Store.ConfigGetDefault(hostsZteInitKey, "0") == "1" {
			return // 已初始化过(一次性), 之后永不再动 hosts
		}
		cur := readHostsFile()
		if !hostsHasZte(cur) {
			if err := writeHostsFile(hostsAppendZte(cur)); err != nil {
				return // 写失败(只读等), 下次开机再试(不置 init 标记)
			}
			reloadDnsmasqIfPresent(ctx)
		}
		h.Store.ConfigSet(hostsZteInitKey, "1")
	}()
}

// handleHostsGet: GET /api/hosts —— 返回 hosts 内容与状态。
func (h *Deps) handleHostsGet(w http.ResponseWriter, r *http.Request) {
	content := readHostsFile()
	_, bakErr := os.Stat(hostsBackup)
	writeJSON(w, http.StatusOK, map[string]any{
		"success":    true,
		"content":    content,
		"has_zte":    hostsHasZte(content),
		"has_backup": bakErr == nil,
		"dnsmasq":    dnsmasqPresent(),
		"zte_preset": zteBlockPreset,
	})
}

// handleHostsPost: POST /api/hosts  {content, reload}
func (h *Deps) handleHostsPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content string `json:"content"`
		Reload  bool   `json:"reload"`
	}
	if err := readJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "invalid request body"})
		return
	}
	if err := writeHostsFile(body.Content); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"success": false, "error": err.Error()})
		return
	}
	if body.Reload {
		reloadDnsmasqIfPresent(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// handleHostsRestore: POST /api/hosts_restore —— 从 .bak 恢复。
func (h *Deps) handleHostsRestore(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(hostsBackup)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"success": false, "error": "没有备份可恢复"})
		return
	}
	if err := os.WriteFile(hostsFile, b, 0o644); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"success": false, "error": err.Error()})
		return
	}
	reloadDnsmasqIfPresent(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
