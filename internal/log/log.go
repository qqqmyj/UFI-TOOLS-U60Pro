// Package log 是项目的统一日志入口，封装 log/slog。
//
// 设计目标：
//   - 启动期由 main 用 Init 设置全局 handler；
//   - 业务模块只需引用本包的 Debug/Info/Warn/Error 等顶层函数；
//   - 关键字段用 key=value（slog 风格），方便后续切到 JSON 输出或接入观测平台。
package log

import (
	"log/slog"
	"os"
	"strings"
)

// levelVar 让运行时切换日志级别成为可能 (slog handler 直接引用同一个变量, 改它就生效)。
// 这样 set_log_status 之类接口可以即时切到 debug, 不用重建 handler。
var levelVar = new(slog.LevelVar) // 默认 Info

var defaultLogger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
	Level: levelVar,
}))

// Init 根据日志级别字符串初始化全局 logger。无效级别回退到 info。
func Init(level string) {
	levelVar.Set(parseLevel(level))
	defaultLogger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: levelVar,
	}))
	slog.SetDefault(defaultLogger)
}

// SetLevel 运行期切换日志级别 (供 set_log_status 等接口使用)。
// 与 Init 不同, 它不重建 handler, 改的是 LevelVar, 已经创建的 handler 立即生效。
func SetLevel(level string) {
	levelVar.Set(parseLevel(level))
}

// L 返回全局 logger，便于带额外字段时使用 L().With(...).Info(...) 模式。
func L() *slog.Logger { return defaultLogger }

// Debug / Info / Warn / Error 是顶层快捷函数。
func Debug(msg string, args ...any) { defaultLogger.Debug(msg, args...) }
func Info(msg string, args ...any)  { defaultLogger.Info(msg, args...) }
func Warn(msg string, args ...any)  { defaultLogger.Warn(msg, args...) }
func Error(msg string, args ...any) { defaultLogger.Error(msg, args...) }

func parseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error", "err":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
