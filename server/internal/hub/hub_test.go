package hub

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bangkaimeng/pkg/protocol"
	"bangkaimeng/server/internal/auth"
	"bangkaimeng/server/internal/store"
)

type fakeClock struct {
	sec atomic.Int64
}

func newFakeClock(sec int64) *fakeClock {
	c := &fakeClock{}
	c.sec.Store(sec)
	return c
}

func (c *fakeClock) Now() time.Time {
	return time.Unix(c.sec.Load(), 0)
}

func (c *fakeClock) Advance(d time.Duration) {
	c.sec.Add(int64(d / time.Second))
}

type testEnv struct {
	t     *testing.T
	clock *fakeClock
	st    *store.Store
	auth  *auth.Manager
	hub   *Hub
	srv   *httptest.Server
	wsURL string
}

func newTestEnv(t *testing.T, opts Options) *testEnv {
	t.Helper()
	clock := newFakeClock(1_700_000_000)
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	am, err := auth.New("pw", time.Hour, auth.WithClock(clock.Now))
	if err != nil {
		t.Fatalf("创建 auth 失败: %v", err)
	}
	if opts.Now == nil {
		opts.Now = clock.Now
	}
	h, err := New(st, am, opts)
	if err != nil {
		t.Fatalf("创建 Hub 失败: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(h.ServeWS))
	env := &testEnv{
		t:     t,
		clock: clock,
		st:    st,
		auth:  am,
		hub:   h,
		srv:   srv,
		wsURL: "ws" + strings.TrimPrefix(srv.URL, "http"),
	}
	t.Cleanup(func() {
		h.CloseAll(websocket.StatusGoingAway, "test done")
		srv.Close()
		_ = st.Close()
	})
	return env
}

func (e *testEnv) ensureMember(raw string) protocol.Member {
	e.t.Helper()
	m, _, apiErr := e.hub.EnsureMember(raw)
	if apiErr != nil {
		e.t.Fatalf("EnsureMember(%q) 失败: %v", raw, apiErr)
	}
	return m
}

func (e *testEnv) tokenFor(m protocol.Member) string {
	e.t.Helper()
	token, _, err := e.auth.Issue(m.ID, m.EnglishName)
	if err != nil {
		e.t.Fatalf("签发令牌失败: %v", err)
	}
	return token
}

type wsEvent struct {
	frame       protocol.Frame
	err         error
	closeStatus websocket.StatusCode
}

type testWS struct {
	t      *testing.T
	conn   *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	events chan wsEvent
}

// newTestWS 启动后台读协程，把帧/错误送入 channel。
// 断言超时只放弃等待，不会取消底层 Read（coder/websocket 取消 Read ctx 会直接关闭连接）。
func newTestWS(t *testing.T, ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn) *testWS {
	c := &testWS{t: t, conn: conn, ctx: ctx, cancel: cancel, events: make(chan wsEvent, 256)}
	push := func(ev wsEvent) {
		select {
		case c.events <- ev:
		case <-ctx.Done():
		}
	}
	go func() {
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				push(wsEvent{err: err, closeStatus: websocket.CloseStatus(err)})
				return
			}
			if typ != websocket.MessageText {
				push(wsEvent{err: errors.New("非文本帧")})
				continue
			}
			frame, err := protocol.ParseFrame(data)
			if err != nil {
				push(wsEvent{err: err})
				continue
			}
			push(wsEvent{frame: frame})
		}
	}()
	return c
}

func (c *testWS) close() {
	_ = c.conn.Close(websocket.StatusNormalClosure, "bye")
	c.cancel()
}

func (c *testWS) write(frameType string, data any) {
	c.t.Helper()
	raw, err := protocol.MarshalFrame(frameType, data)
	if err != nil {
		c.t.Fatalf("MarshalFrame 失败: %v", err)
	}
	c.writeRaw(raw)
}

func (c *testWS) writeRaw(raw []byte) {
	c.t.Helper()
	if err := c.tryWriteRaw(raw); err != nil {
		c.t.Fatalf("WS 写入失败: %v", err)
	}
}

func (c *testWS) tryWriteRaw(raw []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return c.conn.Write(ctx, websocket.MessageText, raw)
}

func (e *testEnv) dialNoAuth() (*testWS, error) {
	ctx, cancel := context.WithCancel(context.Background())
	conn, _, err := websocket.Dial(ctx, e.wsURL, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	return newTestWS(e.t, ctx, cancel, conn), nil
}

func (e *testEnv) dialRaw(token, role string, locked bool, manual protocol.ManualStatus) (*testWS, error) {
	c, err := e.dialNoAuth()
	if err != nil {
		return nil, err
	}
	raw, err := protocol.MarshalFrame(protocol.FrameAuth, protocol.AuthData{
		Token: token, Client: role, ScreenLocked: locked, ManualStatus: manual,
	})
	if err != nil {
		c.cancel()
		_ = c.conn.CloseNow()
		return nil, err
	}
	if err := c.tryWriteRaw(raw); err != nil {
		c.cancel()
		_ = c.conn.CloseNow()
		return nil, err
	}
	return c, nil
}

func readTestFrame(c *testWS, timeout time.Duration) (protocol.Frame, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ev := <-c.events:
		if ev.err != nil {
			return protocol.Frame{}, ev.err
		}
		return ev.frame, nil
	case <-timer.C:
		return protocol.Frame{}, context.DeadlineExceeded
	}
}

// expectCloseStatus 等待并断言连接以指定关闭码结束。
func expectCloseStatus(t *testing.T, c *testWS, want websocket.StatusCode) {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case ev := <-c.events:
		if ev.err == nil {
			t.Fatalf("期望连接关闭，却收到帧 %s: %s", ev.frame.Type, string(ev.frame.Data))
		}
		if ev.closeStatus != want {
			t.Fatalf("关闭码 = %v，期望 %d（err=%v）", ev.closeStatus, want, ev.err)
		}
	case <-timer.C:
		t.Fatalf("等待连接关闭（期望 %d）超时", want)
	}
}

func (e *testEnv) connect(token, role string, locked bool, manual protocol.ManualStatus) (*testWS, protocol.Snapshot) {
	e.t.Helper()
	c, err := e.dialRaw(token, role, locked, manual)
	if err != nil {
		e.t.Fatalf("WS 连接失败: %v", err)
	}
	frame, err := readTestFrame(c, 2*time.Second)
	if err != nil {
		e.t.Fatalf("读取快照失败: %v", err)
	}
	if frame.Type != protocol.FrameSnapshot {
		e.t.Fatalf("鉴权后首帧应为 snapshot，得到 %s", frame.Type)
	}
	var snap protocol.Snapshot
	if err := frame.DecodeData(&snap); err != nil {
		e.t.Fatalf("解析快照失败: %v", err)
	}
	return c, snap
}

// readUntil 跳过其他事件，直到读到指定类型（用于断言目标事件最终到达）。
func readUntil(c *testWS, wantType string, timeout time.Duration) protocol.Frame {
	c.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		remain := time.Until(deadline)
		if remain <= 0 {
			c.t.Fatalf("等待事件 %s 超时", wantType)
		}
		frame, err := readTestFrame(c, remain)
		if err != nil {
			c.t.Fatalf("等待事件 %s 时读取失败: %v", wantType, err)
		}
		if frame.Type == wantType {
			return frame
		}
	}
}

// expectNoFrame 在等待窗口内不得收到任何帧或断开。
func expectNoFrame(c *testWS, wait time.Duration) {
	c.t.Helper()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case ev := <-c.events:
		if ev.err != nil {
			c.t.Fatalf("连接不应关闭，却收到错误: %v", ev.err)
		}
		c.t.Fatalf("不应收到事件，却收到 %s: %s", ev.frame.Type, string(ev.frame.Data))
	case <-timer.C:
	}
}

func expectErrorCode(t *testing.T, frame protocol.Frame, wantCode string) {
	t.Helper()
	if frame.Type != protocol.FrameError {
		t.Fatalf("期望 error 帧，得到 %s", frame.Type)
	}
	var body protocol.ErrorBody
	if err := frame.DecodeData(&body); err != nil {
		t.Fatalf("解析 error 帧失败: %v", err)
	}
	if body.Code != wantCode {
		t.Fatalf("错误码 = %q，期望 %q", body.Code, wantCode)
	}
}

func decodeRequest(t *testing.T, frame protocol.Frame) protocol.Request {
	t.Helper()
	var req protocol.Request
	if err := frame.DecodeData(&req); err != nil {
		t.Fatalf("解析 request 载荷失败: %v", err)
	}
	return req
}

func decodePresence(t *testing.T, frame protocol.Frame) protocol.Member {
	t.Helper()
	var m protocol.Member
	if err := frame.DecodeData(&m); err != nil {
		t.Fatalf("解析 presence 载荷失败: %v", err)
	}
	return m
}

func TestWSAuthTimeoutInvalidTokenAndInvalidFrame(t *testing.T) {
	env := newTestEnv(t, Options{AuthTimeout: 150 * time.Millisecond})
	benny := env.ensureMember("benny")
	token := env.tokenFor(benny)

	t.Run("未发送 auth 超时", func(t *testing.T) {
		c, err := env.dialNoAuth()
		if err != nil {
			t.Fatal(err)
		}
		defer c.close()
		frame, err := readTestFrame(c, 2*time.Second)
		if err != nil {
			t.Fatalf("读取超时错误帧失败: %v", err)
		}
		expectErrorCode(t, frame, protocol.CodeAuthTimeout)
		expectCloseStatus(t, c, websocket.StatusCode(protocol.WSCloseAuthFailed))
	})

	t.Run("无效令牌", func(t *testing.T) {
		c, err := env.dialRaw("invalid-token", protocol.ClientH5, false, "")
		if err != nil {
			t.Fatal(err)
		}
		defer c.close()
		frame, err := readTestFrame(c, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		expectErrorCode(t, frame, protocol.CodeUnauthorized)
		expectCloseStatus(t, c, websocket.StatusCode(protocol.WSCloseAuthFailed))
	})

	t.Run("首帧不是 auth", func(t *testing.T) {
		c, err := env.dialNoAuth()
		if err != nil {
			t.Fatal(err)
		}
		defer c.close()
		c.write(protocol.FramePing, nil)
		frame, err := readTestFrame(c, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		expectErrorCode(t, frame, protocol.CodeInvalidMessage)
		expectCloseStatus(t, c, websocket.StatusCode(protocol.WSCloseAuthFailed))
	})

	t.Run("合法 H5 登录与心跳", func(t *testing.T) {
		c, snap := env.connect(token, protocol.ClientH5, false, "")
		defer c.close()
		if snap.Me.EnglishName != "benny" || snap.Me.Presence != protocol.PresenceOffline {
			t.Fatalf("H5 快照的 me 不符: %+v", snap.Me)
		}
		if snap.Members == nil || snap.ActiveRequests == nil || snap.RecentRequests == nil {
			t.Fatalf("快照列表不应为 nil: %+v", snap)
		}
		if snap.RequestTTLSeconds != 120 || snap.ServerTime == 0 {
			t.Fatalf("快照 TTL/时间不符: %+v", snap)
		}
		for i := 0; i < 2; i++ {
			c.write(protocol.FramePing, nil)
			frame, err := readTestFrame(c, 2*time.Second)
			if err != nil || frame.Type != protocol.FramePong {
				t.Fatalf("第 %d 次心跳应返回 pong: frame=%+v err=%v", i+1, frame, err)
			}
		}
	})
}

func TestPresenceAggregationReplacementAndMemberBroadcast(t *testing.T) {
	env := newTestEnv(t, Options{})
	benny := env.ensureMember("benny")
	kevin := env.ensureMember("kevin")
	bennyToken := env.tokenFor(benny)
	kevinToken := env.tokenFor(kevin)

	// benny 只开 H5，不影响 kevin 的在线状态；同时观察事件。
	observer, snap := env.connect(bennyToken, protocol.ClientH5, false, "")
	defer observer.close()
	if len(snap.Members) != 2 || snap.Members[0].EnglishName != "benny" || snap.Members[1].EnglishName != "kevin" {
		t.Fatalf("成员应按英文名排序: %+v", snap.Members)
	}
	if snap.Members[0].AvatarURL != "/avatars/benny.png" || snap.Members[1].AvatarURL != "/avatars/kevin.png" {
		t.Fatalf("头像 URL 不符: %+v", snap.Members)
	}
	if snap.Members[1].Presence != protocol.PresenceOffline {
		t.Fatalf("kevin 初始应为 offline: %+v", snap.Members[1])
	}

	// 新成员登录广播离线状态。
	lisa, created, apiErr := env.hub.EnsureMember(" Lisa ")
	if apiErr != nil || !created || lisa.EnglishName != "lisa" {
		t.Fatalf("创建 lisa 失败: %+v created=%v err=%v", lisa, created, apiErr)
	}
	frame := readUntil(observer, protocol.FramePresenceChanged, 2*time.Second)
	if m := decodePresence(t, frame); m.EnglishName != "lisa" || m.Presence != protocol.PresenceOffline || m.AvatarURL != "/avatars/lisa.png" {
		t.Fatalf("新成员广播不符: %+v", m)
	}

	// 桌面连接：离线 → at_desk。
	d1, d1Snap := env.connect(kevinToken, protocol.ClientDesktop, false, protocol.ManualAuto)
	if d1Snap.Me.Presence != protocol.PresenceAtDesk {
		t.Fatalf("桌面连接后快照应为 at_desk: %+v", d1Snap.Me)
	}
	frame = readUntil(observer, protocol.FramePresenceChanged, 2*time.Second)
	if m := decodePresence(t, frame); m.EnglishName != "kevin" || m.Presence != protocol.PresenceAtDesk {
		t.Fatalf("presence 广播不符: %+v", m)
	}
	expectNoFrame(d1, 100*time.Millisecond) // 新连接不应收到自己的重复 presence 事件

	// 新桌面连接替换旧连接：旧连接收到 REPLACED + 4002，状态从 at_desk → away（锁屏）。
	d2, d2Snap := env.connect(kevinToken, protocol.ClientDesktop, true, protocol.ManualAuto)
	defer d2.close()
	if d2Snap.Me.Presence != protocol.PresenceAway {
		t.Fatalf("锁屏桌面快照应为 away: %+v", d2Snap.Me)
	}
	frame = readUntil(observer, protocol.FramePresenceChanged, 2*time.Second)
	if m := decodePresence(t, frame); m.Presence != protocol.PresenceAway {
		t.Fatalf("替换后应广播 away: %+v", m)
	}
	oldFrame, err := readTestFrame(d1, 2*time.Second)
	if err != nil {
		t.Fatalf("旧连接应收到 REPLACED 错误帧: %v", err)
	}
	expectErrorCode(t, oldFrame, protocol.CodeReplaced)
	_, err = readTestFrame(d1, 2*time.Second)
	if websocket.CloseStatus(err) != websocket.StatusCode(protocol.WSCloseReplaced) {
		t.Fatalf("旧连接关闭码 = %v，期望 4002（err=%v）", websocket.CloseStatus(err), err)
	}

	// 手动状态优先级：dnd 覆盖锁屏/未锁屏。
	d2.write(protocol.FrameClientState, protocol.ClientStateData{ScreenLocked: false, ManualStatus: protocol.ManualDND})
	frame = readUntil(observer, protocol.FramePresenceChanged, 2*time.Second)
	if m := decodePresence(t, frame); m.Presence != protocol.PresenceDND {
		t.Fatalf("手动 dnd 应广播 dnd: %+v", m)
	}
	expectNoFrame(observer, 100*time.Millisecond)

	// 切回自动且未锁屏 → at_desk。
	d2.write(protocol.FrameClientState, protocol.ClientStateData{ScreenLocked: false, ManualStatus: protocol.ManualAuto})
	frame = readUntil(observer, protocol.FramePresenceChanged, 2*time.Second)
	if m := decodePresence(t, frame); m.Presence != protocol.PresenceAtDesk {
		t.Fatalf("切回 auto 应广播 at_desk: %+v", m)
	}

	// 手动暂离 → away。
	d2.write(protocol.FrameClientState, protocol.ClientStateData{ScreenLocked: false, ManualStatus: protocol.ManualAway})
	frame = readUntil(observer, protocol.FramePresenceChanged, 2*time.Second)
	if m := decodePresence(t, frame); m.Presence != protocol.PresenceAway {
		t.Fatalf("手动 away 应广播 away: %+v", m)
	}

	// 观察者 H5 快照：成员 kevin 为 away；benny 仅 H5 仍为 offline。
	snap2, apiErr := env.hub.SnapshotFor(benny.ID)
	if apiErr != nil {
		t.Fatal(apiErr)
	}
	if snap2.Me.Presence != protocol.PresenceOffline {
		t.Fatalf("仅 H5 连接不应影响 presence: %+v", snap2.Me)
	}
	foundAway := false
	for _, m := range snap2.Members {
		if m.EnglishName == "kevin" && m.Presence == protocol.PresenceAway {
			foundAway = true
		}
	}
	if !foundAway {
		t.Fatalf("快照中 kevin 应为 away: %+v", snap2.Members)
	}

	// 关闭最新桌面连接 → offline。
	_ = d2.conn.Close(websocket.StatusNormalClosure, "bye")
	frame = readUntil(observer, protocol.FramePresenceChanged, 2*time.Second)
	if m := decodePresence(t, frame); m.Presence != protocol.PresenceOffline {
		t.Fatalf("桌面断开后应广播 offline: %+v", m)
	}
}

func TestRequestLifecyclePermissionsAndBroadcasts(t *testing.T) {
	env := newTestEnv(t, Options{})
	benny := env.ensureMember("benny")
	kevin := env.ensureMember("kevin")
	lisa := env.ensureMember("lisa")
	bennyToken := env.tokenFor(benny)
	kevinToken := env.tokenFor(kevin)
	lisaToken := env.tokenFor(lisa)

	h5Benny, _ := env.connect(bennyToken, protocol.ClientH5, false, "")
	defer h5Benny.close()
	h5Lisa, _ := env.connect(lisaToken, protocol.ClientH5, false, "")
	defer h5Lisa.close()
	deskKevin, _ := env.connect(kevinToken, protocol.ClientDesktop, false, protocol.ManualAuto)
	defer deskKevin.close()
	// 消费 kevin 上线带来的 presence 广播。
	readUntil(h5Benny, protocol.FramePresenceChanged, 2*time.Second)
	readUntil(h5Lisa, protocol.FramePresenceChanged, 2*time.Second)
	// kevin 自己不接收自己的上线事件；清掉可能的残留无需处理。

	// 1) 全员广播：benny 创建，所有连接收到 request.created。
	req, apiErr := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll})
	if apiErr != nil {
		t.Fatalf("创建全员求助失败: %v", apiErr)
	}
	if req.Status != protocol.RequestPending || req.Scope != protocol.ScopeAll || req.TargetMemberID != 0 ||
		req.Message != protocol.DefaultRequestText || req.RequesterName != "benny" ||
		req.ExpiresAt != env.clock.Now().Unix()+120 {
		t.Fatalf("创建结果不符: %+v", req)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		f := readUntil(c, protocol.FrameRequestCreated, 2*time.Second)
		if got := decodeRequest(t, f); got.ID != req.ID || got.Status != protocol.RequestPending {
			t.Fatalf("request.created 载荷不符: %+v", got)
		}
	}

	// 发起人不能接自己的求助。
	if _, e := env.hub.AcceptRequest(benny.ID, req.ID); e == nil || e.Status != http.StatusForbidden || e.Code != protocol.CodeForbidden {
		t.Fatalf("发起人接单应 403 FORBIDDEN，得到 %+v", e)
	}
	// lisa 接单。
	accepted, e := env.hub.AcceptRequest(lisa.ID, req.ID)
	if e != nil || accepted.Status != protocol.RequestAccepted || accepted.AcceptedBy != lisa.ID || accepted.AcceptedByName != "lisa" {
		t.Fatalf("lisa 接单失败: %+v err=%v", accepted, e)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		f := readUntil(c, protocol.FrameRequestUpdated, 2*time.Second)
		if got := decodeRequest(t, f); got.Status != protocol.RequestAccepted || got.AcceptedBy != lisa.ID {
			t.Fatalf("request.updated(accepted) 载荷不符: %+v", got)
		}
	}
	// 他人再接单 → 409 ALREADY_ACCEPTED；同人重复接单幂等且不广播。
	if _, e := env.hub.AcceptRequest(kevin.ID, req.ID); e == nil || e.Status != http.StatusConflict || e.Code != protocol.CodeAlreadyAccepted {
		t.Fatalf("他人重复接单应 409 ALREADY_ACCEPTED，得到 %+v", e)
	}
	if again, e := env.hub.AcceptRequest(lisa.ID, req.ID); e != nil || again.Status != protocol.RequestAccepted {
		t.Fatalf("同人重复接单应幂等 200: %+v err=%v", again, e)
	}
	expectNoFrame(h5Benny, 100*time.Millisecond)

	// 全员求助：任何非发起人都可以开门（kevin 直接点已开门）。
	opened, e := env.hub.OpenRequest(kevin.ID, req.ID)
	if e != nil || opened.Status != protocol.RequestOpened || opened.OpenedBy != kevin.ID || opened.OpenedByName != "kevin" {
		t.Fatalf("kevin 开门失败: %+v err=%v", opened, e)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		f := readUntil(c, protocol.FrameRequestUpdated, 2*time.Second)
		if got := decodeRequest(t, f); got.Status != protocol.RequestOpened || got.OpenedBy != kevin.ID {
			t.Fatalf("request.updated(opened) 载荷不符: %+v", got)
		}
	}
	// 已 opened 再 open 幂等 200 且不重复广播。
	if again, e := env.hub.OpenRequest(lisa.ID, req.ID); e != nil || again.Status != protocol.RequestOpened || again.OpenedBy != kevin.ID {
		t.Fatalf("已 opened 重复 open 应幂等: %+v err=%v", again, e)
	}
	expectNoFrame(h5Benny, 100*time.Millisecond)

	// 2) 点名 kevin：只有 kevin 可以接单/开门；benny 可取消；lisa 取消 403。
	specific, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{
		Scope: protocol.ScopeMember, TargetMemberID: kevin.ID, Message: "  回来开下门  ",
	})
	if e != nil || specific.TargetMemberID != kevin.ID || specific.TargetName != "kevin" || specific.Message != "回来开下门" {
		t.Fatalf("点名创建失败: %+v err=%v", specific, e)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		f := readUntil(c, protocol.FrameRequestCreated, 2*time.Second)
		if got := decodeRequest(t, f); got.ID != specific.ID {
			t.Fatalf("点名 request.created 不符: %+v", got)
		}
	}
	for _, actor := range []uint{lisa.ID, benny.ID} {
		_, e := env.hub.AcceptRequest(actor, specific.ID)
		if e == nil || e.Status != http.StatusForbidden || e.Code != protocol.CodeForbidden {
			t.Fatalf("actor=%d 对点名求助接单应 403，得到 %+v", actor, e)
		}
	}
	if _, e := env.hub.CancelRequest(lisa.ID, specific.ID); e == nil || e.Status != http.StatusForbidden || e.Code != protocol.CodeForbidden {
		t.Fatalf("非发起人取消应 403，得到 %+v", e)
	}
	if acc, e := env.hub.AcceptRequest(kevin.ID, specific.ID); e != nil || acc.Status != protocol.RequestAccepted {
		t.Fatalf("目标 kevin 接单失败: %+v err=%v", acc, e)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		readUntil(c, protocol.FrameRequestUpdated, 2*time.Second)
	}
	if _, e := env.hub.OpenRequest(lisa.ID, specific.ID); e == nil || e.Status != http.StatusForbidden || e.Code != protocol.CodeForbidden {
		t.Fatalf("非目标开门应 403，得到 %+v", e)
	}
	if op, e := env.hub.OpenRequest(kevin.ID, specific.ID); e != nil || op.Status != protocol.RequestOpened {
		t.Fatalf("目标开门失败: %+v err=%v", op, e)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		readUntil(c, protocol.FrameRequestUpdated, 2*time.Second)
	}

	// 3) 点名 lisa 后由 benny 取消；重复取消幂等；取消后终态拒绝接单；可立即新建。
	cancelReq, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeMember, TargetMemberID: lisa.ID})
	if e != nil {
		t.Fatalf("创建待取消求助失败: %v", e)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		readUntil(c, protocol.FrameRequestCreated, 2*time.Second)
	}
	if acc, e := env.hub.AcceptRequest(lisa.ID, cancelReq.ID); e != nil || acc.Status != protocol.RequestAccepted {
		t.Fatalf("lisa 接单失败: %+v err=%v", acc, e)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		readUntil(c, protocol.FrameRequestUpdated, 2*time.Second)
	}
	cancelled, e := env.hub.CancelRequest(benny.ID, cancelReq.ID)
	if e != nil || cancelled.Status != protocol.RequestCancelled || cancelled.CancelledAt == 0 {
		t.Fatalf("取消失败: %+v err=%v", cancelled, e)
	}
	for _, c := range []*testWS{h5Benny, h5Lisa, deskKevin} {
		readUntil(c, protocol.FrameRequestUpdated, 2*time.Second)
	}
	if again, e := env.hub.CancelRequest(benny.ID, cancelReq.ID); e != nil || again.Status != protocol.RequestCancelled {
		t.Fatalf("重复取消应幂等: %+v err=%v", again, e)
	}
	expectNoFrame(h5Benny, 100*time.Millisecond)
	if _, e := env.hub.AcceptRequest(lisa.ID, cancelReq.ID); e == nil || e.Status != http.StatusConflict || e.Code != protocol.CodeInvalidState {
		t.Fatalf("已取消求助再接单应 409 INVALID_STATE，得到 %+v", e)
	}
	if _, e := env.hub.OpenRequest(lisa.ID, cancelReq.ID); e == nil || e.Status != http.StatusConflict || e.Code != protocol.CodeInvalidState {
		t.Fatalf("已取消求助再开门应 409 INVALID_STATE，得到 %+v", e)
	}
	if _, e := env.hub.AcceptRequest(lisa.ID, 999999); e == nil || e.Status != http.StatusNotFound || e.Code != protocol.CodeRequestNotFound {
		t.Fatalf("不存在求助应 404 REQUEST_NOT_FOUND，得到 %+v", e)
	}
	if next, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeMember, TargetMemberID: kevin.ID}); e != nil || next.ID == 0 {
		t.Fatalf("终态后应允许再次创建: %+v err=%v", next, e)
	}
}

func TestCreateValidationNoOnlineAndRateLimit(t *testing.T) {
	env := newTestEnv(t, Options{RequestRateLimit: 1000})
	benny := env.ensureMember("benny")
	kevin := env.ensureMember("kevin")
	lisa := env.ensureMember("lisa")
	kevinToken := env.tokenFor(kevin)
	deskKevin, _ := env.connect(kevinToken, protocol.ClientDesktop, false, protocol.ManualAuto)
	defer deskKevin.close()

	if _, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: "bogus"}); e == nil || e.Code != protocol.CodeInvalidRequest {
		t.Fatalf("非法 scope 应 400 INVALID_REQUEST，得到 %+v", e)
	}
	tooLong := strings.Repeat("门", protocol.MaxMessageRunes+1)
	if _, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll, Message: tooLong}); e == nil || e.Code != protocol.CodeMessageTooLong {
		t.Fatalf("超长消息应 400 MESSAGE_TOO_LONG，得到 %+v", e)
	}
	if _, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeMember, TargetMemberID: benny.ID}); e == nil || e.Code != protocol.CodeInvalidTarget {
		t.Fatalf("点名自己应 400 INVALID_TARGET，得到 %+v", e)
	}
	if _, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeMember, TargetMemberID: 99999}); e == nil || e.Code != protocol.CodeMemberNotFound {
		t.Fatalf("点名不存在成员应 404 MEMBER_NOT_FOUND，得到 %+v", e)
	}

	// 点名离线成员允许创建（lisa 无桌面连接）。
	offlineReq, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeMember, TargetMemberID: lisa.ID})
	if e != nil || offlineReq.TargetMemberID != lisa.ID || offlineReq.Status != protocol.RequestPending {
		t.Fatalf("点名离线成员应允许创建: %+v err=%v", offlineReq, e)
	}
	// 活动求助存在时重复创建 → 409。
	if _, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll}); e == nil || e.Code != protocol.CodeActiveExists {
		t.Fatalf("已有活动求助应 409 ACTIVE_REQUEST_EXISTS，得到 %+v", e)
	}
	if _, e := env.hub.CancelRequest(benny.ID, offlineReq.ID); e != nil {
		t.Fatalf("清理前取消失败: %v", e)
	}

	if _, _, e := env.hub.EnsureMember("本伟"); e == nil || e.Code != protocol.CodeInvalidName {
		t.Fatalf("非法英文名应 400 INVALID_NAME，得到 %+v", e)
	}

	// 无人有桌面连接时全员广播 → 409 NO_ONLINE_MEMBERS。
	noOnlineEnv := newTestEnv(t, Options{})
	onlyH5 := noOnlineEnv.ensureMember("benny")
	if _, e := noOnlineEnv.hub.CreateRequest(onlyH5.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll}); e == nil || e.Status != http.StatusConflict || e.Code != protocol.CodeNoOnlineMembers {
		t.Fatalf("无在线桌面时广播应 409 NO_ONLINE_MEMBERS，得到 %+v", e)
	}

	// 限流环境：5 次/60 秒，第 6 次 429；窗口滑过后恢复。
	rateEnv := newTestEnv(t, Options{})
	rBenny := rateEnv.ensureMember("benny")
	rKevin := rateEnv.ensureMember("kevin")
	rateDesk, _ := rateEnv.connect(rateEnv.tokenFor(rKevin), protocol.ClientDesktop, false, protocol.ManualAuto)
	defer rateDesk.close()
	for i := 0; i < 5; i++ {
		r, e := rateEnv.hub.CreateRequest(rBenny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll})
		if e != nil {
			t.Fatalf("第 %d 次创建应成功: %+v", i+1, e)
		}
		if _, e := rateEnv.hub.CancelRequest(rBenny.ID, r.ID); e != nil {
			t.Fatalf("第 %d 次取消失败: %v", i+1, e)
		}
	}
	if _, e := rateEnv.hub.CreateRequest(rBenny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll}); e == nil || e.Status != http.StatusTooManyRequests || e.Code != protocol.CodeRateLimited {
		t.Fatalf("第 6 次创建应 429 RATE_LIMITED，得到 %+v", e)
	}
	rateEnv.clock.Advance(61 * time.Second)
	if _, e := rateEnv.hub.CreateRequest(rBenny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll}); e != nil {
		t.Fatalf("窗口滑过后应恢复创建: %v", e)
	}
}

func TestExpiryBroadcastSnapshotAndHistory(t *testing.T) {
	env := newTestEnv(t, Options{})
	benny := env.ensureMember("benny")
	kevin := env.ensureMember("kevin")
	h5Benny, _ := env.connect(env.tokenFor(benny), protocol.ClientH5, false, "")
	defer h5Benny.close()
	deskKevin, _ := env.connect(env.tokenFor(kevin), protocol.ClientDesktop, false, protocol.ManualAuto)
	defer deskKevin.close()
	readUntil(h5Benny, protocol.FramePresenceChanged, 2*time.Second)

	req, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll})
	if e != nil {
		t.Fatal(e)
	}
	readUntil(h5Benny, protocol.FrameRequestCreated, 2*time.Second)
	readUntil(deskKevin, protocol.FrameRequestCreated, 2*time.Second)

	// 到期前 1 秒仍有效。
	env.clock.Advance(119 * time.Second)
	env.hub.ExpireNow()
	snap, e := env.hub.SnapshotFor(benny.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(snap.ActiveRequests) != 1 || len(snap.RecentRequests) != 0 {
		t.Fatalf("未到期时快照分类不符: %+v", snap)
	}

	// 到达 expires_at：ExpireNow 置 expired 并广播。
	env.clock.Advance(1 * time.Second)
	env.hub.ExpireNow()
	for _, c := range []*testWS{h5Benny, deskKevin} {
		f := readUntil(c, protocol.FrameRequestUpdated, 2*time.Second)
		got := decodeRequest(t, f)
		if got.ID != req.ID || got.Status != protocol.RequestExpired || got.ExpiredAt != env.clock.Now().Unix() {
			t.Fatalf("过期事件载荷不符: %+v", got)
		}
	}
	snap, e = env.hub.SnapshotFor(benny.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(snap.ActiveRequests) != 0 || len(snap.RecentRequests) != 1 || snap.RecentRequests[0].Status != protocol.RequestExpired {
		t.Fatalf("过期后快照分类不符: %+v", snap)
	}
	// 终态后允许重新创建，且快照只包含新的活动求助。
	next, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeMember, TargetMemberID: kevin.ID})
	if e != nil {
		t.Fatalf("过期后应可重新创建: %v", e)
	}
	snap, e = env.hub.SnapshotFor(benny.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(snap.ActiveRequests) != 1 || snap.ActiveRequests[0].ID != next.ID {
		t.Fatalf("新活动求助未出现在快照: %+v", snap.ActiveRequests)
	}
	// 历史列表接口（最近记录）可用。
	if list, e := env.hub.ListRecentRequests(20); e != nil || len(list) != 1 || list[0].ID != req.ID {
		t.Fatalf("最近记录不符: %+v err=%v", list, e)
	}
}

func TestInvalidFramesAndOversize(t *testing.T) {
	env := newTestEnv(t, Options{})
	benny := env.ensureMember("benny")
	kevin := env.ensureMember("kevin")
	h5, _ := env.connect(env.tokenFor(benny), protocol.ClientH5, false, "")
	defer h5.close()
	desk, _ := env.connect(env.tokenFor(kevin), protocol.ClientDesktop, false, protocol.ManualAuto)
	defer desk.close()
	readUntil(h5, protocol.FramePresenceChanged, 2*time.Second)

	// 未知类型与非 JSON：返回 INVALID_MESSAGE 且连接保持。
	h5.write("bogus.type", map[string]string{"x": "y"})
	f, err := readTestFrame(h5, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	expectErrorCode(t, f, protocol.CodeInvalidMessage)
	h5.writeRaw([]byte("not-json"))
	f, err = readTestFrame(h5, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	expectErrorCode(t, f, protocol.CodeInvalidMessage)
	h5.write(protocol.FramePing, nil)
	if f, err := readTestFrame(h5, 2*time.Second); err != nil || f.Type != protocol.FramePong {
		t.Fatalf("非法帧后连接应保持可用: frame=%+v err=%v", f, err)
	}

	// H5 上报 client_state 被拒绝但不影响连接。
	h5.write(protocol.FrameClientState, protocol.ClientStateData{ScreenLocked: true, ManualStatus: protocol.ManualAuto})
	f, err = readTestFrame(h5, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	expectErrorCode(t, f, protocol.CodeInvalidMessage)

	// 桌面非法手动状态同样被拒绝；随后合法状态生效并广播。
	desk.write(protocol.FrameClientState, map[string]any{"screen_locked": true, "manual_status": "bogus"})
	f, err = readTestFrame(desk, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	expectErrorCode(t, f, protocol.CodeInvalidMessage)
	desk.write(protocol.FrameClientState, protocol.ClientStateData{ScreenLocked: true, ManualStatus: protocol.ManualAuto})
	f = readUntil(h5, protocol.FramePresenceChanged, 2*time.Second)
	if m := decodePresence(t, f); m.EnglishName != "kevin" || m.Presence != protocol.PresenceAway {
		t.Fatalf("合法状态应生效: %+v", m)
	}

	// 超过 16KB 的帧：服务端以 1009 关闭连接。
	big := `{"type":"ping","data":"` + strings.Repeat("a", protocol.MaxWSMessageBytes+100) + `"}`
	if err := h5.tryWriteRaw([]byte(big)); err != nil {
		// 写入失败也可能是对端已关闭；继续读关闭码判断。
		t.Logf("写入超大帧返回错误（可接受）: %v", err)
	}
	expectCloseStatus(t, h5, websocket.StatusMessageTooBig)
}

func TestBackgroundExpiryRestartCatchUpHistoryAndCleanup(t *testing.T) {
	env := newTestEnv(t, Options{})
	benny := env.ensureMember("benny")
	kevin := env.ensureMember("kevin")
	h5Benny, _ := env.connect(env.tokenFor(benny), protocol.ClientH5, false, "")
	defer h5Benny.close()
	deskKevin, _ := env.connect(env.tokenFor(kevin), protocol.ClientDesktop, false, protocol.ManualAuto)
	defer deskKevin.close()
	readUntil(h5Benny, protocol.FramePresenceChanged, 2*time.Second)

	req, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll})
	if e != nil {
		t.Fatal(e)
	}
	readUntil(h5Benny, protocol.FrameRequestCreated, 2*time.Second)
	readUntil(deskKevin, protocol.FrameRequestCreated, 2*time.Second)

	// 模拟重启后补过期：未手动调用 ExpireNow，启动后台 1 秒 ticker 自动过期并广播。
	env.clock.Advance(120 * time.Second)
	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		env.hub.Run(runCtx)
		close(runDone)
	}()
	for _, c := range []*testWS{h5Benny, deskKevin} {
		f := readUntil(c, protocol.FrameRequestUpdated, 3*time.Second)
		if got := decodeRequest(t, f); got.ID != req.ID || got.Status != protocol.RequestExpired {
			t.Fatalf("后台 ticker 过期事件不符: %+v", got)
		}
	}
	cancelRun()
	select {
	case <-runDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Run 未在取消后退出")
	}

	// 生成 25 条终态记录：快照与列表均只返回最近 20 条（最新在前）。
	for i := 0; i < 25; i++ {
		env.clock.Advance(61 * time.Second)
		r, e := env.hub.CreateRequest(benny.ID, protocol.CreateRequestInput{Scope: protocol.ScopeAll})
		if e != nil {
			t.Fatalf("第 %d 条创建失败: %v", i+1, e)
		}
		if _, e := env.hub.CancelRequest(benny.ID, r.ID); e != nil {
			t.Fatalf("第 %d 条取消失败: %v", i+1, e)
		}
	}
	snap, e := env.hub.SnapshotFor(benny.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(snap.RecentRequests) != protocol.HistoryLimit {
		t.Fatalf("快照最近记录应截断为 %d 条，得到 %d", protocol.HistoryLimit, len(snap.RecentRequests))
	}
	if len(snap.ActiveRequests) != 0 {
		t.Fatalf("不应有活动求助: %+v", snap.ActiveRequests)
	}
	for i := 1; i < len(snap.RecentRequests); i++ {
		if snap.RecentRequests[i-1].ID <= snap.RecentRequests[i].ID {
			t.Fatalf("最近记录应按最新在前排序: %+v", snap.RecentRequests)
		}
	}
	list, e := env.hub.ListRecentRequests(0) // 默认 20，最大 50
	if e != nil || len(list) != protocol.HistoryLimit {
		t.Fatalf("ListRecentRequests 默认应返回 %d 条: len=%d err=%v", protocol.HistoryLimit, len(list), e)
	}
	if list[0].ID != snap.RecentRequests[0].ID {
		t.Fatalf("列表与快照最新记录不一致: list=%d snap=%d", list[0].ID, snap.RecentRequests[0].ID)
	}

	// 超过 7 天保留期后清理全部终态记录。
	env.clock.Advance(8 * 24 * time.Hour)
	env.hub.CleanupOld()
	snap, e = env.hub.SnapshotFor(benny.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(snap.RecentRequests) != 0 || len(snap.ActiveRequests) != 0 {
		t.Fatalf("清理后快照不应有历史: recent=%d active=%d", len(snap.RecentRequests), len(snap.ActiveRequests))
	}
	if list, e := env.hub.ListRecentRequests(20); e != nil || len(list) != 0 {
		t.Fatalf("清理后列表应为空: len=%d err=%v", len(list), e)
	}
}
