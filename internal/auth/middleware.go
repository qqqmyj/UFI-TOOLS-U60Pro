package auth

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/activity"
	"github.com/local/ufi-tools-u60pro/internal/config"
	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/util"
)

// 免鉴权路径精确匹配清单（与 UFI-TOOLS KanoAuth 一致）。
var exactWhitelist = map[string]struct{}{
	"/api/get_custom_head": {},
	"/api/version_info":    {},
	"/api/need_token":      {},
	"/api/get_theme":       {},
	"/api/SELinux":         {},
}

// 免鉴权路径前缀。
var prefixWhitelist = []string{
	"/api/uploads/",
}

// IsWhitelisted 报告给定 path 是否走免鉴权通道。
// 所有非 /api/ 路径（静态资源）也视为白名单。
func IsWhitelisted(path string) bool {
	if !strings.HasPrefix(path, "/api/") && path != "/api" {
		return true
	}
	if _, ok := exactWhitelist[path]; ok {
		return true
	}
	for _, p := range prefixWhitelist {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// Middleware 构造鉴权中间件。需要传入运行期 *config.Config 以读取签名密钥、
// 当前口令、是否启用密码校验等可变状态。
//
// 行为：
//   - 白名单路径直接放行；
//   - 始终校验 kano-t / kano-sign / X-Device-Token；
//   - LoginTokenEnabled 为 true 时，再校验 Authorization；
//   - LoginTokenEnabled 为 false 时，只公开 ZTE 登录握手，其余 API 要求有效登录会话；
//   - 失败统一返回 401 JSON。
func Middleware(cfg *config.Config, sessions *Sessions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 记录"有用户在用 web 面板"的活动时间戳.
			// 自动升级会查这个值, 在用户活跃时不重启进程.
			// 只对 /api/* 计数 (静态资源不算), 且鉴权失败的请求不算 (扫描器不算用户).
			countActivity := strings.HasPrefix(r.URL.Path, "/api/")

			if IsWhitelisted(r.URL.Path) {
				if countActivity {
					activity.Touch()
				}
				next.ServeHTTP(w, r)
				return
			}

			var err error
			switch {
			case cfg.LoginTokenEnabled:
				err = verify(cfg, r)
			case isPasswordLoginHandshake(r):
				err = verifyBase(cfg, r)
			default:
				err = verifyBase(cfg, r)
				if err == nil && !sessions.ValidRequest(r) {
					err = errMissingSession
				}
			}
			if err != nil {
				log.Warn("auth failed",
					"path", r.URL.Path,
					"method", r.Method,
					"err", err.Error(),
					"remote", r.RemoteAddr,
				)
				writeUnauthorized(w, err.Error())
				return
			}
			if countActivity {
				activity.Touch()
			}
			next.ServeHTTP(w, r)
		})
	}
}

// 错误集合：暴露给客户端的文本不应泄露内部细节。
var (
	errMissingTimestamp   = errors.New("missing kano-t header")
	errInvalidTimestamp   = errors.New("invalid kano-t header")
	errClockSkew          = errors.New("kano-t out of allowed clock skew")
	errMissingSign        = errors.New("missing kano-sign header")
	errBadSign            = errors.New("bad signature")
	errMissingAuth        = errors.New("missing Authorization header")
	errBadAuth            = errors.New("bad credential")
	errMissingDeviceToken = errors.New("missing X-Device-Token header")
	errBadDeviceToken     = errors.New("bad device token")
	errMissingSession     = errors.New("missing or expired login session")
)

func verify(cfg *config.Config, r *http.Request) error {
	if err := verifyBase(cfg, r); err != nil {
		return err
	}

	// 用户口令校验：Authorization 必须匹配 cfg.LoginTokenSHA256。
	got := strings.TrimSpace(r.Header.Get("Authorization"))
	if got == "" {
		got = strings.TrimSpace(r.Header.Get("kano-Authorization"))
	}
	if got == "" {
		return errMissingAuth
	}
	got = strings.ToLower(strings.TrimPrefix(got, "Bearer "))
	stored := strings.ToLower(strings.TrimSpace(cfg.LoginTokenSHA256))
	if stored == "" {
		return errBadAuth
	}
	if !constTimeEqualString(util.SHA256HexString(got), util.SHA256HexString(stored)) &&
		!constTimeEqualString(got, stored) {
		return errBadAuth
	}
	return nil
}

func verifyBase(cfg *config.Config, r *http.Request) error {
	kanoT := r.Header.Get("kano-t")
	if kanoT == "" {
		return errMissingTimestamp
	}
	ts, err := strconv.ParseInt(kanoT, 10, 64)
	if err != nil {
		return errInvalidTimestamp
	}
	if cfg.SignClockSkewSeconds > 0 {
		now := time.Now().UnixMilli()
		skewMs := cfg.SignClockSkewSeconds * 1000
		if ts < now-skewMs || ts > now+skewMs {
			return errClockSkew
		}
	}

	candidate := r.Header.Get("kano-sign")
	if candidate == "" {
		return errMissingSign
	}
	signPath := r.URL.EscapedPath()
	if !VerifySign(cfg.SignSecret, r.Method, signPath, kanoT, candidate) {
		return errBadSign
	}

	// 系统预设身份口令验证：X-Device-Token 必须匹配 cfg.DeviceToken。
	deviceToken := strings.TrimSpace(r.Header.Get("X-Device-Token"))
	if deviceToken == "" {
		return errMissingDeviceToken
	}
	expectedToken := strings.TrimSpace(cfg.DeviceToken)
	if expectedToken == "" || !constTimeEqualString(deviceToken, expectedToken) {
		return errBadDeviceToken
	}

	return nil
}

const maxLoginBodyBytes = 8 << 10

func isPasswordLoginHandshake(r *http.Request) bool {
	path := r.URL.Path
	if path != "/api/goform/goform_get_cmd_process" &&
		path != "/goform/goform_get_cmd_process" &&
		path != "/api/goform/goform_set_cmd_process" &&
		path != "/goform/goform_set_cmd_process" {
		return false
	}
	if r.Method == http.MethodGet {
		return r.URL.Query().Get("cmd") == "LD"
	}
	if r.Method != http.MethodPost || r.Body == nil {
		return false
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxLoginBodyBytes+1))
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || len(body) > maxLoginBodyBytes {
		return false
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return false
	}
	switch values.Get("goformId") {
	case "LOGIN", "LOGIN_MULTI_USER":
		return true
	default:
		return false
	}
}

func writeUnauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"ok":false,"error":"unauthorized","reason":"` + jsonEscape(msg) + `"}`))
}

func constTimeEqualString(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func jsonEscape(s string) string {
	r := strings.NewReplacer(
		"\\", "\\\\",
		`"`, `\"`,
		"\n", `\n`,
		"\r", `\r`,
	)
	return r.Replace(s)
}
