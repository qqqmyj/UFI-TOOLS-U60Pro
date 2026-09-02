// Package server 封装 HTTP 服务的启动、优雅退出与超时设置。
//
// 使用方式：
//
//	srv := server.New(addr, handler)
//	if err := srv.Run(ctx); err != nil { ... }
//
// Run 在收到 ctx.Done() 后会在 15s 内完成所有 in-flight 请求并返回。
package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// 默认超时常量。
const (
	readHeaderTimeout = 10 * time.Second
	writeTimeout      = 60 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 15 * time.Second
)

// Server 包装 *http.Server 以暴露 Run/Shutdown。
type Server struct {
	hs *http.Server
}

// New 创建一个绑定 addr 并使用 handler 的 Server。
// WriteTimeout 默认 60s，对流式接口（speedtest、lan upload/download）
// 调用方应自行用更长的 ctx 或单独走另一个不带 WriteTimeout 的 server。
func New(addr string, handler http.Handler) *Server {
	return &Server{
		hs: &http.Server{
			Addr:              addr,
			Handler:           handler,
			ReadHeaderTimeout: readHeaderTimeout,
			WriteTimeout:      writeTimeout,
			IdleTimeout:       idleTimeout,
		},
	}
}

// Run 在前台监听并阻塞，直到 ctx 被取消。ctx 取消后进入优雅退出。
// 返回 nil 表示已干净退出；返回非 nil 时通常意味着监听端口失败或退出超时。
func (s *Server) Run(ctx context.Context) error {
	listenErr := make(chan error, 1)
	go func() {
		log.Info("http server listening", "addr", s.hs.Addr)
		err := s.hs.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			listenErr <- err
			return
		}
		listenErr <- nil
	}()

	select {
	case err := <-listenErr:
		return err
	case <-ctx.Done():
		log.Info("http server shutting down", "addr", s.hs.Addr)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := s.hs.Shutdown(shutdownCtx); err != nil {
		log.Error("http server forced to close", "err", err)
		return err
	}
	log.Info("http server stopped cleanly", "addr", s.hs.Addr)
	return nil
}
