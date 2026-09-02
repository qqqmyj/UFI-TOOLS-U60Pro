package api

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/ota"
)

// 阶段 7：OTA 自更新。
//
// 真正的下载/校验/原子替换/自重启核心实现已抽到 internal/ota,
// 本文件只负责把 HTTP 入口接到那一套上, 让后台自动升级(internal/plugin)
// 能复用同一份状态机和安装流程。
//
// 前端契约保持不变:
//
//	POST /api/download_update           body={"url":"<远端 URL>"}
//	  - 立即返回 success；后台 goroutine 开始下载
//	GET  /api/download_update_status    → {"status":"idle|downloading|done|error","percent":N}
//	POST /api/install_update            → 校验下载好的文件 → 替换二进制 → syscall.Exec 自重启
//	GET  /api/check_update              → 从插件商店获取更新包列表

// handleCheckUpdate: GET /api/check_update (需鉴权)
//
// 从新的插件商店服务器获取更新包列表
func (h *Deps) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	if h.Plugin == nil {
		writeError(w, "插件商店服务未启用")
		return
	}

	updates, err := h.Plugin.CheckUpdate()
	if err != nil {
		log.Warn("check_update error", "err", err)
		writeError(w, "请求出错")
		return
	}

	// 获取更新日志
	changelog, _ := h.Plugin.GetChangelog()
	serverURL := h.Plugin.GetServerURL()

	hasUpdate := len(updates) > 0
	var latestName string
	var downloadURL string
	if hasUpdate {
		latestName = updates[0].Name
		// 拼接服务器域名 + 签名路径 = 完整下载 URL。
		// 兼容两种返回值: 服务端给绝对 URL(http(s)://...) 直接使用;
		// 给相对路径再拼 server URL,避免出现 https://host/https://host/... 这种死链。
		dlPath := updates[0].DownloadURL
		switch {
		case strings.HasPrefix(dlPath, "http://"), strings.HasPrefix(dlPath, "https://"):
			downloadURL = dlPath
		default:
			serverURL = strings.TrimRight(serverURL, "/")
			if !strings.HasPrefix(dlPath, "/") {
				dlPath = "/" + dlPath
			}
			downloadURL = serverURL + dlPath
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"result":       "success",
		"has_update":   hasUpdate,
		"updates":      updates,
		"changelog":    changelog,
		"name":         latestName,
		"download_url": downloadURL,
	})
}

func fetchChangelog(client *http.Client, base string) (string, error) {
	resp, err := client.Get(base + "/d/UFI-TOOLS-UPDATE/changelog.txt")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("changelog http %d", resp.StatusCode)
	}
	buf, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", err
	}
	return string(buf), nil
}

// handleDownloadUpdate: POST /api/download_update (需鉴权)
//
// 请求体：{"url":"<https URL>"}
//
// 行为：立即返回 {result:"success"}，后台 goroutine 下载文件到
// {data_dir}/upgrade.bin。前端轮询 /api/download_update_status 看进度。
func (h *Deps) handleDownloadUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	dst := filepath.Join(h.Cfg.DataDir, "upgrade.bin")
	if err := ota.StartDownload(body.URL, dst); err != nil {
		writeError(w, err.Error())
		return
	}
	writeOK(w)
}

// handleDownloadUpdateStatus: GET /api/download_update_status (需鉴权)
//
// 响应：{status,percent,error?}
func (h *Deps) handleDownloadUpdateStatus(w http.ResponseWriter, r *http.Request) {
	s := ota.GetStatus()
	resp := map[string]any{
		"status":  s.Status,
		"percent": s.Percent,
	}
	if s.Error != "" {
		resp["error"] = "error"
		resp["message"] = s.Error
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleInstallUpdate: POST /api/install_update (需鉴权)
//
// 1. 校验下载产物存在且 > 1MB（粗略 sanity）；
// 2. 复制成 target.new、chmod +x；
// 3. rename 原子替换；
// 4. 用 syscall.Exec 重新执行自身二进制，实现原地重启。
func (h *Deps) handleInstallUpdate(w http.ResponseWriter, r *http.Request) {
	s := ota.GetStatus()
	if s.Status != "done" || s.DLPath == "" {
		writeError(w, "no completed download to install")
		return
	}
	if err := ota.Install(s.DLPath); err != nil {
		log.Warn("install failed", "err", err)
		writeError(w, err.Error())
		return
	}
	// 异步重启自己，给 HTTP 响应留时间发回客户端。
	go func() {
		time.Sleep(1 * time.Second)
		// syscall.Exec 直接替换 process image, defer 不会执行,
		// 所以这里必须显式停掉 ttyd 子进程; 否则它带着 Setsid 单独活下来,
		// 新进程起来后会因 1146 已被占用而无法重新拉起.
		if h.TTYD != nil {
			if err := h.TTYD.Stop(); err != nil {
				log.Warn("ttyd stop before exec failed (continuing)", "err", err)
			}
		}
		if err := ota.Restart(); err != nil {
			log.Warn("ota restart failed, exiting", "err", err)
			// syscall.Exec 失败时显式退出, 让 supervisor 拉起来.
			panic("ota.Restart failed: " + err.Error())
		}
	}()
	writeOK(w)
}
