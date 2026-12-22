package door

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bangkaimeng/internal/appinfo"
	"bangkaimeng/pkg/protocol"
)

type readResult struct {
	msgType websocket.MessageType
	data    []byte
	err     error
}

func readFrameTimeout(conn *websocket.Conn, timeout time.Duration) (protocol.Frame, error) {
	ch := make(chan readResult, 1)
	go func() {
		typ, data, err := conn.Read(context.Background())
		ch <- readResult{msgType: typ, data: data, err: err}
	}()
	select {
	case res := <-ch:
		if res.err != nil {
			return protocol.Frame{}, res.err
		}
		frame, err := protocol.ParseFrame(res.data)
		return frame, err
	case <-time.After(timeout):
		_ = conn.Close(websocket.StatusNormalClosure, "test timeout")
		return protocol.Frame{}, errors.New("read timeout")
	}
}

func writeServerFrame(conn *websocket.Conn, frameType string, data any) error {
	raw, err := protocol.MarshalFrame(frameType, data)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, raw)
}

func waitFor[T any](t *testing.T, ch <-chan T, timeout time.Duration, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(timeout):
		t.Fatalf("等待 %s 超时", what)
		var zero T
		return zero
	}
}

func TestWebsocketURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"http://127.0.0.1:8080", "ws://127.0.0.1:8080/ws", false},
		{"https://door.example.com/", "wss://door.example.com/ws", false},
		{"https://door.example.com/base/", "wss://door.example.com/base/ws", false},
		{"ftp://example.com", "", true},
		{"http://", "", true},
		{"", "", true},
	}
	for _, tc := range cases {
		got, err := websocketURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("websocketURL(%q) 期望报错，实际得到 %q", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("websocketURL(%q) = (%q,%v)，期望 %q", tc.in, got, err, tc.want)
		}
	}
}

func TestBackoffDelay(t *testing.T) {
	min := 100 * time.Millisecond
	max := 500 * time.Millisecond
	for attempt := 0; attempt < 10; attempt++ {
		for _, j := range []float64{0, 0.5, 0.999999} {
			d := backoffDelay(attempt, min, max, j)
			if d < min*3/4 || d > max {
				t.Errorf("backoffDelay(%d, jitter=%v) = %v，超出 [%v, %v]", attempt, j, d, min*3/4, max)
			}
		}
	}
	base := backoffDelay(0, min, max, 0.5)
	if base != min {
		t.Errorf("attempt 0 jitter 0.5 应为 %v，实际 %v", min, base)
	}
	upper := backoffDelay(3, min, max, 0.999999)
	if upper != max {
		t.Errorf("attempt 3 应封顶 %v，实际 %v", max, upper)
	}
	lower := backoffDelay(0, min, max, 0)
	if lower != 75*time.Millisecond {
		t.Errorf("attempt 0 jitter 0 应为 75ms，实际 %v", lower)
	}
}

func newTestWSOptions() wsOptions {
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

func TestWSClientHandshakeEventsAndPing(t *testing.T) {
	authCh := make(chan protocol.AuthData, 1)
	stateCh := make(chan protocol.ClientStateData, 4)
	pingCh := make(chan struct{}, 4)
	serverDone := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(serverDone)
		if r.URL.Path != "/ws" {
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		frame, err := readFrameTimeout(conn, 2*time.Second)
		if err != nil || frame.Type != protocol.FrameAuth {
			return
		}
		var auth protocol.AuthData
		if err := frame.DecodeData(&auth); err != nil {
			return
		}
		authCh <- auth

		_ = writeServerFrame(conn, protocol.FrameSnapshot, protocol.Snapshot{
			Me: protocol.Member{ID: 2, EnglishName: "benny"},
			Members: []protocol.Member{
				{ID: 1, EnglishName: "kevin", Presence: protocol.PresenceAtDesk},
				{ID: 2, EnglishName: "benny", Presence: protocol.PresenceAtDesk},
			},
			ServerTime:        1700000000,
			RequestTTLSeconds: 120,
		})
		_ = writeServerFrame(conn, protocol.FramePresenceChanged, protocol.Member{
			ID: 1, EnglishName: "kevin", Presence: protocol.PresenceAway,
		})
		_ = writeServerFrame(conn, protocol.FrameRequestCreated, protocol.Request{
			ID: 9, RequesterID: 1, RequesterName: "kevin", Scope: protocol.ScopeAll,
			Message: "我在门外", Status: protocol.RequestPending, CreatedAt: 1700000000, ExpiresAt: 1700000120,
		})
		_ = writeServerFrame(conn, protocol.FrameRequestUpdated, protocol.Request{
			ID: 9, RequesterID: 1, RequesterName: "kevin", Scope: protocol.ScopeAll,
			Message: "我在门外", Status: protocol.RequestAccepted, AcceptedBy: 2, AcceptedByName: "benny",
			CreatedAt: 1700000000, ExpiresAt: 1700000120,
		})
		_ = writeServerFrame(conn, protocol.FrameError, protocol.ErrorBody{
			Code: protocol.CodeInvalidMessage, Message: "消息格式不正确",
		})

		deadline := time.After(1500 * time.Millisecond)
		for {
			select {
			case <-deadline:
				return
			default:
			}
			frame, err := readFrameTimeout(conn, 1500*time.Millisecond)
			if err != nil {
				return
			}
			switch frame.Type {
			case protocol.FrameClientState:
				var state protocol.ClientStateData
				if frame.DecodeData(&state) == nil {
					stateCh <- state
				}
			case protocol.FramePing:
				pingCh <- struct{}{}
				_ = writeServerFrame(conn, protocol.FramePong, nil)
			}
		}
	}))
	defer srv.Close()

	snapCh := make(chan protocol.Snapshot, 2)
	presenceCh := make(chan protocol.Member, 2)
	createdCh := make(chan protocol.Request, 2)
	updatedCh := make(chan protocol.Request, 2)
	errCh := make(chan protocol.ErrorBody, 2)
	statusCh := make(chan ConnectionState, 10)

	ws := newWSClient(srv.URL, "token-123", false, protocol.ManualAuto, newTestWSOptions(), wsCallbacks{
		OnStatus:          func(state ConnectionState, _ string) { statusCh <- state },
		OnSnapshot:        func(snap protocol.Snapshot) { snapCh <- snap },
		OnPresenceChanged: func(member protocol.Member) { presenceCh <- member },
		OnRequestCreated:  func(req protocol.Request) { createdCh <- req },
		OnRequestUpdated:  func(req protocol.Request) { updatedCh <- req },
		OnError:           func(code, message string) { errCh <- protocol.ErrorBody{Code: code, Message: message} },
	})
	ws.start()
	defer func() {
		ws.stop()
		ws.waitStopped(time.Second)
	}()

	auth := waitFor(t, authCh, time.Second, "auth 帧")
	if auth.Token != "token-123" || auth.Client != protocol.ClientDesktop || auth.ScreenLocked || auth.ManualStatus != protocol.ManualAuto {
		t.Fatalf("auth 载荷不符合预期: %+v", auth)
	}
	snap := waitFor(t, snapCh, time.Second, "snapshot")
	if snap.Me.ID != 2 || len(snap.Members) != 2 {
		t.Errorf("snapshot 不匹配: %+v", snap)
	}
	if member := waitFor(t, presenceCh, time.Second, "presence.changed"); member.ID != 1 || member.Presence != protocol.PresenceAway {
		t.Errorf("presence.changed 不匹配: %+v", member)
	}
	if req := waitFor(t, createdCh, time.Second, "request.created"); req.ID != 9 || req.Status != protocol.RequestPending {
		t.Errorf("request.created 不匹配: %+v", req)
	}
	if req := waitFor(t, updatedCh, time.Second, "request.updated"); req.ID != 9 || req.Status != protocol.RequestAccepted {
		t.Errorf("request.updated 不匹配: %+v", req)
	}
	if errBody := waitFor(t, errCh, time.Second, "error 帧"); errBody.Code != protocol.CodeInvalidMessage {
		t.Errorf("error 帧不匹配: %+v", errBody)
	}

	// snapshot 后自动上报一次当前状态，随后手动上报 dnd 也应送达。
	firstState := waitFor(t, stateCh, time.Second, "初始 client_state")
	if firstState.ScreenLocked || firstState.ManualStatus != protocol.ManualAuto {
		t.Errorf("初始 client_state 不匹配: %+v", firstState)
	}
	if !ws.sendClientState(true, protocol.ManualDND) {
		t.Error("sendClientState 应返回 true（当前已连接）")
	}
	secondState := waitFor(t, stateCh, time.Second, "手动 client_state")
	if !secondState.ScreenLocked || secondState.ManualStatus != protocol.ManualDND {
		t.Errorf("手动 client_state 不匹配: %+v", secondState)
	}
	waitFor(t, pingCh, time.Second, "ping 帧")
	waitFor(t, statusCh, time.Second, "connected 状态")
}

func TestWSClientReconnectThenUnauthorized(t *testing.T) {
	var attempts atomic.Int32
	authCh := make(chan protocol.AuthData, 4)
	unauthCh := make(chan string, 2)
	statusCh := make(chan ConnectionState, 20)
	snapCh := make(chan protocol.Snapshot, 4)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		frame, err := readFrameTimeout(conn, 2*time.Second)
		if err != nil {
			return
		}
		var auth protocol.AuthData
		if frame.DecodeData(&auth) == nil {
			authCh <- auth
		}
		switch n {
		case 1:
			_ = writeServerFrame(conn, protocol.FrameSnapshot, protocol.Snapshot{
				Me: protocol.Member{ID: 2, EnglishName: "benny"}, ServerTime: 1,
			})
			time.Sleep(20 * time.Millisecond)
			_ = conn.Close(websocket.StatusGoingAway, "server restart")
		case 2:
			_ = writeServerFrame(conn, protocol.FrameError, protocol.ErrorBody{
				Code: protocol.CodeUnauthorized, Message: "登录已过期，请重新登录",
			})
			_ = conn.Close(websocket.StatusCode(protocol.WSCloseAuthFailed), "unauthorized")
		}
	}))
	defer srv.Close()

	ws := newWSClient(srv.URL, "expired-token", false, protocol.ManualAuto, newTestWSOptions(), wsCallbacks{
		OnStatus:          func(state ConnectionState, _ string) { statusCh <- state },
		OnSnapshot:        func(snap protocol.Snapshot) { snapCh <- snap },
		OnUnauthorized:    func(_, message string) { unauthCh <- message },
		OnReplaced:        func(string) {},
		OnError:           func(string, string) {},
		OnPresenceChanged: func(protocol.Member) {},
		OnRequestCreated:  func(protocol.Request) {},
		OnRequestUpdated:  func(protocol.Request) {},
	})
	ws.start()
	defer func() {
		ws.stop()
		ws.waitStopped(time.Second)
	}()

	waitFor(t, authCh, time.Second, "第一次 auth")
	waitFor(t, snapCh, time.Second, "第一次 snapshot")
	waitFor(t, authCh, time.Second, "重连 auth")
	msg := waitFor(t, unauthCh, time.Second, "unauthorized 回调")
	if msg != "登录已过期，请重新登录" {
		t.Errorf("unauthorized 消息 = %q", msg)
	}
	time.Sleep(120 * time.Millisecond)
	if got := attempts.Load(); got != 2 {
		t.Errorf("鉴权失败后不应继续重连，连接次数 = %d，期望 2", got)
	}
	// 状态序列应包含 connected 与 forced reconnect。
	sawConnected := false
	for len(statusCh) > 0 {
		if <-statusCh == ConnectionConnected {
			sawConnected = true
		}
	}
	if !sawConnected {
		t.Error("状态回调缺少 connected")
	}
}

func TestWSClientReplacedByAnotherDevice(t *testing.T) {
	var attempts atomic.Int32
	replacedCh := make(chan string, 2)
	statusCh := make(chan ConnectionState, 20)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		frame, err := readFrameTimeout(conn, 2*time.Second)
		if err != nil || frame.Type != protocol.FrameAuth {
			return
		}
		_ = writeServerFrame(conn, protocol.FrameError, protocol.ErrorBody{
			Code: protocol.CodeReplaced, Message: "已在其他设备登录",
		})
		_ = conn.Close(websocket.StatusCode(protocol.WSCloseReplaced), "replaced")
	}))
	defer srv.Close()

	ws := newWSClient(srv.URL, "token", false, protocol.ManualAuto, newTestWSOptions(), wsCallbacks{
		OnStatus:       func(state ConnectionState, _ string) { statusCh <- state },
		OnReplaced:     func(message string) { replacedCh <- message },
		OnSnapshot:     func(protocol.Snapshot) {},
		OnUnauthorized: func(string, string) {},
	})
	ws.start()
	defer func() {
		ws.stop()
		ws.waitStopped(time.Second)
	}()

	if msg := waitFor(t, replacedCh, time.Second, "replaced 回调"); msg != "已在其他设备登录" {
		t.Errorf("replaced 消息 = %q", msg)
	}
	time.Sleep(120 * time.Millisecond)
	if got := attempts.Load(); got != 1 {
		t.Errorf("4002 后禁止自动重连，连接次数 = %d，期望 1", got)
	}
}

func TestWSClientReconnectsAndUsesLatestStateInAuth(t *testing.T) {
	var attempts atomic.Int32
	authCh := make(chan protocol.AuthData, 4)
	statusCh := make(chan ConnectionState, 20)
	releaseFirst := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		frame, err := readFrameTimeout(conn, 2*time.Second)
		if err != nil {
			return
		}
		var auth protocol.AuthData
		if frame.DecodeData(&auth) == nil {
			authCh <- auth
		}
		_ = writeServerFrame(conn, protocol.FrameSnapshot, protocol.Snapshot{
			Me: protocol.Member{ID: 2, EnglishName: "benny"}, ServerTime: int64(n),
		})
		if n == 1 {
			select {
			case <-releaseFirst:
			case <-time.After(2 * time.Second):
			}
			_ = conn.Close(websocket.StatusGoingAway, "drop")
		} else {
			time.Sleep(300 * time.Millisecond)
		}
	}))
	defer srv.Close()

	ws := newWSClient(srv.URL, "token", false, protocol.ManualAuto, newTestWSOptions(), wsCallbacks{
		OnStatus: func(state ConnectionState, _ string) { statusCh <- state },
	})
	ws.start()
	defer func() {
		ws.stop()
		ws.waitStopped(time.Second)
	}()

	first := waitFor(t, authCh, time.Second, "首次 auth")
	if first.ScreenLocked || first.ManualStatus != protocol.ManualAuto {
		t.Errorf("首次 auth 状态不符: %+v", first)
	}
	// 在首条连接断开前更新状态：既可能走 client_state 帧，也会缓存到下一次鉴权。
	ws.sendClientState(true, protocol.ManualDND)
	close(releaseFirst)
	second := waitFor(t, authCh, time.Second, "重连 auth")
	if !second.ScreenLocked || second.ManualStatus != protocol.ManualDND {
		t.Errorf("重连 auth 应携带最新状态，实际: %+v", second)
	}

	var mu sync.Mutex
	seen := map[ConnectionState]bool{}
	for len(statusCh) > 0 {
		mu.Lock()
		seen[<-statusCh] = true
		mu.Unlock()
	}
	if !seen[ConnectionConnected] {
		t.Error("缺少 connected 状态")
	}
	if attempts.Load() < 2 {
		t.Errorf("断线后应重连，attempts=%d", attempts.Load())
	}
}

// 未注入构建期默认地址时，空服务器地址必须明确报错，禁止回退到任何写死域名。
func TestNormalizeAndValidateServerURLRejectsEmpty(t *testing.T) {
	if _, err := normalizeAndValidateServerURL(""); err == nil {
		t.Fatal("空服务器地址应返回错误")
	}
	if _, err := normalizeAndValidateServerURL("   "); err == nil {
		t.Fatal("空白服务器地址应返回错误")
	}
	if got := normalizeServerURL("  "); got != "" {
		t.Fatalf("空白地址规整后应保持为空，实际 %q", got)
	}
}

// 构建期注入了默认服务器地址时，空地址应回退到注入值，用户无需手填。
func TestNormalizeServerURLUsesInjectedDefault(t *testing.T) {
	old := appinfo.InjectedDoorServerURL
	appinfo.InjectedDoorServerURL = "https://door.example.com/"
	t.Cleanup(func() { appinfo.InjectedDoorServerURL = old })
	if got := normalizeServerURL("  "); got != "https://door.example.com" {
		t.Fatalf("normalizeServerURL(空白) = %q，期望回退注入值", got)
	}
	got, err := normalizeAndValidateServerURL(" ")
	if err != nil || got != "https://door.example.com" {
		t.Fatalf("normalizeAndValidateServerURL(空白) = %q, err=%v，期望回退注入值", got, err)
	}
	if keep := normalizeServerURL("https://custom.example.com/"); keep != "https://custom.example.com" {
		t.Fatalf("显式地址不应被注入值覆盖，实际 %q", keep)
	}
}
