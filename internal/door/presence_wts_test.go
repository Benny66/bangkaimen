package door

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

// buildWTSInfoEx 构造一段贴近真实返回值的 WTSINFOEXW 合成缓冲区。
// 长度取 224 字节（WTSINFOEX_LEVEL1_W 的典型大小），避免只构造最小长度掩盖越界读取。
func buildWTSInfoEx(level uint32, sessionID, sessionState, sessionFlags int32) []byte {
	raw := make([]byte, 224)
	binary.LittleEndian.PutUint32(raw[wtsInfoExLevelOffset:], level)
	binary.LittleEndian.PutUint32(raw[wtsSessionIDOffset:], uint32(sessionID))
	binary.LittleEndian.PutUint32(raw[wtsSessionStateOffset:], uint32(sessionState))
	binary.LittleEndian.PutUint32(raw[wtsSessionFlagsOffset:], uint32(sessionFlags))
	return raw
}

// TestWTSInfoExOffsetsMatchWindowsABI 钉死 WTSINFOEXW 的字段偏移，防止后续有人
// 改回 Go struct 覆盖时再次发生 4 字节对齐错位。
func TestWTSInfoExOffsetsMatchWindowsABI(t *testing.T) {
	if wtsInfoExLevelOffset != 0 || wtsInfoExDataOffset != 8 ||
		wtsSessionStateOffset != 12 || wtsSessionFlagsOffset != 16 || wtsInfoExMinBytes != 20 {
		t.Fatalf("WTSINFOEXW 偏移常量不符合 Windows ABI: level=%d data=%d session_state=%d flags=%d min=%d",
			wtsInfoExLevelOffset, wtsInfoExDataOffset, wtsSessionStateOffset, wtsSessionFlagsOffset, wtsInfoExMinBytes)
	}
}

// TestParseWTSInfoExUnlockedActiveSession 是本次缺陷的回归用例：
// 活跃会话 SessionState=WTSActive(0)、SessionFlags=UNLOCK(1) 必须判为未锁屏；
// 旧实现把 SessionFlags 读成偏移 12 的 SessionState=0，会恒定误判为锁屏。
func TestParseWTSInfoExUnlockedActiveSession(t *testing.T) {
	raw := buildWTSInfoEx(wtsInfoExLevel1, 2, 0, wtsSessionStateUnlock)
	locked, err := parseWTSInfoEx(raw)
	if err != nil {
		t.Fatalf("解析未锁屏活跃会话失败: %v", err)
	}
	if locked {
		t.Fatal("SessionState=WTSActive(0) 且 SessionFlags=UNLOCK(1) 应判为未锁屏，不能误判为锁屏")
	}
}

func TestParseWTSInfoExLocked(t *testing.T) {
	raw := buildWTSInfoEx(wtsInfoExLevel1, 2, 0, wtsSessionStateLocked)
	locked, err := parseWTSInfoEx(raw)
	if err != nil {
		t.Fatalf("解析锁屏会话失败: %v", err)
	}
	if !locked {
		t.Fatal("SessionFlags=WTS_SESSIONSTATE_LOCK(0) 应判为锁屏")
	}
}

func TestParseWTSInfoExMinLength(t *testing.T) {
	raw := buildWTSInfoEx(wtsInfoExLevel1, 2, 0, wtsSessionStateUnlock)[:wtsInfoExMinBytes]
	locked, err := parseWTSInfoEx(raw)
	if err != nil || locked {
		t.Fatalf("恰好 20 字节的最小缓冲区应可解析为未锁屏，actual locked=%v err=%v", locked, err)
	}
}

func TestParseWTSInfoExRejectsInvalidData(t *testing.T) {
	t.Run("长度不足", func(t *testing.T) {
		raw := buildWTSInfoEx(wtsInfoExLevel1, 2, 0, wtsSessionStateUnlock)[:wtsInfoExMinBytes-1]
		if _, err := parseWTSInfoEx(raw); !errors.Is(err, errWTSInfoExShort) {
			t.Fatalf("长度不足应返回 errWTSInfoExShort，实际 err=%v", err)
		}
	})

	t.Run("Level 不支持", func(t *testing.T) {
		raw := buildWTSInfoEx(2, 2, 0, wtsSessionStateUnlock)
		_, err := parseWTSInfoEx(raw)
		if err == nil || !strings.Contains(err.Error(), "级别不支持") {
			t.Fatalf("Level 非 1 应返回级别不支持错误，实际 err=%v", err)
		}
	})

	t.Run("标志未知", func(t *testing.T) {
		raw := buildWTSInfoEx(wtsInfoExLevel1, 2, 0, 2)
		_, err := parseWTSInfoEx(raw)
		if err == nil || !strings.Contains(err.Error(), "锁屏标志未知") {
			t.Fatalf("未知 SessionFlags 应报错，实际 err=%v", err)
		}
	})
}
