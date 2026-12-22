package auth

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"bangkaimeng/pkg/protocol"
)

func TestVerifyPassword(t *testing.T) {
	m, err := New("s3cret", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !m.VerifyPassword("s3cret") {
		t.Error("正确口令应通过")
	}
	for _, wrong := range []string{"", "wrong", "s3cret ", "S3CRET"} {
		if m.VerifyPassword(wrong) {
			t.Errorf("错误口令 %q 不应通过", wrong)
		}
	}
	if _, err := New("   ", time.Hour); err == nil {
		t.Error("空口令应拒绝创建 Manager")
	}
	if _, err := New("pw", 0); err == nil {
		t.Error("非正会话有效期应拒绝")
	}
}

func TestIssueVerifyAndExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	m, err := New("s3cret", 2*time.Hour, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if m.TokenTTL() != 2*time.Hour {
		t.Fatalf("TokenTTL = %v", m.TokenTTL())
	}
	if protocol.DefaultSessionTTL <= 0 {
		t.Fatal("协议默认会话有效期异常")
	}

	token, exp, err := m.Issue(42, "benny")
	if err != nil {
		t.Fatal(err)
	}
	if exp != now.Add(2*time.Hour).Unix() {
		t.Fatalf("exp = %d", exp)
	}
	if strings.Contains(token, "s3cret") {
		t.Fatal("令牌不应包含口令明文")
	}
	claims, err := m.Verify(token)
	if err != nil {
		t.Fatalf("Verify 失败: %v", err)
	}
	if claims.MemberID != 42 || claims.EnglishName != "benny" {
		t.Fatalf("claims 不符: %+v", claims)
	}

	// 篡改载荷或签名均失效。
	parts := strings.Split(token, ".")
	if _, err := m.Verify(parts[0] + "x." + parts[1]); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("篡改载荷应返回 ErrInvalidToken，得到 %v", err)
	}
	if _, err := m.Verify(parts[0] + "." + parts[1] + "x"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("篡改签名应返回 ErrInvalidToken，得到 %v", err)
	}
	for _, bad := range []string{"", "abc", "a.b.c", "!!!.???"} {
		if _, err := m.Verify(bad); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("非法令牌 %q 应返回 ErrInvalidToken，得到 %v", bad, err)
		}
	}

	// 到期后失效。
	now = now.Add(2 * time.Hour)
	if _, err := m.Verify(token); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("过期令牌应失效，得到 %v", err)
	}
}

func TestPasswordRotationInvalidatesTokens(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	oldM, err := New("old-password", time.Hour, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := oldM.Issue(1, "benny")
	if err != nil {
		t.Fatal(err)
	}
	newM, err := New("new-password", time.Hour, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newM.Verify(token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("更换口令后旧令牌应失效，得到 %v", err)
	}
}

func TestLimiterWindowAndIsolation(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }
	l := NewLimiter(3, time.Minute, clock)

	for i := 0; i < 3; i++ {
		if !l.Allow("1.2.3.4") {
			t.Fatalf("第 %d 次应放行", i+1)
		}
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("超过上限应拒绝")
	}
	if !l.Allow("5.6.7.8") {
		t.Fatal("不同 key 应独立计数")
	}

	now = now.Add(time.Minute + time.Second)
	if !l.Allow("1.2.3.4") {
		t.Fatal("窗口滑过后应重新放行")
	}
	l.Reset()
	for i := 0; i < 3; i++ {
		if !l.Allow("1.2.3.4") {
			t.Fatalf("Reset 后第 %d 次应放行", i+1)
		}
	}
}

func TestLimiterConcurrentAllow(t *testing.T) {
	l := NewLimiter(5, time.Minute, nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Allow("same-key") {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 5 {
		t.Fatalf("并发下应恰好放行 5 次，实际 %d", allowed)
	}
}
