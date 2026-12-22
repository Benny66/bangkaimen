package door

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"bangkaimeng/pkg/protocol"
)

type fakeLockDetector struct {
	mu     sync.Mutex
	locked bool
	err    error
	calls  int
}

func (f *fakeLockDetector) Locked() (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.locked, f.err
}

func (f *fakeLockDetector) set(locked bool, err error) {
	f.mu.Lock()
	f.locked = locked
	f.err = err
	f.mu.Unlock()
}

func TestLockStatePollTransitionsAndErrorRateLimit(t *testing.T) {
	det := &fakeLockDetector{}
	var state LockState
	t0 := time.Unix(1_700_000_000, 0)
	logs := 0
	var lastLog string
	logf := func(format string, args ...any) {
		logs++
		lastLog = fmt.Sprintf(format, args...)
	}

	if locked, changed := state.Poll(det, t0, logf); locked || !changed {
		t.Fatalf("首次轮询应为未锁屏且 changed=true，实际 locked=%v changed=%v", locked, changed)
	}
	if locked, changed := state.Poll(det, t0.Add(5*time.Second), logf); locked || changed {
		t.Fatalf("未变化不应 changed，实际 locked=%v changed=%v", locked, changed)
	}

	// 错误保持上次值，不产生变化，并写入限频日志。
	det.set(false, errors.New("cg session unavailable"))
	if locked, changed := state.Poll(det, t0.Add(10*time.Second), logf); locked || changed {
		t.Fatalf("探测出错时应保持上次值且不 changed，实际 locked=%v changed=%v", locked, changed)
	}
	if logs != 1 || lastLog == "" {
		t.Fatalf("首次锁屏探测错误应记录日志 1 次，实际 logs=%d lastLog=%q", logs, lastLog)
	}
	// 1 分钟内重复错误不重复刷日志。
	if locked, changed := state.Poll(det, t0.Add(20*time.Second), logf); locked || changed {
		t.Fatalf("再次出错时应保持上次值，实际 locked=%v changed=%v", locked, changed)
	}
	if logs != 1 {
		t.Fatalf("错误日志应 60 秒限频，实际 logs=%d", logs)
	}
	// 超过 1 分钟后再次出错才再记一次。
	if _, _ = state.Poll(det, t0.Add(10*time.Second+61*time.Second), logf); logs != 2 {
		t.Fatalf("超过限频间隔后应再记录一次日志，实际 logs=%d", logs)
	}

	// 恢复成功且状态变化为锁屏：changed=true。
	det.set(true, nil)
	if locked, changed := state.Poll(det, t0.Add(90*time.Second), logf); !locked || !changed {
		t.Fatalf("锁屏状态变化应返回 locked=true changed=true，实际 locked=%v changed=%v", locked, changed)
	}
	if !state.Current() {
		t.Fatal("Current 应返回最近一次成功探测值 true")
	}

	// 锁屏期间出错保持 true。
	det.set(false, errors.New("transient"))
	if locked, changed := state.Poll(det, t0.Add(95*time.Second), logf); !locked || changed {
		t.Fatalf("锁屏期间出错应保持 true，实际 locked=%v changed=%v", locked, changed)
	}

	// 解锁：changed=true。
	det.set(false, nil)
	if locked, changed := state.Poll(det, t0.Add(100*time.Second), logf); locked || !changed {
		t.Fatalf("解锁应返回 locked=false changed=true，实际 locked=%v changed=%v", locked, changed)
	}
	if det.calls != 8 {
		t.Fatalf("探测器调用次数 = %d，期望 8", det.calls)
	}
}

func TestControllerPollScreenUpdatesStateAndReportsToWS(t *testing.T) {
	det := &fakeLockDetector{locked: true}
	events := &fakeEmitter{}
	ctrl := newTestController(t, Deps{
		LockDetector: det,
		Emit:         events.emit,
	})
	ctrl.mu.Lock()
	ctrl.state.LoggedIn = true
	ctrl.state.EnglishName = "benny"
	ctrl.mu.Unlock()

	ctrl.pollScreen()
	st := ctrl.GetState()
	if !st.ScreenLocked {
		t.Fatal("pollScreen 后 ScreenLocked 应为 true")
	}
	if got := len(events.byName(EventState)); got != 1 {
		t.Fatalf("锁屏变化应推送 1 次 door:state，实际 %d", got)
	}

	// 状态未变化不重复推送。
	ctrl.pollScreen()
	if got := len(events.byName(EventState)); got != 1 {
		t.Fatalf("锁屏状态未变化不应推送，实际 %d", got)
	}

	// 解锁后推送并更新。
	det.set(false, nil)
	ctrl.pollScreen()
	if ctrl.GetState().ScreenLocked {
		t.Fatal("解锁后 ScreenLocked 应为 false")
	}
	if got := len(events.byName(EventState)); got != 2 {
		t.Fatalf("解锁应再推送 1 次，实际 %d", got)
	}
	states := events.byName(EventState)
	if last, ok := states[len(states)-1].data.(State); !ok || last.ManualStatus != protocol.ManualAuto {
		t.Fatalf("door:state 载荷类型或手动状态不符: %#v", states[len(states)-1].data)
	}
}
