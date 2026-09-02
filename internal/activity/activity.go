// Package activity 维护 "上次有用户在用 web 面板" 的全局时间戳.
//
// 用途: 后台自动升级在装新二进制并 syscall.Exec 重启之前,
// 想确认当前没有活跃的浏览器会话(避免在用户操作中途重启).
//
// 实现: HTTP 中间件在每次有效 API 请求时调 Touch();
// 自动升级 goroutine 周期性查 IdleDuration() 看是否够长.
//
// 为什么单独成包: internal/api 已经 import 了 internal/plugin,
// 而自动升级编排在 plugin 里要查空闲度. 把状态放在 activity 包,
// 两边都能 import, 避免循环.
package activity

import (
	"sync/atomic"
	"time"
)

// lastNanos 是最近一次活动的 wall-clock 纳秒.
// 用 int64 + atomic.LoadInt64 而不是 time.Time, 是因为 atomic 操作时间戳更便宜,
// 也避免 time.Time 内部的 monotonic clock 在跨 goroutine 时的语义噪声.
var lastNanos atomic.Int64

func init() {
	// 启动时把基线设为当前时间, 避免冷启动时 IdleDuration() 返回 ~ epoch 这种巨大值.
	lastNanos.Store(time.Now().UnixNano())
}

// Touch 记录"刚刚有用户活动".
// 中间件每次放行带 token 的 /api/* 请求时调一次.
func Touch() {
	lastNanos.Store(time.Now().UnixNano())
}

// IdleDuration 返回距离最近一次 Touch 的时长.
// 用于自动升级判断"是否可以重启了".
func IdleDuration() time.Duration {
	last := lastNanos.Load()
	return time.Since(time.Unix(0, last))
}

// LastActivity 返回最近一次活动的时间戳,
// 供 /api/auto_update/config 等接口暴露给前端展示用.
func LastActivity() time.Time {
	return time.Unix(0, lastNanos.Load())
}
