//go:build windows

package main

import (
	"log/slog"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// user32.dll 窗口置前 API 与 SetWindowPos 标志（winuser.h）。
const (
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpShowWindow = 0x0040

	// (HWND)-1 / (HWND)-2，用于 SetWindowPos 的 hWndInsertAfter。
	hwndTopmost    uintptr = ^uintptr(0)
	hwndNotTopmost uintptr = ^uintptr(1)
)

var (
	modUser32               = syscall.NewLazyDLL("user32.dll")
	procSetWindowPos        = modUser32.NewProc("SetWindowPos")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procGetForegroundWindow = modUser32.NewProc("GetForegroundWindow")
	procFlashWindow         = modUser32.NewProc("FlashWindow")
)

// activateWindow 在 Windows 上把主窗口显式抬到前台。
//
// 为什么不能只依赖 Show()：Wails beta.23 的 Windows show() 使用 SW_SHOW，
// 不调用 SetForegroundWindow；后台进程显示隐藏窗口时受系统前台锁限制，窗口
// 可能仍被其他窗口遮住（此前触发提醒时同时启动的控制台进程会抢走前台）。
// 这里先临时置顶再取消置顶，把窗口抬到所有普通窗口上方，然后请求前台焦点；
// 系统仍拒绝切换焦点时用 FlashWindow 闪烁任务栏兜底。不调用 SW_RESTORE，
// 避免把最大化的窗口取消最大化（最小化还原已由 UnMinimise 完成）。
func activateWindow(w application.Window) {
	if w == nil {
		return
	}
	// Focus 内部经 InvokeSync 执行 SetForegroundWindow + chromium.Focus，
	// 必须在下面的 InvokeSync 之外先完成，避免嵌套调度。
	w.Focus()

	hwnd := uintptr(w.NativeWindow())
	if hwnd == 0 {
		return
	}
	application.InvokeSync(func() {
		flags := uintptr(swpNoMove | swpNoSize | swpShowWindow)
		if r1, _, _ := procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, flags); r1 == 0 {
			slog.Warn("临时置顶主窗口失败")
		}
		procSetWindowPos.Call(hwnd, hwndNotTopmost, 0, 0, 0, 0, uintptr(swpNoMove|swpNoSize))
		procSetForegroundWindow.Call(hwnd)
		if fg, _, _ := procGetForegroundWindow.Call(); fg != hwnd {
			procFlashWindow.Call(hwnd, 1)
		}
	})
}
