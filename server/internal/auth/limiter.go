package auth

import (
	"sync"
	"time"
)

// Limiter 是按 key 计数的时间窗限流器（进程内存，单实例部署足够）。
//
// Allow 在时间窗内未达上限时记一次并返回 true；达到上限后返回 false，不记入。
// 实现只保留窗口内的记录，过期记录在下次访问同 key 时清理。
type Limiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	now    func() time.Time
	hits   map[string][]time.Time
}

// NewLimiter 创建限流器；limit <= 0 或 window <= 0 时退化为不限制（返回 nil 不安全，
// 故调用方应传合法值；这里做保守兜底：非法值按 1 次/分钟处理）。
func NewLimiter(limit int, window time.Duration, now func() time.Time) *Limiter {
	if limit <= 0 {
		limit = 1
	}
	if window <= 0 {
		window = time.Minute
	}
	if now == nil {
		now = time.Now
	}
	return &Limiter{
		limit:  limit,
		window: window,
		now:    now,
		hits:   make(map[string][]time.Time),
	}
}

// Allow 尝试为 key 消耗一次配额。
func (l *Limiter) Allow(key string) bool {
	now := l.now()
	cutoff := now.Add(-l.window)

	l.mu.Lock()
	defer l.mu.Unlock()

	hits := l.hits[key]
	kept := hits[:0]
	for _, t := range hits {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.hits[key] = kept
		return false
	}
	kept = append(kept, now)
	l.hits[key] = kept
	return true
}

// Reset 清空所有计数（测试与口令轮换时可用）。
func (l *Limiter) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits = make(map[string][]time.Time)
}
