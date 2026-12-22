//go:build darwin

package door

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation
#include <CoreGraphics/CoreGraphics.h>
#include <CoreFoundation/CoreFoundation.h>

// bangScreenLocked 读取当前图形会话的锁屏标志：
//   1 = 已锁屏，0 = 未锁屏，-1 = 无法取得会话字典。
static int bangScreenLocked(void) {
	CFDictionaryRef session = CGSessionCopyCurrentDictionary();
	if (session == NULL) {
		return -1;
	}
	int locked = 0;
	CFBooleanRef value = (CFBooleanRef)CFDictionaryGetValue(
		session, CFSTR("CGSSessionScreenIsLocked"));
	if (value != NULL && CFGetTypeID(value) == CFBooleanGetTypeID()) {
		locked = CFBooleanGetValue(value) ? 1 : 0;
	}
	CFRelease(session);
	return locked;
}
*/
import "C"

import "errors"

// darwinLockDetector 通过 CoreGraphics 会话字典判断屏幕是否锁定。
type darwinLockDetector struct{}

func newPlatformLockDetector() LockDetector { return darwinLockDetector{} }

func lockDetectionSupported() bool { return true }

func (darwinLockDetector) Locked() (bool, error) {
	switch int(C.bangScreenLocked()) {
	case 1:
		return true, nil
	case 0:
		return false, nil
	default:
		return false, errors.New("无法读取 macOS 当前图形会话字典")
	}
}
