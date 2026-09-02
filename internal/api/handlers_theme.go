package api

import (
	"encoding/json"
	"net/http"
)

// 主题与自定义头部接口（阶段 2 最小可用版，阶段 6 再补上传）。

// handleGetTheme: GET /api/get_theme (公开)
//
// 返回前端可消费的 key/value 主题映射。第一次启动时返回空对象 `{}`。
func (h *Deps) handleGetTheme(w http.ResponseWriter, r *http.Request) {
	raw := h.Store.GetDefault("theme", "")
	if raw == "" {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	var theme map[string]any
	if err := json.Unmarshal([]byte(raw), &theme); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	writeJSON(w, http.StatusOK, theme)
}

// handleSetTheme: POST /api/set_theme (需鉴权)
//
// 请求体：任意 JSON 对象（key/value），原样落地。
// 阶段 2 不做字段校验。
func (h *Deps) handleSetTheme(w http.ResponseWriter, r *http.Request) {
	var theme map[string]any
	if err := readJSON(r, &theme); err != nil {
		writeError(w, "invalid json body")
		return
	}
	buf, err := json.Marshal(theme)
	if err != nil {
		writeError(w, "marshal failed")
		return
	}
	if err := h.Store.Set("theme", string(buf)); err != nil {
		writeError(w, "save failed")
		return
	}
	writeOK(w)
}

// handleGetCustomHead: GET /api/get_custom_head (公开)
//
// 响应：{"text":"<HTML/JS 字符串>"}
// 首次为空字符串。
func (h *Deps) handleGetCustomHead(w http.ResponseWriter, r *http.Request) {
	text := h.Store.GetDefault("custom_head", "")
	writeJSON(w, http.StatusOK, map[string]any{
		"text": text,
	})
}

// handleSetCustomHead: POST /api/set_custom_head (需鉴权)
//
// 请求体：{"text":"..."}
// 限制：≤5MB（与 UFI-TOOLS 一致；本阶段不严格强制，只在超过时拒绝）。
func (h *Deps) handleSetCustomHead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	if len(body.Text) > customHeadMaxBytes {
		writeError(w, "text too large")
		return
	}
	if err := h.Store.Set("custom_head", body.Text); err != nil {
		writeError(w, "save failed")
		return
	}
	writeOK(w)
}

const customHeadMaxBytes = 5 * 1024 * 1024
