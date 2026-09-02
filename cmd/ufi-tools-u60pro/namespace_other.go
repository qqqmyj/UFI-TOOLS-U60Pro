//go:build !linux

// 非 linux 平台 (Windows / macOS 开发机) 的空实现.
// 真正的 unshare / overlayfs / pivot_root 只在 OpenWrt arm64 上有意义,
// 这里提供同名空函数让 main.go 在跨平台都能编译过.

package main

// EnterMountNamespace 在非 linux 平台是 no-op.
func EnterMountNamespace() {}

// RunPluginBoot 在非 linux 平台是 no-op.
func RunPluginBoot() {}
