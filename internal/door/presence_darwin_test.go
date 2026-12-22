//go:build darwin

package door

import "testing"

// TestSystemLockDetectorQuery 查询一次真实 macOS 会话锁屏状态，确认 CoreGraphics 探测器可调用。
// 锁屏/解锁切换需人工在实机验证，这里只验证当前查询不崩溃并可读出结果或错误。
func TestSystemLockDetectorQuery(t *testing.T) {
	if !LockDetectionSupported() {
		t.Fatal("darwin 应支持锁屏检测")
	}
	det := NewSystemLockDetector()
	locked, err := det.Locked()
	if err != nil {
		t.Logf("当前会话无法读取锁屏状态（可能非图形会话）: %v", err)
		return
	}
	t.Logf("当前 macOS 会话锁屏状态: locked=%v", locked)
}
