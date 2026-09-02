package api

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/util"
)

// commonWeakTokens 是被认为是"弱口令"的明文集合（sha256-hex 后写入此 set）。
// 与 UFI-TOOLS 偏好里 is_weak_token=true 的默认行为一致。
var commonWeakTokens = map[string]struct{}{
	util.SHA256HexString("admin"):    {},
	util.SHA256HexString("password"): {},
	util.SHA256HexString("12345678"): {},
	util.SHA256HexString("00000000"): {},
	util.SHA256HexString(""):         {},
}

// handleNeedToken: GET /api/need_token (公开)
//
// 前端启动时探测：是否启用了口令校验。
// 响应：{"need_token": true/false, "device_token": "..."}
func (h *Deps) handleNeedToken(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"need_token":   h.Cfg.LoginTokenEnabled,
		"device_token": h.Cfg.DeviceToken,
	})
}

// handleLoginTokenConfigGet / Post expose the developer-menu switch.
// The routes still pass through auth middleware: token mode requires the UFI
// token, while password-only mode requires a valid ZTE login session.
func (h *Deps) handleLoginTokenConfigGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": h.Cfg.LoginTokenEnabled,
	})
}

func (h *Deps) handleLoginTokenConfigPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := readJSON(r, &body); err != nil || body.Enabled == nil {
		writeError(w, "invalid json body")
		return
	}

	previous := h.Cfg.LoginTokenEnabled
	h.Cfg.LoginTokenEnabled = *body.Enabled
	if err := h.Cfg.Save(); err != nil {
		h.Cfg.LoginTokenEnabled = previous
		log.Error("save login token mode failed", "err", err)
		writeError(w, "save failed")
		return
	}
	log.Info("login token mode updated", "ip", clientIP(r), "enabled", *body.Enabled)
	writeJSON(w, http.StatusOK, map[string]any{
		"result":  "success",
		"enabled": *body.Enabled,
	})
}

// handleIsWeakToken: GET /api/is_weak_token (需鉴权)
//
// 响应：{"is_weak_token": true/false}
func (h *Deps) handleIsWeakToken(w http.ResponseWriter, r *http.Request) {
	_, weak := commonWeakTokens[strings.ToLower(strings.TrimSpace(h.Cfg.LoginTokenSHA256))]
	writeJSON(w, http.StatusOK, map[string]any{
		"is_weak_token": weak,
	})
}

// handleSetToken: POST /api/set_token (需鉴权)
//
// 请求体：{"token":"新口令明文"}
// 限制：长度 >=8、必须同时含字母与数字；但允许恢复出厂默认口令 "admin"。
//
// 响应：成功 {"result":"success"}；失败 {"result":"failed","error":"..."}
func (h *Deps) handleSetToken(w http.ResponseWriter, r *http.Request) {
	if !h.Cfg.LoginTokenEnabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"result": "failed",
			"error":  "login token is disabled",
		})
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	token := strings.TrimSpace(body.Token)

	if err := validateNewToken(token); err != nil {
		writeError(w, err.Error())
		return
	}

	h.Cfg.LoginTokenSHA256 = util.SHA256HexString(token)
	h.Cfg.LoginTokenEnabled = true
	if err := h.Cfg.Save(); err != nil {
		log.Error("save config failed", "err", err)
		writeError(w, "save failed")
		return
	}
	// 把新 hash 同步给 ttyd login.sh 的口令文件; 下一次 ttyd 会话即生效.
	if h.TTYD != nil {
		if err := h.TTYD.SyncAuth(h.Cfg.LoginTokenSHA256); err != nil {
			log.Warn("ttyd sync auth failed", "err", err)
		}
	}
	log.Info("login token updated", "ip", clientIP(r), "restored_default", isDefaultLoginToken(token))
	writeOK(w)
}

// handleUpdateAdminPwd: POST /api/update_admin_pwd (需鉴权)
//
// UFI-TOOLS 原项目用来设"ADMIN_PWD"——这是用于网络 ADB 自启的密码，
// 在 U60Pro 上无 ADB，所以只把它当做"管理密码"占位字段持久化下来即可。
//
// 请求体：{"password":"..."}
func (h *Deps) handleUpdateAdminPwd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	pwd := strings.TrimSpace(body.Password)
	if pwd == "" {
		writeError(w, "empty password")
		return
	}
	if err := h.Store.Set("admin_pwd_sha256", util.SHA256HexString(pwd)); err != nil {
		writeError(w, "save failed")
		return
	}
	writeOK(w)
}

// isDefaultLoginToken 是否为出厂默认口令 "admin"（允许用户改回默认）。
func isDefaultLoginToken(token string) bool {
	return strings.EqualFold(strings.TrimSpace(token), "admin")
}

// validateNewToken 校验 set_token 接受的新口令字符串。
//
// 规则：
//   - 允许恢复出厂默认口令 "admin"（否则改复杂口令后无法回到文档所述默认值）；
//   - 其它口令：长度 ≥ 8、至少含一个字母与一个数字；
//   - 仍拒绝 password / 12345678 等其它常见弱口令（admin 除外）。
func validateNewToken(token string) error {
	if isDefaultLoginToken(token) {
		return nil
	}
	if len(token) < 8 {
		return errTokenTooShort
	}
	var hasLetter, hasDigit bool
	for _, r := range token {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return errTokenWeak
	}
	if _, weak := commonWeakTokens[util.SHA256HexString(token)]; weak {
		return errTokenWeak
	}
	return nil
}

type tokenError string

func (e tokenError) Error() string { return string(e) }

const (
	errTokenTooShort = tokenError("token too short, need >=8 chars")
	errTokenWeak     = tokenError("token too weak, need letter + digit and not common")
)
