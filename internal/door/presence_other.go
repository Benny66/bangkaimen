//go:build !darwin && !windows

package door

// unsupportedLockDetector 在未支持平台降级为未锁屏；用户可手动暂离/勿扰。
type unsupportedLockDetector struct{}

func newPlatformLockDetector() LockDetector { return unsupportedLockDetector{} }

func lockDetectionSupported() bool { return false }

func (unsupportedLockDetector) Locked() (bool, error) { return false, nil }
