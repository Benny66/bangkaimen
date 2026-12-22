//go:build windows

package door

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

// wtsapi32.dll 会话查询与 WTS_INFO_CLASS 常量。
// WTSSessionInfoEx 返回 WTSINFOEXW，其 Level 1 结构前 16 字节依次是
// Level / SessionId / SessionState / SessionFlags。
// WTS_SESSIONSTATE_LOCK = 0，WTS_SESSIONSTATE_UNLOCK = 1（注意与直觉相反）。
const (
	wtsCurrentSession  = ^uint32(0) // WTS_CURRENT_SESSION (0xFFFFFFFF)
	wtsInfoClassEx     = 25         // WTSSessionInfoEx
	wtsSessionInfoExLv = 1
	wtsStateLocked     = 0
	wtsStateUnlocked   = 1
)

var (
	modWtsapi32 = syscall.NewLazyDLL("wtsapi32.dll")
	procQuery   = modWtsapi32.NewProc("WTSQuerySessionInformationW")
	procFree    = modWtsapi32.NewProc("WTSFreeMemory")
)

type wtsInfoExLevel1 struct {
	SessionID    int32
	SessionState uint32
	SessionFlags int32
}

type wtsInfoEx struct {
	Level uint32
	Data  wtsInfoExLevel1
}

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

	if returned < uint32(unsafe.Sizeof(wtsInfoEx{})) {
		return false, fmt.Errorf("WTS 会话信息长度不足: %d", returned)
	}
	info := (*wtsInfoEx)(unsafe.Pointer(buffer))
	if info.Level != wtsSessionInfoExLv {
		return false, fmt.Errorf("WTS 会话信息级别不支持: %d", info.Level)
	}
	switch info.Data.SessionFlags {
	case wtsStateLocked:
		return true, nil
	case wtsStateUnlocked:
		return false, nil
	default:
		return false, fmt.Errorf("WTS 会话锁屏标志未知: %d", info.Data.SessionFlags)
	}
}
