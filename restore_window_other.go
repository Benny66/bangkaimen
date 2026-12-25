//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// activateWindow 在非 Windows 平台为空实现：macOS/Linux 的 Show + UnMinimise
// 已经完成恢复与置前，保持既有行为不变。
func activateWindow(_ application.Window) {}
