package door

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bangkaimeng/internal/appdir"
	"bangkaimeng/internal/apperr"
	"bangkaimeng/internal/config"
	"bangkaimeng/pkg/protocol"
)

const testConfigApp = "bangkaimen-door-test"

type fakeSound struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (f *fakeSound) Play() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.err
}

func (f *fakeSound) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeNotifier struct {
	mu    sync.Mutex
	items []string
	err   error
}

func (f *fakeNotifier) Notify(title, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append(f.items, title+"|"+body)
	return f.err
}

func (f *fakeNotifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.items)
}

func (f *fakeNotifier) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.items) == 0 {
		return ""
	}
	return f.items[len(f.items)-1]
}

type fakeRestore struct {
	mu    sync.Mutex
	calls int
}

func (f *fakeRestore) restore() {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
}

func (f *fakeRestore) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type emittedEvent struct {
	name string
	data any
}

type fakeEmitter struct {
	mu   sync.Mutex
	list []emittedEvent
}

func (f *fakeEmitter) emit(name string, data any) {
	f.mu.Lock()
	f.list = append(f.list, emittedEvent{name: name, data: data})
	f.mu.Unlock()
}

func (f *fakeEmitter) byName(name string) []emittedEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]emittedEvent, 0, len(f.list))
	for _, ev := range f.list {
		if ev.name == name {
			out = append(out, ev)
		}
	}
	return out
}

func (f *fakeEmitter) lastState() (State, bool) {
	events := f.byName(EventState)
	if len(events) == 0 {
		return State{}, false
	}
	st, ok := events[len(events)-1].data.(State)
	return st, ok
}

func newTestConfig(t *testing.T) *config.Config {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg, err := config.Load(testConfigApp)
	if err != nil {
		t.Fatalf("加载测试配置失败: %v", err)
	}
	return cfg
}

func newTestController(t *testing.T, deps Deps) *Controller {
	t.Helper()
	cfg := newTestConfig(t)
	if deps.LockDetector == nil {
		deps.LockDetector = &fakeLockDetector{}
	}
	ctrl := NewController(cfg, deps)
	t.Cleanup(ctrl.Close)
	return ctrl
}

func readSavedConfig(t *testing.T) string {
	t.Helper()
	path, err := appdir.File(testConfigApp, "config.json")
	if err != nil {
		t.Fatalf("解析配置文件路径失败: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取配置文件失败: %v", err)
	}
	return string(data)
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待 %s 超时", what)
}

func findAlert(alerts []Alert, id uint) (Alert, bool) {
	for _, a := range alerts {
		if a.RequestID == id {
			return a, true
		}
	}
	return Alert{}, false
}

func findRequest(list []protocol.Request, id uint) (protocol.Request, bool) {
	for _, r := range list {
		if r.ID == id {
			return r, true
		}
	}
	return protocol.Request{}, false
}

func testSnapshot(active []protocol.Request) protocol.Snapshot {
	return protocol.Snapshot{
		Me: protocol.Member{ID: 2, EnglishName: "benny", Presence: protocol.PresenceAtDesk},
		Members: []protocol.Member{
			{ID: 1, EnglishName: "kevin", Presence: protocol.PresenceAtDesk},
			{ID: 2, EnglishName: "benny", Presence: protocol.PresenceAtDesk},
			{ID: 3, EnglishName: "lisa", Presence: protocol.PresenceAway},
		},
		ActiveRequests:    active,
		RecentRequests:    []protocol.Request{},
		ServerTime:        1_700_000_000,
		RequestTTLSeconds: 120,
	}
}

func activeReq(id uint, requesterID uint, requesterName string, scope protocol.RequestScope, target uint, status protocol.RequestStatus, createdAt int64) protocol.Request {
	return protocol.Request{
		ID:                 id,
		RequesterID:        requesterID,
		RequesterName:      requesterName,
		RequesterAvatarURL: "/avatars/" + requesterName + ".png",
		Scope:              scope,
		TargetMemberID:     target,
		Message:            requesterName + " 的求助",
		Status:             status,
		CreatedAt:          createdAt,
		ExpiresAt:          createdAt + 120,
	}
}

func TestRemindersMatchDedupeTerminalAndDnd(t *testing.T) {
	sound := &fakeSound{}
	notifier := &fakeNotifier{}
	restore := &fakeRestore{}
	emitter := &fakeEmitter{}
	ctrl := newTestController(t, Deps{
		Emit:    emitter.emit,
		Notify:  notifier,
		Restore: restore.restore,
		Sound:   sound,
	})

	req1 := activeReq(101, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestPending, 100)
	req2 := activeReq(102, 3, "lisa", protocol.ScopeMember, 2, protocol.RequestPending, 101)
	req3 := activeReq(103, 3, "lisa", protocol.ScopeMember, 1, protocol.RequestPending, 102)
	req4 := activeReq(104, 2, "benny", protocol.ScopeAll, 0, protocol.RequestPending, 103)
	req5 := activeReq(105, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestAccepted, 104)
	req5.AcceptedBy = 1
	req5.AcceptedByName = "kevin"

	snap := testSnapshot([]protocol.Request{req1, req2, req3, req4, req5})
	gen := ctrl.wsGen
	ctrl.handleSnapshot(gen, snap)

	st := ctrl.GetState()
	if !st.LoggedIn || st.Connection != ConnectionConnected || st.EnglishName != "benny" {
		t.Fatalf("snapshot 后登录/连接状态不符: %+v", st)
	}
	if st.Me == nil || st.Me.ID != 2 {
		t.Fatalf("snapshot 后 Me 不符: %+v", st.Me)
	}
	if len(st.Members) != 3 || len(st.ActiveRequests) != 5 {
		t.Fatalf("成员/活动求助数量不符: members=%d active=%d", len(st.Members), len(st.ActiveRequests))
	}
	if len(st.Alerts) != 3 {
		t.Fatalf("应匹配 3 条提醒（req1/req2/req5），实际 %d: %+v", len(st.Alerts), st.Alerts)
	}
	if sound.count() != 1 || notifier.count() != 3 || restore.count() != 1 {
		t.Fatalf("首次快照应响铃 1/通知 3/恢复窗口 1，实际 sound=%d notify=%d restore=%d", sound.count(), notifier.count(), restore.count())
	}
	if !st.Ringing {
		t.Fatal("存在匹配提醒时 Ringing 应为 true")
	}
	alert1, ok := findAlert(st.Alerts, 101)
	if !ok || !alert1.CanAccept || !alert1.CanOpen || alert1.AcceptedByMe {
		t.Errorf("req1 提醒权限不符: %+v", alert1)
	}
	alert2, ok := findAlert(st.Alerts, 102)
	if !ok || !alert2.CanAccept || !alert2.CanOpen {
		t.Errorf("req2（点名本人）提醒权限不符: %+v", alert2)
	}
	alert5, ok := findAlert(st.Alerts, 105)
	if !ok || alert5.CanAccept || !alert5.CanOpen || alert5.AcceptedByMe {
		t.Errorf("req5（他人已接单）提醒权限不符: %+v", alert5)
	}
	if _, exists := findAlert(st.Alerts, 103); exists {
		t.Error("点名他人的求助不应进入本机提醒")
	}
	if _, exists := findAlert(st.Alerts, 104); exists {
		t.Error("自己发起的求助不应进入本机提醒")
	}
	for _, item := range []string{"kevin", "lisa"} {
		found := false
		for _, n := range notifier.items {
			if strings.Contains(n, item) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("通知应包含 %s: %v", item, notifier.items)
		}
	}

	// 相同快照重复到达：不重复通知/恢复窗口/响铃（按 request id 去重）。
	ctrl.handleSnapshot(gen, snap)
	if sound.count() != 1 || notifier.count() != 3 || restore.count() != 1 {
		t.Fatalf("重复快照不应重复提醒，实际 sound=%d notify=%d restore=%d", sound.count(), notifier.count(), restore.count())
	}

	// 10 秒重复响铃节流。
	base := time.Now()
	if ctrl.ringIfDue(base.Add(5 * time.Second)) {
		t.Error("距上次响铃不足 10 秒不应再次响铃")
	}
	if !ctrl.ringIfDue(base.Add(11 * time.Second)) {
		t.Error("满 10 秒后应再次响铃")
	}
	if ctrl.ringIfDue(base.Add(11 * time.Second)) {
		t.Error("同一时刻不应重复触发响铃")
	}
	if !ctrl.ringIfDue(base.Add(22 * time.Second)) {
		t.Error("再满 10 秒后应再次响铃")
	}
	if sound.count() != 3 {
		t.Fatalf("响铃次数 = %d，期望 3", sound.count())
	}

	// 切到勿扰：停铃不响，但保留横幅数据；期间新增求助不通知/不恢复/不响铃。
	if err := ctrl.SetManualStatus("dnd"); err != nil {
		t.Fatalf("SetManualStatus(dnd) 失败: %v", err)
	}
	st = ctrl.GetState()
	if st.Ringing {
		t.Error("勿扰状态 Ringing 应为 false")
	}
	for _, alert := range st.Alerts {
		if alert.Ringing {
			t.Errorf("勿扰状态横幅不应带响铃标记: %+v", alert)
		}
	}
	if len(st.Alerts) != 3 {
		t.Errorf("勿扰后应保留 3 条横幅数据，实际 %d", len(st.Alerts))
	}
	if ctrl.ringIfDue(base.Add(60 * time.Second)) {
		t.Error("勿扰时不应响铃")
	}
	if sound.count() != 3 {
		t.Fatalf("勿扰时 sound 次数不应增加，实际 %d", sound.count())
	}
	req6 := activeReq(106, 3, "lisa", protocol.ScopeMember, 2, protocol.RequestPending, 110)
	ctrl.handleRequestEvent(req6)
	st = ctrl.GetState()
	if len(st.Alerts) != 4 || st.Ringing {
		t.Fatalf("勿扰期间新求助应进入横幅但不响铃: alerts=%d ringing=%v", len(st.Alerts), st.Ringing)
	}
	if notifier.count() != 3 || restore.count() != 1 || sound.count() != 3 {
		t.Fatalf("勿扰期间不应通知/恢复/响铃，实际 notify=%d restore=%d sound=%d", notifier.count(), restore.count(), sound.count())
	}

	// 离开勿扰：只对"从未激活"的 req6 触发通知/恢复/响铃。
	if err := ctrl.SetManualStatus("auto"); err != nil {
		t.Fatalf("SetManualStatus(auto) 失败: %v", err)
	}
	st = ctrl.GetState()
	if !st.Ringing {
		t.Error("恢复 auto 后存在提醒应重新响铃")
	}
	if notifier.count() != 4 || restore.count() != 2 || sound.count() != 4 {
		t.Fatalf("退出勿扰应仅激活 req6: notify=%d restore=%d sound=%d", notifier.count(), restore.count(), sound.count())
	}
	if !strings.Contains(notifier.last(), "lisa") {
		t.Errorf("退出勿扰的通知应针对 req6(lisa)，实际 %q", notifier.last())
	}

	// 关闭提示音与系统通知：不通知不响铃，但默认仍恢复窗口且横幅保留。
	if err := ctrl.SetNotifyPrefs(false, false); err != nil {
		t.Fatalf("SetNotifyPrefs 失败: %v", err)
	}
	if ctrl.GetState().Ringing {
		t.Error("关闭提示音后不应处于响铃状态")
	}
	req7 := activeReq(107, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestPending, 111)
	ctrl.handleRequestEvent(req7)
	st = ctrl.GetState()
	if len(st.Alerts) != 5 || st.Ringing {
		t.Fatalf("关闭提醒偏好后新求助应只更新横幅: alerts=%d ringing=%v", len(st.Alerts), st.Ringing)
	}
	if notifier.count() != 4 || restore.count() != 3 || sound.count() != 4 {
		t.Fatalf("关闭偏好后计数不符: notify=%d restore=%d sound=%d", notifier.count(), restore.count(), sound.count())
	}
	if err := ctrl.SetNotifyPrefs(true, true); err != nil {
		t.Fatalf("恢复通知偏好失败: %v", err)
	}
	if !ctrl.GetState().Ringing {
		t.Error("重新开启提示音后存在提醒应恢复响铃状态")
	}
	if !ctrl.ringIfDue(time.Now().Add(time.Hour)) {
		t.Error("重新开启提示音且满间隔时应响铃")
	}
	if sound.count() != 5 {
		t.Fatalf("sound 次数 = %d，期望 5", sound.count())
	}

	// 终态清理：逐条转为 opened/cancelled/expired 后停铃并移除横幅。
	terminal := []protocol.Request{req1, req2, req5, req6, req7}
	for i, req := range terminal {
		req.Status = protocol.RequestOpened
		if i == 1 {
			req.Status = protocol.RequestCancelled
		}
		if i == 2 {
			req.Status = protocol.RequestExpired
		}
		req.OpenedBy = 2
		req.OpenedByName = "benny"
		ctrl.handleRequestEvent(req)
	}
	st = ctrl.GetState()
	if len(st.Alerts) != 0 || st.Ringing {
		t.Fatalf("全部终态后不应保留提醒: alerts=%d ringing=%v", len(st.Alerts), st.Ringing)
	}
	if len(st.ActiveRequests) != 2 {
		t.Fatalf("非提醒求助（req3/req4）仍应保留在活动列表，实际 %d: %+v", len(st.ActiveRequests), st.ActiveRequests)
	}
	for _, id := range []uint{101, 102, 105, 106, 107} {
		if _, ok := findRequest(st.ActiveRequests, id); ok {
			t.Errorf("终态求助 %d 不应留在活动列表", id)
		}
	}
	if _, ok := findRequest(st.RecentRequests, 101); !ok {
		t.Error("终态求助应进入最近记录")
	}
	if len(st.RecentRequests) > protocol.HistoryLimit {
		t.Errorf("最近记录数量超过上限: %d", len(st.RecentRequests))
	}
	if ctrl.ringIfDue(time.Now().Add(2 * time.Hour)) {
		t.Error("无提醒时不应响铃")
	}
	if sound.count() != 5 {
		t.Fatalf("终态清理后 sound 不应增加，实际 %d", sound.count())
	}

	// 配置已保存手动状态 switch。
	cfgText := readSavedConfig(t)
	if !strings.Contains(cfgText, `"door_manual_status": "auto"`) {
		t.Errorf("配置未保存 door_manual_status=auto: %s", cfgText)
	}
	if !strings.Contains(cfgText, `"door_notify_sound": true`) || !strings.Contains(cfgText, `"door_notify_system": true`) {
		t.Errorf("配置未保存通知偏好: %s", cfgText)
	}
}

func TestReconnectSnapshotDedupAndDisconnectClears(t *testing.T) {
	sound := &fakeSound{}
	notifier := &fakeNotifier{}
	restore := &fakeRestore{}
	ctrl := newTestController(t, Deps{
		Emit:    func(string, any) {},
		Notify:  notifier,
		Restore: restore.restore,
		Sound:   sound,
	})
	gen := ctrl.wsGen
	req1 := activeReq(201, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestPending, 200)
	snap1 := testSnapshot([]protocol.Request{req1})

	ctrl.handleSnapshot(gen, snap1)
	if notifier.count() != 1 || restore.count() != 1 || sound.count() != 1 || len(ctrl.GetState().Alerts) != 1 {
		t.Fatalf("首次快照提醒计数不符: notify=%d restore=%d sound=%d alerts=%d",
			notifier.count(), restore.count(), sound.count(), len(ctrl.GetState().Alerts))
	}

	// 断连：清理横幅并停铃，保留已通知去重集合。
	ctrl.handleWSStatus(gen, ConnectionDisconnected, "连接已断开，正在重连")
	st := ctrl.GetState()
	if st.Connection != ConnectionDisconnected || len(st.Alerts) != 0 || st.Ringing {
		t.Fatalf("断连后状态不符: conn=%s alerts=%d ringing=%v", st.Connection, len(st.Alerts), st.Ringing)
	}
	if ctrl.ringIfDue(time.Now().Add(time.Hour)) {
		t.Error("断连后不应响铃")
	}

	// 重连同一快照：恢复横幅 + 立即响铃，但不重复系统通知/恢复窗口。
	ctrl.handleWSStatus(gen, ConnectionConnected, "")
	ctrl.handleSnapshot(gen, snap1)
	st = ctrl.GetState()
	if len(st.Alerts) != 1 || !st.Ringing {
		t.Fatalf("重连后应恢复提醒: alerts=%d ringing=%v", len(st.Alerts), st.Ringing)
	}
	if notifier.count() != 1 || restore.count() != 1 || sound.count() != 2 {
		t.Fatalf("重连快照去重/补铃不符: notify=%d restore=%d sound=%d", notifier.count(), restore.count(), sound.count())
	}

	// 重连后请求换成新的一条：清理旧的去重记录，新求助正常通知。
	ctrl.handleWSStatus(gen, ConnectionDisconnected, "连接已断开，正在重连")
	req2 := activeReq(202, 3, "lisa", protocol.ScopeMember, 2, protocol.RequestPending, 210)
	ctrl.handleWSStatus(gen, ConnectionConnected, "")
	ctrl.handleSnapshot(gen, testSnapshot([]protocol.Request{req2}))
	st = ctrl.GetState()
	if len(st.Alerts) != 1 || st.Alerts[0].RequestID != 202 {
		t.Fatalf("应仅保留新求助 202: %+v", st.Alerts)
	}
	if notifier.count() != 2 || restore.count() != 2 || sound.count() != 3 {
		t.Fatalf("新求助计数不符: notify=%d restore=%d sound=%d", notifier.count(), restore.count(), sound.count())
	}

	// 重连后快照为空：旧提醒消失并停铃。
	ctrl.handleWSStatus(gen, ConnectionDisconnected, "连接已断开，正在重连")
	ctrl.handleWSStatus(gen, ConnectionConnected, "")
	ctrl.handleSnapshot(gen, testSnapshot(nil))
	st = ctrl.GetState()
	if len(st.Alerts) != 0 || st.Ringing {
		t.Fatalf("空快照后应清空提醒: alerts=%d ringing=%v", len(st.Alerts), st.Ringing)
	}
	if notifier.count() != 2 || restore.count() != 2 || sound.count() != 3 {
		t.Fatalf("空快照不应触发提醒: notify=%d restore=%d sound=%d", notifier.count(), restore.count(), sound.count())
	}

	// 勿扰期间重连收到新求助：只保留横幅，不通知/恢复/响铃；退出勿扰后激活。
	if err := ctrl.SetManualStatus("dnd"); err != nil {
		t.Fatalf("SetManualStatus(dnd) 失败: %v", err)
	}
	req3 := activeReq(203, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestPending, 220)
	ctrl.handleSnapshot(gen, testSnapshot([]protocol.Request{req3}))
	st = ctrl.GetState()
	if len(st.Alerts) != 1 || st.Ringing {
		t.Fatalf("勿扰重连应保留横幅但不响铃: alerts=%d ringing=%v", len(st.Alerts), st.Ringing)
	}
	if notifier.count() != 2 || restore.count() != 2 || sound.count() != 3 {
		t.Fatalf("勿扰重连不应触发效果: notify=%d restore=%d sound=%d", notifier.count(), restore.count(), sound.count())
	}
	if err := ctrl.SetManualStatus("auto"); err != nil {
		t.Fatalf("SetManualStatus(auto) 失败: %v", err)
	}
	if notifier.count() != 3 || restore.count() != 3 || sound.count() != 4 || !ctrl.GetState().Ringing {
		t.Fatalf("退出勿扰激活计数不符: notify=%d restore=%d sound=%d ringing=%v",
			notifier.count(), restore.count(), sound.count(), ctrl.GetState().Ringing)
	}
}

func TestInitialDndAndSelfRequestIgnored(t *testing.T) {
	sound := &fakeSound{}
	notifier := &fakeNotifier{}
	restore := &fakeRestore{}
	ctrl := newTestController(t, Deps{
		Emit:    func(string, any) {},
		Notify:  notifier,
		Restore: restore.restore,
		Sound:   sound,
	})
	if err := ctrl.SetManualStatus("dnd"); err != nil {
		t.Fatalf("SetManualStatus(dnd) 失败: %v", err)
	}
	reqMine := activeReq(301, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestPending, 300)
	reqSelf := activeReq(302, 2, "benny", protocol.ScopeAll, 0, protocol.RequestPending, 301)
	ctrl.handleSnapshot(ctrl.wsGen, testSnapshot([]protocol.Request{reqMine, reqSelf}))
	st := ctrl.GetState()
	if len(st.Alerts) != 1 || st.Alerts[0].RequestID != 301 {
		t.Fatalf("应只有他人求助进入横幅: %+v", st.Alerts)
	}
	if st.Ringing || notifier.count() != 0 || restore.count() != 0 || sound.count() != 0 {
		t.Fatalf("初始勿扰不应通知/恢复/响铃: ringing=%v notify=%d restore=%d sound=%d",
			st.Ringing, notifier.count(), restore.count(), sound.count())
	}
	if err := ctrl.SetManualStatus("away"); err != nil {
		t.Fatalf("SetManualStatus(away) 失败: %v", err)
	}
	if notifier.count() != 1 || restore.count() != 1 || sound.count() != 1 {
		t.Fatalf("离开勿扰到暂离仍应激活提醒: notify=%d restore=%d sound=%d", notifier.count(), restore.count(), sound.count())
	}
}

func TestAlertEffectsFailuresDoNotBlockBanner(t *testing.T) {
	sound := &fakeSound{err: errors.New("audio device unavailable")}
	notifier := &fakeNotifier{err: errors.New("notification denied")}
	restore := &fakeRestore{}
	emitter := &fakeEmitter{}
	ctrl := newTestController(t, Deps{
		Emit:    emitter.emit,
		Notify:  notifier,
		Restore: restore.restore,
		Sound:   sound,
	})
	req := activeReq(401, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestPending, 400)
	ctrl.handleSnapshot(ctrl.wsGen, testSnapshot([]protocol.Request{req}))
	st := ctrl.GetState()
	if len(st.Alerts) != 1 || !st.Ringing {
		t.Fatalf("音频/通知失败不应影响横幅与响铃状态: alerts=%d ringing=%v", len(st.Alerts), st.Ringing)
	}
	if restore.count() != 1 {
		t.Errorf("恢复窗口不应被音频/通知失败阻断，实际 %d", restore.count())
	}
	if _, ok := emitter.lastState(); !ok {
		t.Error("应推送 door:state 给前端")
	}
}

func fastWSOptions() wsOptions {
	return wsOptions{
		DialTimeout:     time.Second,
		PingInterval:    25 * time.Millisecond,
		ReadTimeout:     2 * time.Second,
		BackoffMin:      15 * time.Millisecond,
		BackoffMax:      60 * time.Millisecond,
		MaxMessageBytes: protocol.MaxWSMessageBytes,
		Jitter:          func() float64 { return 0.5 },
	}
}

func TestControllerLoginWSAndActions(t *testing.T) {
	type serverState struct {
		mu           sync.Mutex
		wsCount      int
		auths        []protocol.AuthData
		clientStates []protocol.ClientStateData
		loginReq     *protocol.LoginRequest
		acceptCalls  int
		openCalls    int
	}
	state := &serverState{}
	var req50 protocol.Request
	req50 = activeReq(50, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestPending, 500)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var in protocol.LoginRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		state.mu.Lock()
		state.loginReq = &in
		state.mu.Unlock()
		if in.EnglishName != "benny" || in.Password != "secret-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(protocol.ErrorResponse{Error: protocol.ErrorBody{
				Code: protocol.CodeInvalidCredentials, Message: "英文名或共用口令不正确",
			}})
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.LoginResponse{
			Token:     "tok-abc",
			ExpiresAt: time.Now().Add(time.Hour).Unix(),
			Member:    protocol.Member{ID: 2, EnglishName: "benny", Presence: protocol.PresenceAtDesk},
		})
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		state.mu.Lock()
		state.wsCount++
		state.mu.Unlock()
		frame, err := readFrameTimeout(conn, 2*time.Second)
		if err != nil || frame.Type != protocol.FrameAuth {
			return
		}
		var auth protocol.AuthData
		if err := frame.DecodeData(&auth); err != nil {
			return
		}
		state.mu.Lock()
		state.auths = append(state.auths, auth)
		state.mu.Unlock()
		_ = writeServerFrame(conn, protocol.FrameSnapshot, testSnapshot([]protocol.Request{req50}))
		for {
			f, err := readFrameTimeout(conn, 2*time.Second)
			if err != nil {
				return
			}
			switch f.Type {
			case protocol.FrameClientState:
				var cs protocol.ClientStateData
				if f.DecodeData(&cs) == nil {
					state.mu.Lock()
					state.clientStates = append(state.clientStates, cs)
					state.mu.Unlock()
				}
			case protocol.FramePing:
				_ = writeServerFrame(conn, protocol.FramePong, nil)
			}
		}
	})
	mux.HandleFunc("/api/snapshot", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-abc" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		refreshed := activeReq(60, 3, "lisa", protocol.ScopeMember, 2, protocol.RequestPending, 600)
		_ = json.NewEncoder(w).Encode(testSnapshot([]protocol.Request{refreshed}))
	})
	mux.HandleFunc("/api/requests/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-abc" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(protocol.ErrorResponse{Error: protocol.ErrorBody{
				Code: protocol.CodeUnauthorized, Message: "登录已过期，请重新登录",
			}})
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/api/requests/50/accept":
			state.mu.Lock()
			state.acceptCalls++
			state.mu.Unlock()
			updated := req50
			updated.Status = protocol.RequestAccepted
			updated.AcceptedBy = 2
			updated.AcceptedByName = "benny"
			updated.AcceptedAt = time.Now().Unix()
			_ = json.NewEncoder(w).Encode(updated)
		case "/api/requests/50/open":
			state.mu.Lock()
			state.openCalls++
			state.mu.Unlock()
			updated := req50
			updated.Status = protocol.RequestOpened
			updated.OpenedBy = 2
			updated.OpenedByName = "benny"
			updated.OpenedAt = time.Now().Unix()
			_ = json.NewEncoder(w).Encode(updated)
		default:
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(protocol.ErrorResponse{Error: protocol.ErrorBody{
				Code: protocol.CodeInvalidState, Message: "当前状态不允许该操作",
			}})
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	sound := &fakeSound{}
	notifier := &fakeNotifier{}
	restore := &fakeRestore{}
	emitter := &fakeEmitter{}
	ctrl := newTestController(t, Deps{
		Emit:         emitter.emit,
		Notify:       notifier,
		Restore:      restore.restore,
		Sound:        sound,
		LockDetector: &fakeLockDetector{},
		HTTPClient:   srv.Client(),
		WS:           fastWSOptions(),
	})

	if err := ctrl.Login(srv.URL+"/", "  BeNnY ", "secret-pass"); err != nil {
		t.Fatalf("Login 失败: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		st := ctrl.GetState()
		return st.Connection == ConnectionConnected && len(st.Alerts) == 1
	}, "WS 握手并收到快照提醒")

	state.mu.Lock()
	loginReq := *state.loginReq
	auths := append([]protocol.AuthData(nil), state.auths...)
	state.mu.Unlock()
	if loginReq.EnglishName != "benny" || loginReq.Password != "secret-pass" {
		t.Errorf("登录请求英文名应规范化为 benny 且口令原样发送: %+v", loginReq)
	}
	if len(auths) != 1 || auths[0].Token != "tok-abc" || auths[0].Client != protocol.ClientDesktop || auths[0].ScreenLocked || auths[0].ManualStatus != protocol.ManualAuto {
		t.Fatalf("WS 首帧鉴权不符: %+v", auths)
	}

	st := ctrl.GetState()
	if !st.LoggedIn || st.Me == nil || st.Me.ID != 2 || len(st.Members) != 3 {
		t.Fatalf("登录后状态不符: %+v", st)
	}
	alert, ok := findAlert(st.Alerts, 50)
	if !ok || !alert.CanAccept || !alert.CanOpen || !st.Ringing {
		t.Fatalf("请求 50 提醒不符: %+v ringing=%v", alert, st.Ringing)
	}
	if sound.count() != 1 || notifier.count() != 1 || restore.count() != 1 {
		t.Fatalf("收到求助应响铃/通知/恢复各 1 次: sound=%d notify=%d restore=%d", sound.count(), notifier.count(), restore.count())
	}

	// 登录后自动上报初始 client_state。
	waitUntil(t, time.Second, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.clientStates) >= 1
	}, "初始 client_state 上报")
	state.mu.Lock()
	firstState := state.clientStates[0]
	state.mu.Unlock()
	if firstState.ScreenLocked || firstState.ManualStatus != protocol.ManualAuto {
		t.Errorf("初始 client_state 不符: %+v", firstState)
	}

	// 手动切换 dnd/auto：状态通过 WS 上报，且不影响已有提醒通知与响铃次数。
	if err := ctrl.SetManualStatus("dnd"); err != nil {
		t.Fatalf("SetManualStatus(dnd) 失败: %v", err)
	}
	if ctrl.GetState().Ringing {
		t.Error("dnd 后不应响铃")
	}
	waitUntil(t, time.Second, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.clientStates) >= 2 && state.clientStates[len(state.clientStates)-1].ManualStatus == protocol.ManualDND
	}, "dnd client_state 上报")
	if err := ctrl.SetManualStatus("auto"); err != nil {
		t.Fatalf("SetManualStatus(auto) 失败: %v", err)
	}
	if !ctrl.GetState().Ringing {
		t.Error("恢复 auto 后存在提醒应回到响铃状态")
	}
	waitUntil(t, time.Second, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.clientStates) >= 3 && state.clientStates[len(state.clientStates)-1].ManualStatus == protocol.ManualAuto
	}, "auto client_state 上报")
	if sound.count() != 1 || notifier.count() != 1 || restore.count() != 1 {
		t.Fatalf("dnd→auto 不应重复通知/响铃: sound=%d notify=%d restore=%d", sound.count(), notifier.count(), restore.count())
	}

	// 接单：状态变为 accepted 且 acceptedByMe=true，不重复提醒。
	if err := ctrl.AcceptRequest(50); err != nil {
		t.Fatalf("AcceptRequest 失败: %v", err)
	}
	st = ctrl.GetState()
	alert, ok = findAlert(st.Alerts, 50)
	if !ok || alert.Status != protocol.RequestAccepted || !alert.AcceptedByMe || alert.CanAccept || !alert.CanOpen {
		t.Fatalf("接单后提醒状态不符: %+v", alert)
	}
	if sound.count() != 1 || notifier.count() != 1 || restore.count() != 1 {
		t.Fatalf("接单不应重复提醒: sound=%d notify=%d restore=%d", sound.count(), notifier.count(), restore.count())
	}

	// 已开门：提醒消失并停铃，最近记录出现该求助。
	if err := ctrl.OpenRequest(50); err != nil {
		t.Fatalf("OpenRequest 失败: %v", err)
	}
	st = ctrl.GetState()
	if len(st.Alerts) != 0 || st.Ringing {
		t.Fatalf("终态后应停铃清横幅: alerts=%d ringing=%v", len(st.Alerts), st.Ringing)
	}
	if len(st.ActiveRequests) != 0 {
		t.Errorf("终态后活动求助应为 0: %+v", st.ActiveRequests)
	}
	if rec, ok := findRequest(st.RecentRequests, 50); !ok || rec.Status != protocol.RequestOpened {
		t.Errorf("最近记录应包含已开门求助: %+v", st.RecentRequests)
	}

	// 服务端业务错误映射为 *apperr.Error 且保留中文消息。
	err := ctrl.AcceptRequest(999)
	if err == nil {
		t.Fatal("AcceptRequest(999) 应返回错误")
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("错误类型应为 *apperr.Error，实际 %T: %v", err, err)
	}
	if ae.Code != apperr.CodeConflict || ae.Message != "当前状态不允许该操作" {
		t.Errorf("错误映射不符: %+v", ae)
	}
	// 操作失败后控制器自动通过 REST 刷新快照，界面不应停留在旧状态。
	st = ctrl.GetState()
	if active, ok := findRequest(st.ActiveRequests, 60); !ok || active.Status != protocol.RequestPending {
		t.Errorf("操作失败后应刷新快照并包含新活动求助 60: %+v", st.ActiveRequests)
	}
	if alert, ok := findAlert(st.Alerts, 60); !ok || !alert.CanAccept || !alert.CanOpen {
		t.Errorf("刷新后的活动求助应进入本机提醒: %+v", st.Alerts)
	}

	state.mu.Lock()
	acceptCalls, openCalls := state.acceptCalls, state.openCalls
	state.mu.Unlock()
	if acceptCalls != 1 || openCalls != 1 {
		t.Errorf("动作调用次数不符: accept=%d open=%d", acceptCalls, openCalls)
	}

	// 配置落盘：保存令牌与英文名，绝不保存共用口令。
	cfgText := readSavedConfig(t)
	for _, want := range []string{`"door_token": "tok-abc"`, `"door_english_name": "benny"`, `"door_manual_status": "auto"`} {
		if !strings.Contains(cfgText, want) {
			t.Errorf("配置缺少 %s: %s", want, cfgText)
		}
	}
	if strings.Contains(cfgText, "secret-pass") || strings.Contains(strings.ToLower(cfgText), "password") {
		t.Errorf("配置文件不应包含口令字段/明文: %s", cfgText)
	}
}

func TestControllerLoginValidationAndBadCredentials(t *testing.T) {
	serverHit := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		serverHit++
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(protocol.ErrorResponse{Error: protocol.ErrorBody{
			Code: protocol.CodeInvalidCredentials, Message: "英文名或共用口令不正确",
		}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	ctrl := newTestController(t, Deps{HTTPClient: srv.Client(), WS: fastWSOptions()})

	cases := []struct {
		name    string
		url     string
		english string
		pass    string
		wantSub string
	}{
		{"非法地址协议", "ftp://example.com", "benny", "pw", "http:// 或 https://"},
		{"无效地址", "http://", "benny", "pw", "服务器地址格式不正确"},
		{"空英文名", srv.URL, " ", "pw", "英文名"},
		{"非法英文名", srv.URL, "张三", "pw", "英文名"},
		{"空口令", srv.URL, "benny", "  ", "口令"},
	}
	for _, tc := range cases {
		err := ctrl.Login(tc.url, tc.english, tc.pass)
		if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
			t.Errorf("%s: 错误应包含 %q，实际: %v", tc.name, tc.wantSub, err)
		}
	}
	if serverHit != 0 {
		t.Errorf("入参校验失败不应请求服务端，实际请求 %d 次", serverHit)
	}

	err := ctrl.Login(srv.URL, "benny", "wrong-pass")
	if err == nil || !strings.Contains(err.Error(), "英文名或共用口令不正确") {
		t.Fatalf("错误口令应返回服务端中文提示，实际: %v", err)
	}
	if serverHit != 1 {
		t.Errorf("服务端请求次数 = %d，期望 1", serverHit)
	}
	if st := ctrl.GetState(); st.LoggedIn || st.Me != nil {
		t.Errorf("登录失败不应进入已登录状态: %+v", st)
	}
	if cfgText := readSavedConfig(t); strings.Contains(cfgText, "wrong-pass") || !strings.Contains(cfgText, `"door_token": ""`) {
		t.Errorf("登录失败不应写入口令或令牌: %s", cfgText)
	}
}

func TestControllerUnauthorizedExpiresSession(t *testing.T) {
	var wsCount int
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.LoginResponse{
			Token: "tok-old", ExpiresAt: time.Now().Add(time.Hour).Unix(),
			Member: protocol.Member{ID: 2, EnglishName: "benny"},
		})
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		mu.Lock()
		wsCount++
		mu.Unlock()
		frame, err := readFrameTimeout(conn, 2*time.Second)
		if err != nil || frame.Type != protocol.FrameAuth {
			return
		}
		_ = writeServerFrame(conn, protocol.FrameError, protocol.ErrorBody{
			Code: protocol.CodeUnauthorized, Message: "登录已过期，请重新登录",
		})
		_ = conn.Close(websocket.StatusCode(protocol.WSCloseAuthFailed), "unauthorized")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	emitter := &fakeEmitter{}
	sound := &fakeSound{}
	ctrl := newTestController(t, Deps{
		Emit:         emitter.emit,
		Sound:        sound,
		LockDetector: &fakeLockDetector{},
		HTTPClient:   srv.Client(),
		WS:           fastWSOptions(),
	})
	if err := ctrl.Login(srv.URL, "benny", "pw"); err != nil {
		t.Fatalf("Login 失败: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		st := ctrl.GetState()
		return !st.LoggedIn && st.Connection == ConnectionDisconnected && st.AuthNotice != ""
	}, "令牌失效后清理会话")

	st := ctrl.GetState()
	if st.AuthNotice != "登录已过期，请重新登录" {
		t.Errorf("AuthNotice 不符: %q", st.AuthNotice)
	}
	if st.Me != nil || len(st.Members) != 0 || len(st.Alerts) != 0 || st.Ringing {
		t.Errorf("令牌失效后应清空成员/提醒: %+v", st)
	}
	if cfgText := readSavedConfig(t); strings.Contains(cfgText, "tok-old") {
		t.Errorf("令牌失效后配置不应保留旧令牌: %s", cfgText)
	}
	if !strings.Contains(readSavedConfig(t), `"door_token": ""`) {
		t.Errorf("配置中 door_token 应被清空: %s", readSavedConfig(t))
	}
	time.Sleep(120 * time.Millisecond)
	mu.Lock()
	count := wsCount
	mu.Unlock()
	if count != 1 {
		t.Errorf("4001 后不应自动重连，WS 连接次数 = %d", count)
	}
	foundUnauthorized := false
	for _, ev := range emitter.byName(EventError) {
		if body, ok := ev.data.(protocol.ErrorBody); ok && body.Code == protocol.CodeUnauthorized {
			foundUnauthorized = true
		}
	}
	if !foundUnauthorized {
		t.Error("应通过 door:error 推送 UNAUTHORIZED 事件")
	}
}

func TestControllerReplacedAndManualReconnect(t *testing.T) {
	var mu sync.Mutex
	wsCount := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.LoginResponse{
			Token: "tok-new", ExpiresAt: time.Now().Add(time.Hour).Unix(),
			Member: protocol.Member{ID: 2, EnglishName: "benny"},
		})
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		mu.Lock()
		wsCount++
		n := wsCount
		mu.Unlock()
		frame, err := readFrameTimeout(conn, 2*time.Second)
		if err != nil || frame.Type != protocol.FrameAuth {
			return
		}
		if n == 1 {
			_ = writeServerFrame(conn, protocol.FrameError, protocol.ErrorBody{
				Code: protocol.CodeReplaced, Message: "已在其他设备登录",
			})
			_ = conn.Close(websocket.StatusCode(protocol.WSCloseReplaced), "replaced")
			return
		}
		req := activeReq(60, 1, "kevin", protocol.ScopeAll, 0, protocol.RequestPending, 600)
		_ = writeServerFrame(conn, protocol.FrameSnapshot, testSnapshot([]protocol.Request{req}))
		for {
			f, err := readFrameTimeout(conn, 2*time.Second)
			if err != nil {
				return
			}
			if f.Type == protocol.FramePing {
				_ = writeServerFrame(conn, protocol.FramePong, nil)
			}
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	emitter := &fakeEmitter{}
	ctrl := newTestController(t, Deps{
		Emit:         emitter.emit,
		LockDetector: &fakeLockDetector{},
		HTTPClient:   srv.Client(),
		WS:           fastWSOptions(),
	})
	if err := ctrl.Login(srv.URL, "benny", "pw"); err != nil {
		t.Fatalf("Login 失败: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		st := ctrl.GetState()
		return st.Connection == ConnectionDisconnected && st.ConnectionMessage == "已在其他设备登录"
	}, "4002 替换断开")

	st := ctrl.GetState()
	if !st.LoggedIn || st.EnglishName != "benny" {
		t.Errorf("被替换后应保留登录状态与令牌: %+v", st)
	}
	if !strings.Contains(readSavedConfig(t), "tok-new") {
		t.Error("被替换后配置应保留令牌")
	}
	time.Sleep(120 * time.Millisecond)
	mu.Lock()
	count := wsCount
	mu.Unlock()
	if count != 1 {
		t.Fatalf("4002 后禁止自动重连，连接次数 = %d", count)
	}
	foundReplaced := false
	for _, ev := range emitter.byName(EventError) {
		if body, ok := ev.data.(protocol.ErrorBody); ok && body.Code == protocol.CodeReplaced {
			foundReplaced = true
		}
	}
	if !foundReplaced {
		t.Error("应通过 door:error 推送 REPLACED 事件")
	}

	// 手动重连接管后恢复正常。
	if err := ctrl.Reconnect(); err != nil {
		t.Fatalf("Reconnect 失败: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		st := ctrl.GetState()
		return st.Connection == ConnectionConnected && len(st.Alerts) == 1
	}, "手动重连收到快照")
	mu.Lock()
	count = wsCount
	mu.Unlock()
	if count != 2 {
		t.Errorf("手动重连后连接次数 = %d，期望 2", count)
	}
	if st := ctrl.GetState(); st.ConnectionMessage != "" {
		t.Errorf("重连成功后 ConnectionMessage 应清空: %q", st.ConnectionMessage)
	}
}

func TestControllerLogoutClearsSessionKeepsPrefs(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.LoginResponse{
			Token: "tok-logout", ExpiresAt: time.Now().Add(time.Hour).Unix(),
			Member: protocol.Member{ID: 2, EnglishName: "benny"},
		})
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		frame, err := readFrameTimeout(conn, 2*time.Second)
		if err != nil || frame.Type != protocol.FrameAuth {
			return
		}
		_ = writeServerFrame(conn, protocol.FrameSnapshot, testSnapshot(nil))
		for {
			f, err := readFrameTimeout(conn, 2*time.Second)
			if err != nil {
				return
			}
			if f.Type == protocol.FramePing {
				_ = writeServerFrame(conn, protocol.FramePong, nil)
			}
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	ctrl := newTestController(t, Deps{
		Emit:         func(string, any) {},
		LockDetector: &fakeLockDetector{},
		HTTPClient:   srv.Client(),
		WS:           fastWSOptions(),
	})
	if err := ctrl.Login(srv.URL, "benny", "pw"); err != nil {
		t.Fatalf("Login 失败: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return ctrl.GetState().Connection == ConnectionConnected
	}, "连接成功")
	if err := ctrl.SetManualStatus("away"); err != nil {
		t.Fatalf("SetManualStatus(away) 失败: %v", err)
	}
	if err := ctrl.SetNotifyPrefs(false, true); err != nil {
		t.Fatalf("SetNotifyPrefs 失败: %v", err)
	}
	if err := ctrl.Logout(); err != nil {
		t.Fatalf("Logout 失败: %v", err)
	}
	st := ctrl.GetState()
	if st.LoggedIn || st.EnglishName != "" || st.Me != nil || st.Connection != ConnectionDisconnected {
		t.Fatalf("退出后状态不符: %+v", st)
	}
	if st.ManualStatus != protocol.ManualAuto || st.NotifySound || !st.NotifySystem {
		t.Errorf("退出后手动状态应回 auto 且保留通知偏好: %+v", st)
	}
	cfgText := readSavedConfig(t)
	if strings.Contains(cfgText, "tok-logout") || strings.Contains(cfgText, `"door_english_name": "benny"`) {
		t.Errorf("退出后配置应清除令牌与英文名: %s", cfgText)
	}
	if !strings.Contains(cfgText, `"door_server_url": "`+srv.URL+`"`) {
		t.Errorf("退出后应保留服务端地址: %s", cfgText)
	}
	if !strings.Contains(cfgText, `"door_notify_sound": false`) || !strings.Contains(cfgText, `"door_notify_system": true`) {
		t.Errorf("退出后通知偏好不符: %s", cfgText)
	}
	if err := ctrl.Reconnect(); err == nil || !strings.Contains(err.Error(), "请先登录") {
		t.Errorf("未登录时 Reconnect 应提示先登录，实际: %v", err)
	}
}

func TestAvatarDataFetchesAndResolvesRelativeURL(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake-avatar")
	mux := http.NewServeMux()
	mux.HandleFunc("/avatars/benny.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	mux.HandleFunc("/remote.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg; charset=binary")
		_, _ = w.Write([]byte("jpg"))
	})
	mux.HandleFunc("/text", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("not an image"))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(make([]byte, maxAvatarBytes+1))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg := newTestConfig(t)
	cfg.DoorServerURL = srv.URL
	ctrl := NewController(cfg, Deps{LockDetector: &fakeLockDetector{}})
	t.Cleanup(ctrl.Close)

	got, err := ctrl.AvatarData("/avatars/benny.png")
	if err != nil {
		t.Fatalf("拉取相对头像失败: %v", err)
	}
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	if got != want {
		t.Fatalf("相对头像 data URL 不匹配: got %q want %q", got, want)
	}

	got, err = ctrl.AvatarData(srv.URL + "/remote.jpg")
	if err != nil {
		t.Fatalf("拉取绝对头像失败: %v", err)
	}
	if got != "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString([]byte("jpg")) {
		t.Fatalf("绝对头像 data URL 不匹配: %q", got)
	}

	badInputs := []string{"", "avatars/benny.png", "//evil.example/x.png", "file:///etc/passwd"}
	for _, in := range badInputs {
		if _, err := ctrl.AvatarData(in); err == nil {
			t.Errorf("非法头像地址 %q 应被拒绝", in)
		}
	}

	if _, err := ctrl.AvatarData(srv.URL + "/missing.png"); err == nil {
		t.Error("404 头像应返回错误")
	}
	if _, err := ctrl.AvatarData(srv.URL + "/text"); err == nil {
		t.Error("非图片响应应返回错误")
	}
	if _, err := ctrl.AvatarData(srv.URL + "/big"); err == nil {
		t.Error("超过大小上限的头像应返回错误")
	}
}
