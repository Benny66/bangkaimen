// Package door 实现帮开门桌面客户端：WebSocket 连接、在线状态、提醒编排与服务端动作。
package door

import (
	"log/slog"
	"sync"
	"time"
)

// LockDetector 抽象系统锁屏检测，便于测试替换。
type LockDetector interface {
	Locked() (bool, error)
}

const (
	// lockPollInterval 锁屏状态轮询周期。
	lockPollInterval = 5 * time.Second
	// lockErrorLogInterval 锁屏检测失败时的日志限频窗口。
	lockErrorLogInterval = time.Minute
)

// LockState 是锁屏轮询的状态机：只在检测值变化时报告 changed，
// 检测失败时保留上一次有效值，并按窗口限频记录错误日志。
type LockState struct {
	mu         sync.Mutex
	locked     bool
	hasValue   bool
	lastErrLog time.Time
}

// Poll 执行一次检测。changed 仅在有效检测值与上次不同（或首次检测）时为 true。
func (s *LockState) Poll(detector LockDetector, now time.Time, logf func(msg string, args ...any)) (locked bool, changed bool) {
	if detector == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.locked, false
	}
	val, err := detector.Locked()
	if logf == nil {
		logf = slog.Warn
	}

	s.mu.Lock()
	if err != nil {
		shouldLog := s.lastErrLog.IsZero() || now.Sub(s.lastErrLog) >= lockErrorLogInterval
		if shouldLog {
			s.lastErrLog = now
		}
		current := s.locked
		s.mu.Unlock()
		if shouldLog {
			logf("读取锁屏状态失败，保留上次值", "err", err, "locked", current)
		}
		return current, false
	}

	changed = !s.hasValue || val != s.locked
	s.locked = val
	s.hasValue = true
	current := s.locked
	s.mu.Unlock()
	return current, changed
}

// Current 返回最近一次有效检测值（未检测过时为 false）。
func (s *LockState) Current() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.locked
}
