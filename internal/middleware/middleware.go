// Package middleware 提供项目通用 HTTP 中间件。
//
// 顺序约定（自外向内）：Recover → Log → CORS → Auth → 业务 handler。
// Auth 由 internal/auth 包提供，不放本包；本包只放与鉴权无关的横切关注点。
package middleware

import (
	"net/http"
	"runtime/debug"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// Chain 把多个中间件按外层到内层的顺序套到一个 handler 上。
// 例如 Chain(h, Recover, Log) 等价于 Recover(Log(h))。
func Chain(h http.Handler, mws ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// Recover 捕获 handler 中的 panic，记录堆栈并返回 500。
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Error("panic recovered",
					"path", r.URL.Path,
					"method", r.Method,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Log 记录每个请求的关键信息：方法、路径、状态码、耗时、远端地址。
func Log(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		log.Info("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"duration", time.Since(start).String(),
			"remote", r.RemoteAddr,
		)
	})
}

// CORS 是一个简易的全开 CORS 中间件，与原 UFI-TOOLS 行为一致。
// 注意：生产部署上建议改用更严格的来源校验；这里先与前端兼容。
func CORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, kano-t, kano-sign, kano-cookie, kano-authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// statusRecorder 记录响应状态码。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}
