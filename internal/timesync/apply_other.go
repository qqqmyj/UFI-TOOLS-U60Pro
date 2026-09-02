//go:build !linux

// 非 Linux 平台(本机开发/编译)只提供占位实现, 真正设置时钟仅在 linux/arm64 设备上有效。
package timesync

import (
	"context"
	"errors"
	"time"
)

var errUnsupported = errors.New("timesync: 仅 Linux 设备支持设置系统时钟")

// SetClock 在非 Linux 平台返回不支持错误(供本机编译/调试)。
func SetClock(_ time.Time) error { return errUnsupported }

// ApplyTimezone 在非 Linux 平台返回不支持错误。
func ApplyTimezone() error { return errUnsupported }

// DisableFirmwareTimeService 在非 Linux 平台是 no-op。
func DisableFirmwareTimeService(_ context.Context) {}

// RestoreFirmwareTimeService 在非 Linux 平台是 no-op。
func RestoreFirmwareTimeService(_ context.Context) {}

// SaveRTC 在非 Linux 平台是 no-op。
func SaveRTC() {}
