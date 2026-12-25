//go:build windows

package door

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

// wtsapi32.dll 会话查询常量。
const (
	wtsCurrentSession = ^uint32(0) // WTS_CURRENT_SESSION (0xFFFFFFFF)
	wtsInfoClassEx    = 25         // WTSSessionInfoEx
)

var (
	modWtsapi32 = syscall.NewLazyDLL("wtsapi32.dll")
	procQuery   = modWtsapi32.NewProc("WTSQuerySessionInformationW")
	procFree    = modWtsapi32.NewProc("WTSFreeMemory")
)

type windowsLockDetector struct{}

func newPlatformLockDetector() LockDetector { return windowsLockDetector{} }

func lockDetectionSupported() bool { return true }

func (windowsLockDetector) Locked() (bool, error) {
	var buffer *uint16
	var returned uint32
	r1, _, lastErr := procQuery.Call(
		0, // WTS_CURRENT_SERVER_HANDLE
		uintptr(wtsCurrentSession),
		uintptr(wtsInfoClassEx),
		uintptr(unsafe.Pointer(&buffer)),
		uintptr(unsafe.Pointer(&returned)),
	)
	if r1 == 0 {
		if lastErr == nil || lastErr == syscall.Errno(0) {
			lastErr = errors.New("未知系统错误")
		}
		return false, fmt.Errorf("WTSQuerySessionInformationW 失败: %w", lastErr)
	}
	if buffer == nil {
		return false, errors.New("WTSQuerySessionInformationW 返回空缓冲区")
	}
	defer procFree.Call(uintptr(unsafe.Pointer(buffer)))

	if returned == 0 {
		return false, errors.New("WTSQuerySessionInformationW 返回空数据")
	}
	// 按 API 返回的字节数切出原始缓冲区，交给 parseWTSInfoEx 按固定偏移解析：
	// WTSINFOEXW 的 Data 位于偏移 8，SessionFlags 位于偏移 16（见 presence_wts.go）。
	raw := unsafe.Slice((*byte)(unsafe.Pointer(buffer)), int(returned))
	return parseWTSInfoEx(raw)
}
