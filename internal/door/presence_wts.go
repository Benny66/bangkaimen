package door

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// WTSINFOEXW 的缓冲区布局（Windows 10/11，x86/x64 一致）：
//
//	偏移 0   Level        DWORD
//	偏移 4   填充         4 字节（Data 联合体含 LARGE_INTEGER，按 8 字节对齐）
//	偏移 8   SessionId    DWORD
//	偏移 12  SessionState WTS_CONNECTSTATE_CLASS
//	偏移 16  SessionFlags LONG（WTS_SESSIONSTATE_LOCK=0 / UNLOCK=1）
//
// 这里刻意按固定偏移解析原始字节，而不用 Go struct 覆盖内存：Go 结构体按 4 字节
// 对齐会让 Data 落到偏移 4，SessionFlags 被读成偏移 12 的 SessionState；活跃会话
// WTSActive=0 恰好等于 WTS_SESSIONSTATE_LOCK=0，会把所有未锁屏客户端误判为锁屏。
const (
	wtsInfoExLevelOffset  = 0
	wtsInfoExDataOffset   = 8
	wtsSessionIDOffset    = wtsInfoExDataOffset + 0
	wtsSessionStateOffset = wtsInfoExDataOffset + 4
	wtsSessionFlagsOffset = wtsInfoExDataOffset + 8
	wtsInfoExMinBytes     = wtsSessionFlagsOffset + 4
	wtsInfoExLevel1       = 1
	wtsSessionStateLocked = 0
	wtsSessionStateUnlock = 1
)

// errWTSInfoExShort 表示 WTSINFOEXW 缓冲区长度不足，无法读到 SessionFlags。
var errWTSInfoExShort = errors.New("WTS 会话信息长度不足")

// parseWTSInfoEx 解析 WTSQuerySessionInformationW(WTSSessionInfoEx) 返回的原始
// 缓冲区，返回当前会话是否锁屏。解析只依赖固定偏移，便于在非 Windows 平台用
// 合成缓冲区做回归测试。
func parseWTSInfoEx(raw []byte) (bool, error) {
	if len(raw) < wtsInfoExMinBytes {
		return false, fmt.Errorf("%w: %d", errWTSInfoExShort, len(raw))
	}
	level := binary.LittleEndian.Uint32(raw[wtsInfoExLevelOffset:])
	if level != wtsInfoExLevel1 {
		return false, fmt.Errorf("WTS 会话信息级别不支持: %d", level)
	}
	flags := int32(binary.LittleEndian.Uint32(raw[wtsSessionFlagsOffset:]))
	switch flags {
	case wtsSessionStateLocked:
		return true, nil
	case wtsSessionStateUnlock:
		return false, nil
	default:
		return false, fmt.Errorf("WTS 会话锁屏标志未知: %d", flags)
	}
}
