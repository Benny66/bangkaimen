package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	appconfig "bangkaimeng/internal/config"
	"bangkaimeng/internal/door"
	"bangkaimeng/pkg/protocol"
	"bangkaimeng/server/internal/auth"
	srvconfig "bangkaimeng/server/internal/config"
	"bangkaimeng/server/internal/httpapi"
	"bangkaimeng/server/internal/hub"
	"bangkaimeng/server/internal/store"
	"bangkaimeng/server/internal/webui"
)

type testSound struct {
	mu    sync.Mutex
	calls int
}

func (s *testSound) Play() error {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return nil
}

func (s *testSound) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type testNotifier struct {
	mu    sync.Mutex
	items []string
}

func (n *testNotifier) Notify(title, body string) error {
	n.mu.Lock()
	n.items = append(n.items, title+"|"+body)
	n.mu.Unlock()
	return nil
}

func (n *testNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.items)
}

type testRestore struct {
	mu    sync.Mutex
	calls int
}

func (r *testRestore) restore() {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
}

func (r *testRestore) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type testEmitter struct {
	mu    sync.Mutex
	last  door.State
	count int
}

func (e *testEmitter) emit(name string, data any) {
	if name != door.EventState {
		return
	}
	state, ok := data.(door.State)
	if !ok {
		return
	}
	e.mu.Lock()
	e.last = state
	e.count++
	e.mu.Unlock()
}

type testUnlockedDetector struct{}

func (testUnlockedDetector) Locked() (bool, error) { return false, nil }

// TestDesktopControllerAgainstRealServer 用真实服务端（HTTP + Hub + SQLite + 内嵌 H5）
// 与桌面控制器联调：登录建连、H5 点名/全员求助提醒、接单/已开门、勿扰与取消。
// 不依赖 Wails 窗口与系统音频/通知，提醒副作用使用测试替身观察。
func TestDesktopControllerAgainstRealServer(t *testing.T) {
	const password = "e2e-shared-password"
	tmp := t.TempDir()

	configPath := filepath.Join(tmp, "config.yaml")
	configYAML := "server:\n  db_path: " + strconv.Quote(filepath.Join(tmp, "bang.db")) + "\n" +
		"auth:\n  shared_password: " + strconv.Quote(password) + "\n" +
		"door:\n  request_ttl: \"60s\"\n" +
		"avatar:\n  dir: " + strconv.Quote(filepath.Join(tmp, "avatars")) + "\n"
	if err := os.WriteFile(configPath, []byte(configYAML), 0o600); err != nil {
		t.Fatalf("写服务端测试配置失败: %v", err)
	}
	srvCfg, err := srvconfig.Load(configPath)
	if err != nil {
		t.Fatalf("加载服务端测试配置失败: %v", err)
	}

	st, err := store.Open(srvCfg.DBPath)
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	authMgr, err := auth.New(srvCfg.SharedPassword, srvCfg.SessionTTL)
	if err != nil {
		t.Fatalf("初始化鉴权失败: %v", err)
	}
	doorHub, err := hub.New(st, authMgr, hub.Options{
		RequestTTL:    srvCfg.RequestTTL,
		AvatarBaseURL: srvCfg.AvatarBaseURL,
		AvatarExt:     srvCfg.AvatarExt,
	})
	if err != nil {
		t.Fatalf("初始化 Hub 失败: %v", err)
	}
	api, err := httpapi.New(httpapi.Deps{
		Config: srvCfg,
		Auth:   authMgr,
		Hub:    doorHub,
		Web:    webui.Dist(),
	})
	if err != nil {
		t.Fatalf("初始化 HTTP 服务失败: %v", err)
	}
	ts := httptest.NewServer(api.Handler())
	t.Cleanup(ts.Close)

	hubCtx, cancelHub := context.WithCancel(context.Background())
	hubDone := make(chan struct{})
	go func() {
		doorHub.Run(hubCtx)
		close(hubDone)
	}()
	t.Cleanup(func() {
		cancelHub()
		doorHub.CloseAll(websocket.StatusGoingAway, "测试结束")
		select {
		case <-hubDone:
		case <-time.After(2 * time.Second):
			t.Log("等待 Hub 退出超时")
		}
	})

	// 桌面客户端配置目录指向临时 HOME，避免读写真实用户配置。
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	appCfg, err := appconfig.Load("bangkaimen-e2e-test")
	if err != nil {
		t.Fatalf("加载桌面配置失败: %v", err)
	}

	sound := &testSound{}
	notifier := &testNotifier{}
	restore := &testRestore{}
	emitter := &testEmitter{}
	ctrl := door.NewController(appCfg, door.Deps{
		Emit:         emitter.emit,
		Notify:       notifier,
		Restore:      restore.restore,
		Sound:        sound,
		LockDetector: testUnlockedDetector{},
	})
	ctrl.Start()
	t.Cleanup(ctrl.Close)

	// 桌面客户端登录并自动建立 WebSocket。
	if err := ctrl.Login(ts.URL, "benny", password); err != nil {
		t.Fatalf("桌面控制器登录失败: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		state := ctrl.GetState()
		return state.LoggedIn && state.Connection == door.ConnectionConnected &&
			state.Me != nil && len(state.Members) >= 1
	}, "桌面客户端连接并收到快照")
	me := ctrl.GetState().Me
	if me == nil || me.EnglishName != "benny" {
		t.Fatalf("快照中本人信息异常: %+v", me)
	}

	// H5 侧：另一位成员 kevin 用真实 REST 登录。
	kevinLogin := postJSON[protocol.LoginResponse](t, ts.URL+"/api/auth/login", "", protocol.LoginRequest{
		EnglishName: "kevin",
		Password:    password,
	})
	if kevinLogin.Token == "" || kevinLogin.Member.ID == 0 {
		t.Fatalf("kevin 登录响应异常: %+v", kevinLogin)
	}

	// 点名求助：手机 H5 点名 benny。
	created := postJSON[protocol.Request](t, ts.URL+"/api/requests", kevinLogin.Token, protocol.CreateRequestInput{
		Scope:          protocol.ScopeMember,
		TargetMemberID: me.ID,
		Message:        "真实服务联调点名",
	})
	waitUntil(t, 3*time.Second, func() bool {
		state := ctrl.GetState()
		alert, ok := findAlert(state.Alerts, created.ID)
		return ok && alert.Ringing && state.Ringing &&
			notifier.count() == 1 && sound.count() >= 1 && restore.count() == 1
	}, "桌面客户端收到点名提醒、通知、恢复窗口与响铃")

	// 接单后进入 accepted，仍然响铃；已开门后清除提醒与响铃。
	if err := ctrl.AcceptRequest(created.ID); err != nil {
		t.Fatalf("桌面端接单失败: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		alert, ok := findAlert(ctrl.GetState().Alerts, created.ID)
		return ok && alert.Status == protocol.RequestAccepted && alert.AcceptedByMe && alert.CanOpen && !alert.CanAccept
	}, "桌面端接单状态更新")
	if err := ctrl.OpenRequest(created.ID); err != nil {
		t.Fatalf("桌面端已开门失败: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		state := ctrl.GetState()
		_, stillAlert := findAlert(state.Alerts, created.ID)
		if stillAlert || state.Ringing {
			return false
		}
		for _, r := range state.RecentRequests {
			if r.ID == created.ID && r.Status == protocol.RequestOpened {
				return true
			}
		}
		return false
	}, "桌面端已开门后清除横幅与响铃并写入最近记录")

	// 勿扰期间不响铃、不通知、不恢复窗口，只更新横幅数据。
	if err := ctrl.SetManualStatus(string(protocol.ManualDND)); err != nil {
		t.Fatalf("切换勿扰失败: %v", err)
	}
	notBefore := notifier.count()
	soundBefore := sound.count()
	restoreBefore := restore.count()
	dndReq := postJSON[protocol.Request](t, ts.URL+"/api/requests", kevinLogin.Token, protocol.CreateRequestInput{
		Scope:   protocol.ScopeAll,
		Message: "勿扰期间的全员求助",
	})
	waitUntil(t, 3*time.Second, func() bool {
		state := ctrl.GetState()
		_, ok := findAlert(state.Alerts, dndReq.ID)
		return ok && !state.Ringing
	}, "勿扰期间横幅更新")
	if notifier.count() != notBefore || sound.count() != soundBefore || restore.count() != restoreBefore {
		t.Fatalf("勿扰期间不应触发通知/响铃/置前，实际 notify=%d sound=%d restore=%d",
			notifier.count()-notBefore, sound.count()-soundBefore, restore.count()-restoreBefore)
	}

	// 退出勿扰后重新激活提醒；随后 H5 发起人取消，桌面端清除横幅并停止响铃。
	if err := ctrl.SetManualStatus(string(protocol.ManualAuto)); err != nil {
		t.Fatalf("恢复自动状态失败: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		state := ctrl.GetState()
		alert, ok := findAlert(state.Alerts, dndReq.ID)
		return ok && alert.Ringing && state.Ringing
	}, "退出勿扰后激活提醒")
	postJSON[protocol.Request](t, ts.URL+"/api/requests/"+strconv.FormatUint(uint64(dndReq.ID), 10)+"/cancel", kevinLogin.Token, nil)
	waitUntil(t, 2*time.Second, func() bool {
		state := ctrl.GetState()
		_, ok := findAlert(state.Alerts, dndReq.ID)
		return !ok && !state.Ringing
	}, "取消求助后清除横幅并停止响铃")

	// 模拟重启：关闭控制器后从同一配置目录新建控制器，Start 应凭保存的令牌自动连上服务端。
	ctrl.Close()
	restartedCfg, err := appconfig.Load("bangkaimen-e2e-test")
	if err != nil {
		t.Fatalf("重新加载桌面配置失败: %v", err)
	}
	if restartedCfg.DoorToken == "" || restartedCfg.DoorEnglishName != "benny" {
		t.Fatalf("重启后配置缺少令牌或英文名: token=%q name=%q", restartedCfg.DoorToken, restartedCfg.DoorEnglishName)
	}
	restartedEmitter := &testEmitter{}
	restarted := door.NewController(restartedCfg, door.Deps{
		Emit:         restartedEmitter.emit,
		Notify:       &testNotifier{},
		Restore:      (&testRestore{}).restore,
		Sound:        &testSound{},
		LockDetector: testUnlockedDetector{},
	})
	restarted.Start()
	t.Cleanup(restarted.Close)
	waitUntil(t, 3*time.Second, func() bool {
		state := restarted.GetState()
		return state.LoggedIn && state.Connection == door.ConnectionConnected && state.Me != nil
	}, "重启后自动连接并收到快照")

	// 手动暂离持久化并上报服务端；退出登录清理本机状态。
	if err := restarted.SetManualStatus(string(protocol.ManualAway)); err != nil {
		t.Fatalf("切换暂离失败: %v", err)
	}
	if got := restarted.GetState().ManualStatus; got != protocol.ManualAway {
		t.Fatalf("手动状态应为 away，实际 %q", got)
	}
	if err := restarted.Logout(); err != nil {
		t.Fatalf("退出登录失败: %v", err)
	}
	if got := restarted.GetState(); got.LoggedIn || got.Connection == door.ConnectionConnected || got.Me != nil {
		t.Fatalf("退出登录后状态未清理: %+v", got)
	}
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

func findAlert(alerts []door.Alert, id uint) (door.Alert, bool) {
	for _, alert := range alerts {
		if alert.RequestID == id {
			return alert, true
		}
	}
	return door.Alert{}, false
}

// postJSON 向真实测试服务端发送 JSON 请求并解析响应，失败时终止测试。
func postJSON[T any](t *testing.T, url, token string, body any) T {
	t.Helper()
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("序列化请求体失败: %v", err)
		}
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 %s 失败: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("请求 %s 返回 %d", url, resp.StatusCode)
	}
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	return out
}
