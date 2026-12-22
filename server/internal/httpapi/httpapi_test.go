package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
	"unicode"

	"github.com/coder/websocket"

	"bangkaimeng/pkg/protocol"
	"bangkaimeng/server/internal/auth"
	"bangkaimeng/server/internal/config"
	"bangkaimeng/server/internal/httpapi"
	"bangkaimeng/server/internal/hub"
	"bangkaimeng/server/internal/store"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type testEnv struct {
	t     *testing.T
	cfg   config.Config
	clock *fakeClock
	store *store.Store
	auth  *auth.Manager
	hub   *hub.Hub
	srv   *httptest.Server
}

func newTestEnv(t *testing.T, mutators ...func(*config.Config)) *testEnv {
	t.Helper()
	clock := &fakeClock{now: time.Unix(1_700_000_000, 0)}
	cfg := config.Config{
		Addr:           ":0",
		DBPath:         filepath.Join(t.TempDir(), "bang.db"),
		SharedPassword: "test-shared-pass",
		SessionTTL:     2 * time.Hour,
		RequestTTL:     120 * time.Second,
		AvatarBaseURL:  protocol.DefaultAvatarBase,
		AvatarDir:      t.TempDir(),
		AvatarExt:      protocol.DefaultAvatarExt,
	}
	for _, mutate := range mutators {
		mutate(&cfg)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	am, err := auth.New(cfg.SharedPassword, cfg.SessionTTL, auth.WithClock(clock.Now))
	if err != nil {
		t.Fatalf("创建 auth 失败: %v", err)
	}
	h, err := hub.New(st, am, hub.Options{
		RequestTTL:    cfg.RequestTTL,
		AvatarBaseURL: cfg.AvatarBaseURL,
		AvatarExt:     cfg.AvatarExt,
		Now:           clock.Now,
	})
	if err != nil {
		t.Fatalf("创建 Hub 失败: %v", err)
	}
	web := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<!doctype html><html><body>h5-index</body></html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('h5-app')")},
	}
	api, err := httpapi.New(httpapi.Deps{
		Config: cfg,
		Auth:   am,
		Hub:    h,
		Web:    web,
		Now:    clock.Now,
	})
	if err != nil {
		t.Fatalf("创建 httpapi 失败: %v", err)
	}
	srv := httptest.NewServer(api.Handler())
	env := &testEnv{t: t, cfg: cfg, clock: clock, store: st, auth: am, hub: h, srv: srv}
	t.Cleanup(func() {
		srv.Close()
		h.CloseAll(websocket.StatusGoingAway, "test done")
		_ = st.Close()
	})
	return env
}

func (e *testEnv) send(req *http.Request) (*http.Response, []byte) {
	e.t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("读取响应失败: %v", err)
	}
	return resp, raw
}

func (e *testEnv) do(method, path, token string, body any, headers map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	var rdr io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rdr = bytes.NewReader(b)
	case string:
		rdr = strings.NewReader(b)
	case io.Reader:
		rdr = b
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatalf("序列化请求体失败: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rdr)
	if err != nil {
		e.t.Fatalf("构造请求失败: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Add(k, v)
	}
	return e.send(req)
}

func (e *testEnv) loginOK(name, password string) protocol.LoginResponse {
	e.t.Helper()
	resp, raw := e.do("POST", "/api/auth/login", "", protocol.LoginRequest{EnglishName: name, Password: password}, nil)
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("登录 %q 失败: status=%d body=%s", name, resp.StatusCode, raw)
	}
	var out protocol.LoginResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		e.t.Fatalf("解析登录响应失败: %v raw=%s", err, raw)
	}
	if out.Token == "" || out.Member.ID == 0 || out.Member.EnglishName == "" {
		e.t.Fatalf("登录响应不完整: %+v", out)
	}
	return out
}

func decodeErrorBody(t *testing.T, raw []byte) protocol.ErrorBody {
	t.Helper()
	var env protocol.ErrorResponse
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("错误响应不是合法 JSON 信封: %v raw=%s", err, raw)
	}
	if env.Error.Code == "" || strings.TrimSpace(env.Error.Message) == "" {
		t.Fatalf("错误信封缺少 code/message: %s", raw)
	}
	hasHan := false
	for _, r := range env.Error.Message {
		if unicode.Is(unicode.Han, r) {
			hasHan = true
			break
		}
	}
	if !hasHan {
		t.Fatalf("错误提示应为中文: %q", env.Error.Message)
	}
	return env.Error
}

func expectAPIError(t *testing.T, resp *http.Response, raw []byte, wantStatus int, wantCode string) protocol.ErrorBody {
	t.Helper()
	if resp.StatusCode != wantStatus {
		t.Fatalf("HTTP 状态 = %d，期望 %d；body=%s", resp.StatusCode, wantStatus, raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("错误响应 Content-Type = %q，期望 application/json", ct)
	}
	body := decodeErrorBody(t, raw)
	if body.Code != wantCode {
		t.Fatalf("错误码 = %q，期望 %q；message=%q", body.Code, wantCode, body.Message)
	}
	return body
}

type wsEvent struct {
	frame protocol.Frame
	err   error
}

type testWSClient struct {
	t      *testing.T
	conn   *websocket.Conn
	cancel context.CancelFunc
	events chan wsEvent
}

func (e *testEnv) connectWS(token, role string, locked bool, manual protocol.ManualStatus) (*testWSClient, protocol.Snapshot) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	wsURL := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		cancel()
		e.t.Fatalf("WS 连接失败: %v", err)
	}
	c := &testWSClient{t: e.t, conn: conn, cancel: cancel, events: make(chan wsEvent, 64)}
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
				push(wsEvent{err: err})
				return
			}
			if typ != websocket.MessageText {
				push(wsEvent{err: fmt.Errorf("非文本帧")})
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
	e.t.Cleanup(func() {
		_ = conn.Close(websocket.StatusNormalClosure, "bye")
		cancel()
	})
	raw, err := protocol.MarshalFrame(protocol.FrameAuth, protocol.AuthData{
		Token: token, Client: role, ScreenLocked: locked, ManualStatus: manual,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	writeCtx, writeCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer writeCancel()
	if err := conn.Write(writeCtx, websocket.MessageText, raw); err != nil {
		e.t.Fatalf("WS 发送 auth 失败: %v", err)
	}
	frame := c.nextFrame(2 * time.Second)
	if frame.Type != protocol.FrameSnapshot {
		e.t.Fatalf("鉴权后首帧应为 snapshot，得到 %s", frame.Type)
	}
	var snap protocol.Snapshot
	if err := frame.DecodeData(&snap); err != nil {
		e.t.Fatalf("解析快照失败: %v", err)
	}
	return c, snap
}

func (c *testWSClient) nextFrame(timeout time.Duration) protocol.Frame {
	c.t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ev := <-c.events:
		if ev.err != nil {
			c.t.Fatalf("等待 WS 帧失败: %v", ev.err)
		}
		return ev.frame
	case <-timer.C:
		c.t.Fatalf("等待 WS 帧超时（%s）", timeout)
		return protocol.Frame{}
	}
}

// ---- 静态资源与健康检查 ----

func TestHealthStaticAndSPAFallback(t *testing.T) {
	env := newTestEnv(t)

	resp, raw := env.do("GET", "/healthz", "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz 状态 = %d，期望 200", resp.StatusCode)
	}
	var health map[string]any
	if err := json.Unmarshal(raw, &health); err != nil || len(health) != 1 || health["ok"] != true {
		t.Fatalf("/healthz 响应不符: raw=%s err=%v", raw, err)
	}
	if strings.Contains(string(raw), "member") || strings.Contains(string(raw), "request") {
		t.Fatalf("/healthz 不应返回业务信息: %s", raw)
	}
	resp, raw = env.do("POST", "/healthz", "", nil, nil)
	expectAPIError(t, resp, raw, http.StatusMethodNotAllowed, protocol.CodeInvalidRequest)

	for _, path := range []string{"/", "/history", "/assets/missing.js"} {
		resp, raw = env.do("GET", path, "", nil, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "h5-index") {
			t.Fatalf("GET %s 应回退 index.html: status=%d body=%s", path, resp.StatusCode, raw)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("GET %s Content-Type = %q，期望 text/html", path, ct)
		}
	}
	resp, raw = env.do("GET", "/assets/app.js", "", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "h5-app") {
		t.Fatalf("静态文件未正确返回: status=%d body=%s", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("JS 静态文件 Content-Type = %q", ct)
	}
	resp, raw = env.do("POST", "/history", "", nil, nil)
	expectAPIError(t, resp, raw, http.StatusMethodNotAllowed, protocol.CodeInvalidRequest)

	for _, path := range []string{"/api", "/api/unknown"} {
		resp, raw = env.do("GET", path, "", nil, nil)
		expectAPIError(t, resp, raw, http.StatusNotFound, protocol.CodeInvalidRequest)
	}
	resp, raw = env.do("POST", "/api/snapshot", "", nil, nil)
	expectAPIError(t, resp, raw, http.StatusMethodNotAllowed, protocol.CodeInvalidRequest)
}

// ---- 登录、令牌与鉴权 ----

func TestLoginAndTokenAuth(t *testing.T) {
	env := newTestEnv(t)

	resp, raw := env.do("POST", "/api/auth/login", "", protocol.LoginRequest{EnglishName: " Benny ", Password: "test-shared-pass"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("首次登录状态 = %d body=%s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "test-shared-pass") {
		t.Fatalf("登录响应不应回显口令: %s", raw)
	}
	var first protocol.LoginResponse
	if err := json.Unmarshal(raw, &first); err != nil {
		t.Fatal(err)
	}
	if first.Token == "" || first.ExpiresAt != env.clock.Now().Unix()+int64(env.cfg.SessionTTL/time.Second) {
		t.Fatalf("令牌或过期时间不符: %+v", first)
	}
	if first.Member.EnglishName != "benny" || first.Member.AvatarURL != "/avatars/benny.png" || first.Member.Presence != protocol.PresenceOffline {
		t.Fatalf("登录返回成员不符: %+v", first.Member)
	}

	// 已存在成员再次登录复用原记录。
	second := env.loginOK(" benny ", "test-shared-pass")
	if second.Member.ID != first.Member.ID {
		t.Fatalf("重复登录应复用成员 ID: first=%d second=%d", first.Member.ID, second.Member.ID)
	}

	// 受保护接口：无令牌、非 Bearer、篡改令牌都返回 401 UNAUTHORIZED。
	resp, raw = env.do("GET", "/api/snapshot", "", nil, nil)
	expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeUnauthorized)
	if strings.Contains(string(raw), "members") {
		t.Fatalf("未登录不应返回名册: %s", raw)
	}
	resp, raw = env.do("GET", "/api/snapshot", "", nil, map[string]string{"Authorization": "Basic abc"})
	expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeUnauthorized)
	resp, raw = env.do("GET", "/api/snapshot", first.Token+"tampered", nil, nil)
	expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeUnauthorized)
	resp, raw = env.do("GET", "/api/requests", "", nil, nil)
	expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeUnauthorized)

	resp, raw = env.do("GET", "/api/snapshot", first.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("有效令牌访问快照失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var snap protocol.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Me.ID != first.Member.ID || snap.Me.EnglishName != "benny" || snap.Me.AvatarURL != "/avatars/benny.png" {
		t.Fatalf("快照 me 不符: %+v", snap.Me)
	}
	if len(snap.Members) != 1 || snap.Members[0].EnglishName != "benny" {
		t.Fatalf("快照成员不符: %+v", snap.Members)
	}
	if snap.ActiveRequests == nil || snap.RecentRequests == nil || len(snap.ActiveRequests) != 0 || len(snap.RecentRequests) != 0 {
		t.Fatalf("快照求助列表应为空数组: %+v", snap)
	}
	if snap.RequestTTLSeconds != 120 {
		t.Fatalf("request_ttl_seconds = %d，期望 120", snap.RequestTTLSeconds)
	}

	// 口令错误：401 INVALID_CREDENTIALS，不泄露口令。
	resp, raw = env.do("POST", "/api/auth/login", "", protocol.LoginRequest{EnglishName: "benny", Password: "wrong-pass"}, nil)
	body := expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeInvalidCredentials)
	if strings.Contains(string(raw), "wrong-pass") || strings.Contains(string(raw), "test-shared-pass") {
		t.Fatalf("登录失败响应不应回显口令: %s", raw)
	}
	if !strings.Contains(body.Message, "英文名") || !strings.Contains(body.Message, "口令") {
		t.Fatalf("凭据错误提示应同时覆盖英文名与口令: %q", body.Message)
	}

	// 非法英文名：400 INVALID_NAME，且不创建成员。
	invalidNames := []string{"", "a", "中文", "../x", "benny wen", strings.Repeat("a", 25)}
	for _, name := range invalidNames {
		resp, raw = env.do("POST", "/api/auth/login", "", protocol.LoginRequest{EnglishName: name, Password: "test-shared-pass"}, nil)
		expectAPIError(t, resp, raw, http.StatusBadRequest, protocol.CodeInvalidName)
	}
	resp, raw = env.do("GET", "/api/snapshot", first.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("非法登录后快照失败: %s", raw)
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Members) != 1 {
		t.Fatalf("非法英文名不应创建成员: %+v", snap.Members)
	}

	// 畸形 JSON / 空请求体：400 INVALID_REQUEST（换一个来源 IP，避免与前面的尝试共用限流窗口）。
	for _, bodyRaw := range []string{"{", "", `{"english_name":"benny","password":"test-shared-pass","extra":1}`} {
		resp, raw = env.do("POST", "/api/auth/login", "", bodyRaw, map[string]string{"X-Forwarded-For": "198.51.100.77"})
		expectAPIError(t, resp, raw, http.StatusBadRequest, protocol.CodeInvalidRequest)
	}
}

func TestLoginRateLimitPerIP(t *testing.T) {
	env := newTestEnv(t)
	body := protocol.LoginRequest{EnglishName: "benny", Password: "bad-pass"}
	for i := 0; i < protocol.LoginRateLimit; i++ {
		resp, raw := env.do("POST", "/api/auth/login", "", body, nil)
		expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeInvalidCredentials)
	}
	// 第 11 次即使口令正确也直接 429，不再校验口令。
	resp, raw := env.do("POST", "/api/auth/login", "", protocol.LoginRequest{EnglishName: "benny", Password: "test-shared-pass"}, nil)
	expectAPIError(t, resp, raw, http.StatusTooManyRequests, protocol.CodeRateLimited)

	// 反向代理转发来的其他来源 IP 不受同一窗口影响。
	resp, raw = env.do("POST", "/api/auth/login", "", protocol.LoginRequest{EnglishName: "benny", Password: "test-shared-pass"},
		map[string]string{"X-Forwarded-For": "203.0.113.9, 10.0.0.1"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("不同来源 IP 登录应成功: status=%d body=%s", resp.StatusCode, raw)
	}
}

func TestPasswordRotationInvalidatesOldTokens(t *testing.T) {
	env1 := newTestEnv(t)
	oldLogin := env1.loginOK("benny", "test-shared-pass")
	resp, raw := env1.do("GET", "/api/snapshot", oldLogin.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("旧口令环境快照失败: status=%d body=%s", resp.StatusCode, raw)
	}

	// 模拟以新口令重启：共享同一 SQLite 文件，新建 auth/hub/httpapi。
	env2 := newTestEnv(t, func(c *config.Config) {
		c.DBPath = env1.cfg.DBPath
		c.AvatarDir = env1.cfg.AvatarDir
		c.SharedPassword = "new-shared-pass"
	})
	resp, raw = env2.do("GET", "/api/snapshot", oldLogin.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeUnauthorized)

	resp, raw = env2.do("POST", "/api/auth/login", "", protocol.LoginRequest{EnglishName: "benny", Password: "test-shared-pass"}, nil)
	expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeInvalidCredentials)

	newLogin := env2.loginOK("benny", "new-shared-pass")
	if newLogin.Member.ID != oldLogin.Member.ID {
		t.Fatalf("同一成员重启后应复用成员 ID: old=%d new=%d", oldLogin.Member.ID, newLogin.Member.ID)
	}
	resp, raw = env2.do("GET", "/api/snapshot", newLogin.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("新令牌访问快照失败: status=%d body=%s", resp.StatusCode, raw)
	}
}

func TestLoginBroadcastsNewOfflineMember(t *testing.T) {
	env := newTestEnv(t)
	benny := env.loginOK("benny", "test-shared-pass")

	observer, snap := env.connectWS(benny.Token, protocol.ClientH5, false, "")
	if len(snap.Members) != 1 || snap.Members[0].EnglishName != "benny" {
		t.Fatalf("初始快照成员不符: %+v", snap.Members)
	}

	kevin := env.loginOK("kevin", "test-shared-pass")
	if kevin.Member.EnglishName != "kevin" || kevin.Member.AvatarURL != "/avatars/kevin.png" {
		t.Fatalf("kevin 登录信息不符: %+v", kevin.Member)
	}
	frame := observer.nextFrame(2 * time.Second)
	if frame.Type != protocol.FramePresenceChanged {
		t.Fatalf("新成员登录应广播 presence.changed，得到 %s", frame.Type)
	}
	var member protocol.Member
	if err := frame.DecodeData(&member); err != nil {
		t.Fatal(err)
	}
	if member.EnglishName != "kevin" || member.Presence != protocol.PresenceOffline || member.AvatarURL != "/avatars/kevin.png" {
		t.Fatalf("新成员广播载荷不符: %+v", member)
	}

	resp, raw := env.do("GET", "/api/snapshot", benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("快照失败: status=%d body=%s", resp.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Members) != 2 || snap.Members[0].EnglishName != "benny" || snap.Members[1].EnglishName != "kevin" {
		t.Fatalf("新成员未出现在快照中: %+v", snap.Members)
	}
}

// ---- 头像静态目录 ----

func TestAvatarStaticSafetyAndAbsoluteBase(t *testing.T) {
	env := newTestEnv(t)
	pngData := []byte("\x89PNG\r\n\x1a\nfake-png-content")
	if err := os.WriteFile(filepath.Join(env.cfg.AvatarDir, "benny.png"), pngData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(env.cfg.AvatarDir, "folder.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("top-secret-outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(env.cfg.AvatarDir, "evil.png")); err != nil {
		t.Fatal(err)
	}

	resp, raw := env.do("GET", "/avatars/benny.png", "", nil, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(raw, pngData) {
		t.Fatalf("头像读取失败: status=%d len=%d", resp.StatusCode, len(raw))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("头像 Content-Type = %q，期望 image/png", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("头像 Cache-Control = %q，期望 no-cache", cc)
	}
	resp, raw = env.do("HEAD", "/avatars/benny.png", "", nil, nil)
	if resp.StatusCode != http.StatusOK || len(raw) != 0 {
		t.Fatalf("HEAD 头像响应不符: status=%d len=%d", resp.StatusCode, len(raw))
	}

	notFoundPaths := []string{
		"/avatars/kevin.png",
		"/avatars/",
		"/avatars",
		"/avatars/folder.png",
		"/avatars/evil.png",
		"/avatars/Benny.png",
		"/avatars/benny.jpeg",
		"/avatars/../secret.txt",
		"/avatars/..%2fsecret.txt",
		"/avatars/%2e%2e/secret.txt",
		"/avatars/%2e%2e%2fsecret.txt",
		"/avatars/..%2f.env",
		"/avatars/benny.png/extra",
	}
	for _, path := range notFoundPaths {
		resp, raw = env.do("GET", path, "", nil, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s 应为 404，得到 %d body=%s", path, resp.StatusCode, raw)
		}
		if strings.Contains(string(raw), "top-secret-outside") || strings.Contains(string(raw), "fake-png-content") {
			t.Fatalf("GET %s 泄露了文件内容: %s", path, raw)
		}
	}
	resp, raw = env.do("POST", "/avatars/benny.png", "", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST 头像路径应为 404，得到 %d", resp.StatusCode)
	}

	// 绝对基础地址：只拼 URL，不挂本地头像目录。
	cdnEnv := newTestEnv(t, func(c *config.Config) {
		c.AvatarBaseURL = "https://cdn.example.com/avatars/"
	})
	if err := os.WriteFile(filepath.Join(cdnEnv.cfg.AvatarDir, "kevin.png"), pngData, 0o644); err != nil {
		t.Fatal(err)
	}
	login := cdnEnv.loginOK("benny", "test-shared-pass")
	if login.Member.AvatarURL != "https://cdn.example.com/avatars/benny.png" {
		t.Fatalf("绝对头像地址拼接不符: %q", login.Member.AvatarURL)
	}
	resp, raw = cdnEnv.do("GET", "/avatars/kevin.png", "", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("绝对头像模式不应提供本地头像，得到 %d body=%s", resp.StatusCode, raw)
	}
	resp, raw = cdnEnv.do("GET", "/history", "", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "h5-index") {
		t.Fatalf("绝对头像模式 SPA 回退失败: status=%d", resp.StatusCode)
	}
}

// ---- 求助流程与错误码 ----

func TestRequestFlowHTTP(t *testing.T) {
	env := newTestEnv(t)
	benny := env.loginOK("benny", "test-shared-pass")
	kevin := env.loginOK("kevin", "test-shared-pass")
	lisa := env.loginOK("lisa", "test-shared-pass")
	desk, snap := env.connectWS(kevin.Token, protocol.ClientDesktop, false, protocol.ManualAuto)
	if snap.Me.Presence != protocol.PresenceAtDesk {
		t.Fatalf("kevin 桌面连接后应为 at_desk: %+v", snap.Me)
	}
	_ = desk

	// 全员广播：默认文案、201、expires_at = created_at + 120。
	resp, raw := env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("创建全员求助状态 = %d body=%s", resp.StatusCode, raw)
	}
	var req protocol.Request
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatal(err)
	}
	if req.ID == 0 || req.Scope != protocol.ScopeAll || req.Status != protocol.RequestPending ||
		req.TargetMemberID != 0 || req.Message != protocol.DefaultRequestText ||
		req.RequesterID != benny.Member.ID || req.RequesterName != "benny" ||
		req.RequesterAvatarURL != "/avatars/benny.png" || req.ExpiresAt-req.CreatedAt != 120 {
		t.Fatalf("全员求助返回不符: %+v", req)
	}

	// 单活跃冲突。
	resp, raw = env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
	expectAPIError(t, resp, raw, http.StatusConflict, protocol.CodeActiveExists)
	// 未带令牌不能创建。
	resp, raw = env.do("POST", "/api/requests", "", map[string]any{"scope": "all"}, nil)
	expectAPIError(t, resp, raw, http.StatusUnauthorized, protocol.CodeUnauthorized)

	// 发起人不能接单；lisa 接单成功并幂等；kevin 后接单冲突。
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/accept", req.ID), benny.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusForbidden, protocol.CodeForbidden)
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/accept", req.ID), lisa.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("lisa 接单失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var accepted protocol.Request
	if err := json.Unmarshal(raw, &accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.Status != protocol.RequestAccepted || accepted.AcceptedBy != lisa.Member.ID || accepted.AcceptedByName != "lisa" || accepted.AcceptedAt != env.clock.Now().Unix() {
		t.Fatalf("接单结果不符: %+v", accepted)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/accept", req.ID), lisa.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("重复接单应幂等 200: status=%d body=%s", resp.StatusCode, raw)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/accept", req.ID), kevin.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusConflict, protocol.CodeAlreadyAccepted)

	// kevin 开门；重复开门幂等；已 opened 取消 409。
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/open", req.ID), kevin.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("kevin 开门失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var opened protocol.Request
	if err := json.Unmarshal(raw, &opened); err != nil {
		t.Fatal(err)
	}
	if opened.Status != protocol.RequestOpened || opened.OpenedBy != kevin.Member.ID || opened.OpenedByName != "kevin" || opened.OpenedAt != env.clock.Now().Unix() {
		t.Fatalf("开门结果不符: %+v", opened)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/open", req.ID), lisa.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("已 opened 重复 open 应幂等 200: status=%d body=%s", resp.StatusCode, raw)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/cancel", req.ID), benny.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusConflict, protocol.CodeInvalidState)

	// 点名 lisa：消息去空白、目标信息完整；只有 lisa 可接单/开门。
	resp, raw = env.do("POST", "/api/requests", benny.Token, map[string]any{
		"scope": "member", "target_member_id": lisa.Member.ID, "message": "  回来开下门  ",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("创建点名求助失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var specific protocol.Request
	if err := json.Unmarshal(raw, &specific); err != nil {
		t.Fatal(err)
	}
	if specific.Scope != protocol.ScopeMember || specific.TargetMemberID != lisa.Member.ID ||
		specific.TargetName != "lisa" || specific.TargetAvatarURL != "/avatars/lisa.png" || specific.Message != "回来开下门" {
		t.Fatalf("点名求助返回不符: %+v", specific)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/accept", specific.ID), kevin.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusForbidden, protocol.CodeForbidden)
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/accept", specific.ID), lisa.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("目标 lisa 接单失败: status=%d body=%s", resp.StatusCode, raw)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/cancel", specific.ID), lisa.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusForbidden, protocol.CodeForbidden)
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/cancel", specific.ID), benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("发起人取消失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var cancelled protocol.Request
	if err := json.Unmarshal(raw, &cancelled); err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != protocol.RequestCancelled || cancelled.CancelledAt != env.clock.Now().Unix() {
		t.Fatalf("取消结果不符: %+v", cancelled)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/cancel", specific.ID), benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("重复取消应幂等 200: status=%d body=%s", resp.StatusCode, raw)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/accept", specific.ID), lisa.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusConflict, protocol.CodeInvalidState)
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/open", specific.ID), lisa.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusConflict, protocol.CodeInvalidState)
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/open", specific.ID), benny.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusForbidden, protocol.CodeForbidden)

	// 终态后允许再次创建（第 3 次创建）。
	resp, raw = env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "member", "target_member_id": lisa.Member.ID}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("终态后应允许再次创建: status=%d body=%s", resp.StatusCode, raw)
	}
	var third protocol.Request
	if err := json.Unmarshal(raw, &third); err != nil {
		t.Fatal(err)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/cancel", third.ID), benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("取消第三条失败: status=%d body=%s", resp.StatusCode, raw)
	}

	// 404 / 非法路径。
	resp, raw = env.do("POST", "/api/requests/999999/accept", lisa.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusNotFound, protocol.CodeRequestNotFound)
	resp, raw = env.do("POST", "/api/requests/abc/accept", lisa.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusNotFound, protocol.CodeRequestNotFound)
	resp, raw = env.do("POST", "/api/requests/0/open", lisa.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusNotFound, protocol.CodeRequestNotFound)
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/bogus", third.ID), lisa.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusNotFound, protocol.CodeInvalidRequest)
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d", third.ID), lisa.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusNotFound, protocol.CodeInvalidRequest)

	// 历史列表：默认 20、limit 生效、最新在前、鉴权保护。
	resp, raw = env.do("GET", "/api/requests", benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("历史列表失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var list struct {
		Requests []protocol.Request `json:"requests"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Requests) != 3 || list.Requests[0].ID != third.ID || list.Requests[2].ID != req.ID {
		t.Fatalf("历史列表不符: %+v", list.Requests)
	}
	resp, raw = env.do("GET", "/api/requests?limit=2", benny.Token, nil, nil)
	if err := json.Unmarshal(raw, &list); err != nil || resp.StatusCode != http.StatusOK || len(list.Requests) != 2 {
		t.Fatalf("limit=2 失败: status=%d len=%d err=%v raw=%s", resp.StatusCode, len(list.Requests), err, raw)
	}
	resp, raw = env.do("GET", "/api/requests?limit=abc", benny.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusBadRequest, protocol.CodeInvalidRequest)
	resp, raw = env.do("GET", "/api/requests?limit=0", benny.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusBadRequest, protocol.CodeInvalidRequest)
}

func TestRequestValidationAndPayloadLimit(t *testing.T) {
	env := newTestEnv(t)
	benny := env.loginOK("benny", "test-shared-pass")
	kevin := env.loginOK("kevin", "test-shared-pass")

	badBodies := []struct {
		body   any
		status int
		code   string
	}{
		{"{", http.StatusBadRequest, protocol.CodeInvalidRequest},
		{"", http.StatusBadRequest, protocol.CodeInvalidRequest},
		{`{"scope":"all","unknown":1}`, http.StatusBadRequest, protocol.CodeInvalidRequest},
		{map[string]any{"scope": "bogus"}, http.StatusBadRequest, protocol.CodeInvalidRequest},
		{map[string]any{"scope": "all", "message": strings.Repeat("门", protocol.MaxMessageRunes+1)}, http.StatusBadRequest, protocol.CodeMessageTooLong},
		{map[string]any{"scope": "member"}, http.StatusBadRequest, protocol.CodeInvalidTarget},
		{map[string]any{"scope": "member", "target_member_id": benny.Member.ID}, http.StatusBadRequest, protocol.CodeInvalidTarget},
		{map[string]any{"scope": "member", "target_member_id": 999999}, http.StatusNotFound, protocol.CodeMemberNotFound},
	}
	for i, tc := range badBodies {
		resp, raw := env.do("POST", "/api/requests", benny.Token, tc.body, nil)
		expectAPIError(t, resp, raw, tc.status, tc.code)
		_ = i
	}

	// 点名离线成员允许创建（kevin 无桌面连接），并可取消。
	resp, raw := env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "member", "target_member_id": kevin.Member.ID}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("点名离线成员应允许创建: status=%d body=%s", resp.StatusCode, raw)
	}
	var created protocol.Request
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/cancel", created.ID), benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("取消点名求助失败: status=%d body=%s", resp.StatusCode, raw)
	}

	// 64KB 请求体上限：已知长度与 chunked 两条路径都应返回 413 PAYLOAD_TOO_LARGE。
	big := `{"scope":"all","message":"` + strings.Repeat("a", protocol.MaxJSONBodyBytes+200) + `"}`
	resp, raw = env.do("POST", "/api/requests", benny.Token, big, nil)
	expectAPIError(t, resp, raw, http.StatusRequestEntityTooLarge, protocol.CodePayloadTooLarge)

	req, err := http.NewRequest("POST", env.srv.URL+"/api/requests", &readerOnly{strings.NewReader(big)})
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+benny.Token)
	resp, raw = env.send(req)
	expectAPIError(t, resp, raw, http.StatusRequestEntityTooLarge, protocol.CodePayloadTooLarge)

	// 登录接口同样受 64KB 限制。
	loginBig := `{"english_name":"benny","password":"` + strings.Repeat("p", protocol.MaxJSONBodyBytes+200) + `"}`
	resp, raw = env.do("POST", "/api/auth/login", "", loginBig, nil)
	expectAPIError(t, resp, raw, http.StatusRequestEntityTooLarge, protocol.CodePayloadTooLarge)
}

type readerOnly struct {
	io.Reader
}

func TestNoOnlineMembersAndOfflineTarget(t *testing.T) {
	env := newTestEnv(t)
	benny := env.loginOK("benny", "test-shared-pass")
	lisa := env.loginOK("lisa", "test-shared-pass")

	// 仅 H5/离线，没有任何桌面连接：全员广播 409 且不落库。
	resp, raw := env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
	expectAPIError(t, resp, raw, http.StatusConflict, protocol.CodeNoOnlineMembers)
	resp, raw = env.do("GET", "/api/snapshot", benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("快照失败: %s", raw)
	}
	var snap protocol.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.ActiveRequests) != 0 || len(snap.RecentRequests) != 0 {
		t.Fatalf("NO_ONLINE_MEMBERS 不应创建记录: %+v", snap)
	}

	// 点名离线成员仍允许创建并出现在快照 active_requests 中。
	resp, raw = env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "member", "target_member_id": lisa.Member.ID}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("点名离线成员失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var req protocol.Request
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatal(err)
	}
	resp, raw = env.do("GET", "/api/snapshot", benny.Token, nil, nil)
	if err := json.Unmarshal(raw, &snap); err != nil || len(snap.ActiveRequests) != 1 || snap.ActiveRequests[0].ID != req.ID {
		t.Fatalf("离线点名未进入快照: %+v err=%v", snap.ActiveRequests, err)
	}
	resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/cancel", req.ID), benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("取消失败: status=%d body=%s", resp.StatusCode, raw)
	}
}

func TestRequestRateLimitAndActiveConflict(t *testing.T) {
	env := newTestEnv(t)
	benny := env.loginOK("benny", "test-shared-pass")
	kevin := env.loginOK("kevin", "test-shared-pass")
	env.connectWS(kevin.Token, protocol.ClientDesktop, false, protocol.ManualAuto)

	var firstID uint
	for i := 0; i < protocol.RequestRateLimit; i++ {
		resp, raw := env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("第 %d 次创建应成功: status=%d body=%s", i+1, resp.StatusCode, raw)
		}
		var req protocol.Request
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			firstID = req.ID
			// 活动求助存在时再次创建：409 且不消耗新的限流额度。
			resp, raw = env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
			expectAPIError(t, resp, raw, http.StatusConflict, protocol.CodeActiveExists)
		}
		resp, raw = env.do("POST", fmt.Sprintf("/api/requests/%d/cancel", req.ID), benny.Token, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("第 %d 次取消失败: status=%d body=%s", i+1, resp.StatusCode, raw)
		}
	}
	_ = firstID
	resp, raw := env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
	expectAPIError(t, resp, raw, http.StatusTooManyRequests, protocol.CodeRateLimited)

	// 窗口滑过后恢复。
	env.clock.Advance(61 * time.Second)
	resp, raw = env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("窗口滑过后应恢复创建: status=%d body=%s", resp.StatusCode, raw)
	}
}

func TestRequestExpiryThroughSnapshot(t *testing.T) {
	env := newTestEnv(t)
	benny := env.loginOK("benny", "test-shared-pass")
	kevin := env.loginOK("kevin", "test-shared-pass")
	env.connectWS(kevin.Token, protocol.ClientDesktop, false, protocol.ManualAuto)

	resp, raw := env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("创建失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var created protocol.Request
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}

	env.clock.Advance(121 * time.Second)
	resp, raw = env.do("GET", "/api/snapshot", benny.Token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("快照失败: status=%d body=%s", resp.StatusCode, raw)
	}
	var snap protocol.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.ActiveRequests) != 0 {
		t.Fatalf("过期后不应有活动求助: %+v", snap.ActiveRequests)
	}
	if len(snap.RecentRequests) != 1 || snap.RecentRequests[0].ID != created.ID ||
		snap.RecentRequests[0].Status != protocol.RequestExpired || snap.RecentRequests[0].ExpiredAt == 0 {
		t.Fatalf("过期记录未进入最近列表: %+v", snap.RecentRequests)
	}
	resp, raw = env.do("GET", "/api/requests", benny.Token, nil, nil)
	var list struct {
		Requests []protocol.Request `json:"requests"`
	}
	if err := json.Unmarshal(raw, &list); err != nil || resp.StatusCode != http.StatusOK ||
		len(list.Requests) != 1 || list.Requests[0].Status != protocol.RequestExpired {
		t.Fatalf("历史列表未显示过期记录: status=%d body=%s", resp.StatusCode, raw)
	}

	// 过期后允许再次创建，快照同时展示新活动求助与旧历史。
	resp, raw = env.do("POST", "/api/requests", benny.Token, map[string]any{"scope": "all"}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("过期后应可再次创建: status=%d body=%s", resp.StatusCode, raw)
	}
	resp, raw = env.do("GET", "/api/snapshot", benny.Token, nil, nil)
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.ActiveRequests) != 1 || len(snap.RecentRequests) != 1 {
		t.Fatalf("快照活动/历史分类不符: active=%d recent=%d", len(snap.ActiveRequests), len(snap.RecentRequests))
	}
}

func TestInternalErrorEnvelopeHidesDetails(t *testing.T) {
	env := newTestEnv(t)
	benny := env.loginOK("benny", "test-shared-pass")
	if err := env.store.Close(); err != nil {
		t.Fatalf("关闭测试库失败: %v", err)
	}
	resp, raw := env.do("GET", "/api/snapshot", benny.Token, nil, nil)
	expectAPIError(t, resp, raw, http.StatusInternalServerError, protocol.CodeInternal)
	lower := strings.ToLower(string(raw))
	for _, leaked := range []string{"sql", "sqlite", "database", "closed", "no such table", "gorm"} {
		if strings.Contains(lower, leaked) {
			t.Fatalf("500 响应泄露内部细节 %q: %s", leaked, raw)
		}
	}
}
