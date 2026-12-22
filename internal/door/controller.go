package door

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"bangkaimeng/internal/apperr"
	"bangkaimeng/internal/appinfo"
	"bangkaimeng/internal/config"
	"bangkaimeng/pkg/protocol"
)

// Wails 事件名：前端 lib/door.ts 镜像这三个名称。
const (
	EventState      = "door:state"
	EventConnection = "door:connection"
	EventError      = "door:error"
)

const (
	defaultRingInterval  = 10 * time.Second
	defaultHTTPTimeout   = 15 * time.Second
	maxResponseBodyBytes = 1 << 20
	avatarFetchTimeout   = 8 * time.Second
	maxAvatarBytes       = 2 << 20
)

// Alert 是匹配本机提醒条件的当前求助横幅数据。
type Alert struct {
	RequestID          uint                   `json:"request_id"`
	RequesterID        uint                   `json:"requester_id"`
	RequesterName      string                 `json:"requester_name"`
	RequesterAvatarURL string                 `json:"requester_avatar_url"`
	Scope              protocol.RequestScope  `json:"scope"`
	Message            string                 `json:"message"`
	Status             protocol.RequestStatus `json:"status"`
	AcceptedByName     string                 `json:"accepted_by_name,omitempty"`
	OpenedByName       string                 `json:"opened_by_name,omitempty"`
	AcceptedByMe       bool                   `json:"accepted_by_me"`
	CanAccept          bool                   `json:"can_accept"`
	CanOpen            bool                   `json:"can_open"`
	Ringing            bool                   `json:"ringing"`
	CreatedAt          int64                  `json:"created_at"`
	ExpiresAt          int64                  `json:"expires_at"`
}

// State 是推送给桌面前端的完整状态快照。
type State struct {
	LoggedIn          bool                  `json:"logged_in"`
	ServerURL         string                `json:"server_url"`
	EnglishName       string                `json:"english_name"`
	Me                *protocol.Member      `json:"me"`
	ManualStatus      protocol.ManualStatus `json:"manual_status"`
	ScreenLocked      bool                  `json:"screen_locked"`
	Connection        ConnectionState       `json:"connection"`
	ConnectionMessage string                `json:"connection_message,omitempty"`
	AuthNotice        string                `json:"auth_notice,omitempty"`
	Members           []protocol.Member     `json:"members"`
	ActiveRequests    []protocol.Request    `json:"active_requests"`
	RecentRequests    []protocol.Request    `json:"recent_requests"`
	Alerts            []Alert               `json:"alerts"`
	Ringing           bool                  `json:"ringing"`
	NotifySound       bool                  `json:"notify_sound"`
	NotifySystem      bool                  `json:"notify_system"`
	ServerTime        int64                 `json:"server_time"`
	RequestTTLSeconds int                   `json:"request_ttl_seconds"`
}

// Deps 是控制器的外部依赖集合，测试可注入假实现。
type Deps struct {
	Emit             func(name string, data any)
	Notify           SystemNotifier
	Restore          func()
	Sound            SoundPlayer
	LockDetector     LockDetector
	HTTPClient       *http.Client
	WS               wsOptions
	LockPollInterval time.Duration
	RingInterval     time.Duration
}

// Controller 负责帮开门桌面端的登录、连接、在线状态、提醒编排与动作调用。
type Controller struct {
	cfg          *config.Config
	deps         Deps
	httpClient   *http.Client
	wsOpts       wsOptions
	lockPoll     time.Duration
	ringInterval time.Duration

	mu        sync.Mutex
	state     State
	alerts    map[uint]Alert
	activated map[uint]bool
	notified  map[uint]bool
	lastRing  time.Time
	lockState LockState

	currentWS *wsClient
	wsGen     int

	ctx     context.Context
	cancel  context.CancelFunc
	started bool
	closed  bool
	wg      sync.WaitGroup
}

// NewController 根据本地配置构造控制器；不会主动建立网络连接（由 Start 触发）。
func NewController(cfg *config.Config, deps Deps) *Controller {
	if cfg == nil {
		cfg = config.Default()
	}
	if deps.Emit == nil {
		deps.Emit = func(string, any) {}
	}
	httpClient := deps.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	lockPoll := deps.LockPollInterval
	if lockPoll <= 0 {
		lockPoll = lockPollInterval
	}
	ringInterval := deps.RingInterval
	if ringInterval <= 0 {
		ringInterval = defaultRingInterval
	}

	serverURL := normalizeServerURL(cfg.DoorServerURL)
	manual := normalizedManual(cfg.DoorManualStatus)
	englishName := strings.TrimSpace(cfg.DoorEnglishName)
	token := strings.TrimSpace(cfg.DoorToken)
	cfg.DoorServerURL = serverURL
	cfg.DoorManualStatus = string(manual)

	c := &Controller{
		cfg:          cfg,
		deps:         deps,
		httpClient:   httpClient,
		wsOpts:       deps.WS.withDefaults(),
		lockPoll:     lockPoll,
		ringInterval: ringInterval,
		state: State{
			LoggedIn:          token != "",
			ServerURL:         serverURL,
			EnglishName:       englishName,
			ManualStatus:      manual,
			Connection:        ConnectionDisconnected,
			Members:           []protocol.Member{},
			ActiveRequests:    []protocol.Request{},
			RecentRequests:    []protocol.Request{},
			Alerts:            []Alert{},
			NotifySound:       cfg.DoorNotifySound,
			NotifySystem:      cfg.DoorNotifySystem,
			RequestTTLSeconds: protocol.RequestTTLSeconds,
		},
		alerts:    map[uint]Alert{},
		activated: map[uint]bool{},
		notified:  map[uint]bool{},
	}
	return c
}

// Start 启动提醒定时器、锁屏轮询，并在已有令牌时自动恢复连接。
func (c *Controller) Start() {
	c.mu.Lock()
	if c.started || c.closed {
		c.mu.Unlock()
		return
	}
	c.started = true
	ctx, cancel := context.WithCancel(context.Background())
	c.ctx = ctx
	c.cancel = cancel
	shouldStartWS := c.state.LoggedIn && strings.TrimSpace(c.cfg.DoorToken) != ""
	c.mu.Unlock()

	if c.deps.LockDetector != nil && !LockDetectionSupported() {
		slog.Warn("当前平台暂不支持锁屏检测，将按未锁屏上报，可手动切换暂离/勿扰")
	}
	if c.deps.LockDetector != nil {
		c.pollScreen()
	}

	c.wg.Add(1)
	go c.lockLoop(ctx)
	c.wg.Add(1)
	go c.ringLoop(ctx)

	if shouldStartWS {
		c.startWS()
	}
}

// Close 停止所有后台任务并关闭连接；退出时清理提醒计时器。
func (c *Controller) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.wsGen++
	ws := c.currentWS
	c.currentWS = nil
	cancel := c.cancel
	c.cancel = nil
	c.clearAlertsLocked()
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ws != nil {
		ws.stop()
		ws.waitStopped(2 * time.Second)
	}
	c.wg.Wait()
}

func (c *Controller) lockLoop(ctx context.Context) {
	defer c.wg.Done()
	ticker := time.NewTicker(c.lockPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.pollScreen()
		}
	}
}

func (c *Controller) ringLoop(ctx context.Context) {
	defer c.wg.Done()
	ticker := time.NewTicker(c.ringInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			c.ringIfDue(now)
		}
	}
}

// pollScreen 读取一次锁屏状态；变化时更新 state 并通过 WS 上报。
func (c *Controller) pollScreen() {
	if c.deps.LockDetector == nil {
		return
	}
	locked, changed := c.lockState.Poll(c.deps.LockDetector, time.Now(), nil)
	if !changed {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.state.ScreenLocked = locked
	manual := c.state.ManualStatus
	ws := c.currentWS
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	c.emitEvent(EventState, st)
	if ws != nil {
		ws.sendClientState(locked, manual)
	}
}

// ringIfDue 在满足响铃条件且距上次响铃满 10 秒时播放提示音；返回是否播放。
func (c *Controller) ringIfDue(now time.Time) bool {
	c.mu.Lock()
	if c.closed || !c.canRingLocked() || (!c.lastRing.IsZero() && now.Sub(c.lastRing) < c.ringInterval) {
		c.mu.Unlock()
		return false
	}
	c.lastRing = now
	sound := c.deps.Sound
	c.mu.Unlock()

	if sound == nil {
		return false
	}
	if err := sound.Play(); err != nil {
		slog.Warn("帮开门提示音播放失败", "err", err)
	}
	return true
}

func (c *Controller) canRingLocked() bool {
	return c.state.LoggedIn &&
		c.state.Connection == ConnectionConnected &&
		c.state.ManualStatus != protocol.ManualDND &&
		c.state.NotifySound &&
		len(c.alerts) > 0
}

// GetState 返回当前完整状态（深拷贝，可安全跨 goroutine/序列化）。
func (c *Controller) GetState() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotStateLocked()
}

func (c *Controller) snapshotStateLocked() State {
	st := c.state
	if st.Me != nil {
		me := *st.Me
		st.Me = &me
	}
	st.Members = copyMembers(c.state.Members)
	st.ActiveRequests = copyRequests(c.state.ActiveRequests)
	st.RecentRequests = copyRequests(c.state.RecentRequests)
	alerts := make([]Alert, 0, len(c.alerts))
	for _, alert := range c.alerts {
		alert.Ringing = c.state.Ringing
		alerts = append(alerts, alert)
	}
	sort.Slice(alerts, func(i, j int) bool {
		if alerts[i].CreatedAt == alerts[j].CreatedAt {
			return alerts[i].RequestID > alerts[j].RequestID
		}
		return alerts[i].CreatedAt > alerts[j].CreatedAt
	})
	st.Alerts = alerts
	return st
}

// AvatarData 由桌面端 Go 侧拉取头像并转为 data URL 供 WebView 展示。
//
// 为什么不让 WebView 直接加载远程头像：WKWebView/WebView2 会走系统代理与
// ATS 策略，头像域名在部分代理配置下会一直挂起（既不触发 load 也不触发
// error），页面就只剩空白圆；Go 的 HTTP 客户端走自己的连接栈更可控。
// 同时把服务端返回的相对地址（如 /avatars/benny.png）按当前 server_url
// 解析，避免在 wails:// 原点下误请求本地资源。
func (c *Controller) AvatarData(rawURL string) (string, error) {
	target, err := c.resolveAvatarURL(rawURL)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), avatarFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", apperr.Validation("头像地址格式不正确")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", apperr.New(apperr.CodeInternal, "头像加载失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", apperr.New(apperr.CodeNotFound, "头像不存在")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAvatarBytes+1))
	if err != nil {
		return "", apperr.New(apperr.CodeInternal, "读取头像失败")
	}
	if len(data) == 0 || len(data) > maxAvatarBytes {
		return "", apperr.New(apperr.CodeInternal, "头像图片大小不合法")
	}
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if err != nil || !strings.HasPrefix(mediaType, "image/") {
		// 有些静态资源网关不返回准确 Content-Type（或给 octet-stream），按内容嗅探兜底。
		mediaType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(mediaType, "image/") {
		return "", apperr.New(apperr.CodeInternal, "头像响应不是图片")
	}
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// resolveAvatarURL 校验头像地址，并把相对路径解析到当前登录的服务端地址。
func (c *Controller) resolveAvatarURL(rawURL string) (*url.URL, error) {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return nil, apperr.Validation("头像地址为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, apperr.Validation("头像地址格式不正确")
	}
	if u.Scheme == "" {
		if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
			return nil, apperr.Validation("头像地址格式不正确")
		}
		c.mu.Lock()
		serverURL := c.state.ServerURL
		c.mu.Unlock()
		base, err := url.Parse(serverURL)
		if err != nil || base.Scheme == "" || base.Host == "" {
			return nil, apperr.Validation("服务端地址无效，无法解析头像地址")
		}
		u = base.ResolveReference(u)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, apperr.Validation("头像地址格式不正确")
	}
	return u, nil
}

// Login 使用服务端地址 + 英文名 + 共用口令登录；口令只用于本次请求，不落盘。
func (c *Controller) Login(serverURL, englishName, password string) error {
	base, err := normalizeAndValidateServerURL(serverURL)
	if err != nil {
		return apperr.Validation(err.Error())
	}
	name, err := protocol.NormalizeEnglishName(englishName)
	if err != nil {
		return apperr.Validation(err.Error())
	}
	if strings.TrimSpace(password) == "" {
		return apperr.Validation("请输入共用口令")
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return apperr.Validation("客户端正在退出")
	}
	c.state.AuthNotice = ""
	c.mu.Unlock()

	var resp protocol.LoginResponse
	loginReq := protocol.LoginRequest{EnglishName: name, Password: password}
	if err := c.doJSON(context.Background(), http.MethodPost, base+"/api/auth/login", "", loginReq, &resp, false); err != nil {
		return err
	}
	if strings.TrimSpace(resp.Token) == "" {
		return apperr.New(apperr.CodeInternal, "登录响应缺少令牌")
	}

	c.mu.Lock()
	oldWS := c.currentWS
	c.currentWS = nil
	c.wsGen++

	manual := normalizedManual(c.cfg.DoorManualStatus)
	locked := c.lockState.Current()
	member := resp.Member
	c.cfg.DoorServerURL = base
	c.cfg.DoorToken = resp.Token
	c.cfg.DoorEnglishName = name
	c.cfg.DoorManualStatus = string(manual)
	c.alerts = map[uint]Alert{}
	c.activated = map[uint]bool{}
	c.notified = map[uint]bool{}
	c.lastRing = time.Time{}
	c.state = State{
		LoggedIn:          true,
		ServerURL:         base,
		EnglishName:       name,
		Me:                &member,
		ManualStatus:      manual,
		ScreenLocked:      locked,
		Connection:        ConnectionConnecting,
		Members:           []protocol.Member{member},
		ActiveRequests:    []protocol.Request{},
		RecentRequests:    []protocol.Request{},
		NotifySound:       c.cfg.DoorNotifySound,
		NotifySystem:      c.cfg.DoorNotifySystem,
		RequestTTLSeconds: protocol.RequestTTLSeconds,
	}
	if err := c.cfg.Save(); err != nil {
		slog.Warn("保存帮开门登录配置失败", "err", err)
	}
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	if oldWS != nil {
		oldWS.stop()
	}
	c.emitEvent(EventConnection, ConnectionEvent{State: ConnectionConnecting})
	c.emitEvent(EventState, st)
	c.startWS()
	return nil
}

// Logout 退出登录：清除令牌与账号信息，保留服务器地址与通知偏好。
func (c *Controller) Logout() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return apperr.Validation("客户端正在退出")
	}
	oldWS := c.currentWS
	c.currentWS = nil
	c.wsGen++
	c.cfg.DoorToken = ""
	c.cfg.DoorEnglishName = ""
	c.cfg.DoorManualStatus = string(protocol.ManualAuto)
	c.state.LoggedIn = false
	c.state.EnglishName = ""
	c.state.Me = nil
	c.state.ManualStatus = protocol.ManualAuto
	c.state.Connection = ConnectionDisconnected
	c.state.ConnectionMessage = ""
	c.state.AuthNotice = ""
	c.state.Members = []protocol.Member{}
	c.state.ActiveRequests = []protocol.Request{}
	c.state.RecentRequests = []protocol.Request{}
	c.state.Ringing = false
	c.state.ServerTime = 0
	c.state.RequestTTLSeconds = protocol.RequestTTLSeconds
	c.alerts = map[uint]Alert{}
	c.activated = map[uint]bool{}
	c.notified = map[uint]bool{}
	c.lastRing = time.Time{}
	if err := c.cfg.Save(); err != nil {
		slog.Warn("保存帮开门退出配置失败", "err", err)
	}
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	if oldWS != nil {
		oldWS.stop()
	}
	c.emitEvent(EventConnection, ConnectionEvent{State: ConnectionDisconnected})
	c.emitEvent(EventState, st)
	return nil
}

// Reconnect 手动重试连接（例如被其他设备替换后希望重新接管）。
func (c *Controller) Reconnect() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return apperr.Validation("客户端正在退出")
	}
	if !c.state.LoggedIn || strings.TrimSpace(c.cfg.DoorToken) == "" {
		c.mu.Unlock()
		return apperr.Validation("请先登录")
	}
	c.state.ConnectionMessage = ""
	c.state.AuthNotice = ""
	st := c.snapshotStateLocked()
	c.mu.Unlock()
	c.emitEvent(EventState, st)
	c.startWS()
	return nil
}

// SetManualStatus 设置手动在线状态（auto/away/dnd）并持久化。
func (c *Controller) SetManualStatus(status string) error {
	normalized, ok := protocol.NormalizeManualStatus(protocol.ManualStatus(status))
	if !ok {
		return apperr.Validation("手动状态只能是 auto、away 或 dnd")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return apperr.Validation("客户端正在退出")
	}
	prev := c.state.ManualStatus
	c.state.ManualStatus = normalized
	c.cfg.DoorManualStatus = string(normalized)

	var notifies []protocol.Request
	var restore, sound bool
	if c.state.LoggedIn && prev != normalized {
		notifies, restore, sound = c.recomputeAlertsLocked(false)
	}
	if prev != normalized {
		if err := c.cfg.Save(); err != nil {
			slog.Warn("保存帮开门手动状态失败", "err", err)
		}
	}
	ws := c.currentWS
	locked := c.state.ScreenLocked
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	if ws != nil {
		ws.sendClientState(locked, normalized)
	}
	c.emitEvent(EventState, st)
	c.runAlertEffects(notifies, restore, sound)
	return nil
}

// SetNotifyPrefs 持久化提示音与系统通知开关。
func (c *Controller) SetNotifyPrefs(sound, system bool) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return apperr.Validation("客户端正在退出")
	}
	c.state.NotifySound = sound
	c.state.NotifySystem = system
	c.cfg.DoorNotifySound = sound
	c.cfg.DoorNotifySystem = system
	eligible := c.state.LoggedIn &&
		c.state.Connection == ConnectionConnected &&
		c.state.ManualStatus != protocol.ManualDND
	c.state.Ringing = eligible && sound && len(c.alerts) > 0
	if err := c.cfg.Save(); err != nil {
		slog.Warn("保存帮开门通知偏好失败", "err", err)
	}
	st := c.snapshotStateLocked()
	c.mu.Unlock()
	c.emitEvent(EventState, st)
	return nil
}

// AcceptRequest 接单（我来开）。
func (c *Controller) AcceptRequest(id uint) error {
	return c.doRequestAction(id, "accept")
}

// OpenRequest 标记已开门。
func (c *Controller) OpenRequest(id uint) error {
	return c.doRequestAction(id, "open")
}

func (c *Controller) doRequestAction(id uint, verb string) error {
	if id == 0 {
		return apperr.Validation("求助编号不合法")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return apperr.Validation("客户端正在退出")
	}
	if !c.state.LoggedIn || strings.TrimSpace(c.cfg.DoorToken) == "" {
		c.mu.Unlock()
		return apperr.Validation("请先登录")
	}
	token := c.cfg.DoorToken
	base := c.state.ServerURL
	c.mu.Unlock()

	var req protocol.Request
	endpoint := fmt.Sprintf("%s/api/requests/%d/%s", strings.TrimRight(base, "/"), id, verb)
	if err := c.doJSON(context.Background(), http.MethodPost, endpoint, token, nil, &req, true); err != nil {
		// 冲突/过期等操作失败时按规格刷新一次快照，避免界面停留在过期状态。
		_ = c.refreshSnapshot()
		return err
	}
	c.handleRequestEvent(req)
	return nil
}

// refreshSnapshot 通过 REST 拉取最新快照覆盖本地成员与求助状态（操作冲突后兜底刷新）。
func (c *Controller) refreshSnapshot() error {
	c.mu.Lock()
	if c.closed || !c.state.LoggedIn || strings.TrimSpace(c.cfg.DoorToken) == "" {
		c.mu.Unlock()
		return apperr.Validation("请先登录")
	}
	token := c.cfg.DoorToken
	base := strings.TrimRight(c.state.ServerURL, "/")
	c.mu.Unlock()

	var snap protocol.Snapshot
	if err := c.doJSON(context.Background(), http.MethodGet, base+"/api/snapshot", token, nil, &snap, true); err != nil {
		return err
	}
	c.applyRESTSnapshot(snap)
	return nil
}

func (c *Controller) applyRESTSnapshot(snap protocol.Snapshot) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	me := snap.Me
	c.state.Me = &me
	c.state.EnglishName = snap.Me.EnglishName
	c.state.ServerTime = snap.ServerTime
	c.state.RequestTTLSeconds = snap.RequestTTLSeconds
	c.state.Members = copyMembers(snap.Members)
	c.state.ActiveRequests = copyRequests(snap.ActiveRequests)
	c.state.RecentRequests = copyRequests(snap.RecentRequests)
	notifies, restore, sound := c.recomputeAlertsLocked(false)
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	c.emitEvent(EventState, st)
	c.runAlertEffects(notifies, restore, sound)
}

func (c *Controller) startWS() {
	c.mu.Lock()
	if c.closed || !c.state.LoggedIn || strings.TrimSpace(c.cfg.DoorToken) == "" {
		c.mu.Unlock()
		return
	}
	oldWS := c.currentWS
	c.currentWS = nil
	c.wsGen++
	gen := c.wsGen
	token := c.cfg.DoorToken
	serverURL := c.state.ServerURL
	locked := c.state.ScreenLocked
	manual := c.state.ManualStatus
	callbacks := wsCallbacks{
		OnStatus: func(state ConnectionState, message string) {
			c.handleWSStatus(gen, state, message)
		},
		OnSnapshot: func(snap protocol.Snapshot) {
			c.handleSnapshot(gen, snap)
		},
		OnPresenceChanged: func(member protocol.Member) {
			c.handlePresenceChanged(gen, member)
		},
		OnRequestCreated: func(req protocol.Request) {
			c.handleRequestEventGen(gen, req)
		},
		OnRequestUpdated: func(req protocol.Request) {
			c.handleRequestEventGen(gen, req)
		},
		OnError: func(code, message string) {
			c.handleWSError(gen, code, message)
		},
		OnUnauthorized: func(code, message string) {
			c.handleUnauthorized(gen, code, message)
		},
		OnReplaced: func(message string) {
			c.handleReplaced(gen, message)
		},
	}
	ws := newWSClient(serverURL, token, locked, manual, c.wsOpts, callbacks)
	c.currentWS = ws
	c.state.Connection = ConnectionConnecting
	c.state.ConnectionMessage = ""
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	if oldWS != nil {
		oldWS.stop()
	}
	c.emitEvent(EventConnection, ConnectionEvent{State: ConnectionConnecting})
	c.emitEvent(EventState, st)
	ws.start()
}

func (c *Controller) handleWSStatus(gen int, state ConnectionState, message string) {
	c.mu.Lock()
	if c.closed || gen != c.wsGen {
		c.mu.Unlock()
		return
	}
	c.state.Connection = state
	if message != "" {
		c.state.ConnectionMessage = message
	} else if state == ConnectionConnected {
		c.state.ConnectionMessage = ""
	}
	if state != ConnectionConnected {
		// 断连/重连中立即停铃并清空横幅数据；已通知集合保留用于重连快照去重。
		c.alerts = map[uint]Alert{}
		c.state.Ringing = false
	}
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	c.emitEvent(EventConnection, ConnectionEvent{State: state, Message: message})
	c.emitEvent(EventState, st)
}

func (c *Controller) handleSnapshot(gen int, snap protocol.Snapshot) {
	c.mu.Lock()
	if c.closed || gen != c.wsGen {
		c.mu.Unlock()
		return
	}
	c.state.LoggedIn = true
	c.state.AuthNotice = ""
	c.state.Connection = ConnectionConnected
	c.state.ConnectionMessage = ""
	me := snap.Me
	c.state.Me = &me
	c.state.EnglishName = snap.Me.EnglishName
	c.state.ServerTime = snap.ServerTime
	c.state.RequestTTLSeconds = snap.RequestTTLSeconds
	c.state.Members = copyMembers(snap.Members)
	c.state.ActiveRequests = copyRequests(snap.ActiveRequests)
	c.state.RecentRequests = copyRequests(snap.RecentRequests)
	configDirty := c.cfg.DoorEnglishName != snap.Me.EnglishName
	if configDirty {
		c.cfg.DoorEnglishName = snap.Me.EnglishName
		if err := c.cfg.Save(); err != nil {
			slog.Warn("保存帮开门成员名称失败", "err", err)
		}
	}
	notifies, restore, sound := c.recomputeAlertsLocked(true)
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	c.emitEvent(EventConnection, ConnectionEvent{State: ConnectionConnected})
	c.emitEvent(EventState, st)
	c.runAlertEffects(notifies, restore, sound)
}

func (c *Controller) handlePresenceChanged(gen int, member protocol.Member) {
	c.mu.Lock()
	if c.closed || gen != c.wsGen {
		c.mu.Unlock()
		return
	}
	found := false
	for i := range c.state.Members {
		if c.state.Members[i].ID == member.ID {
			c.state.Members[i] = member
			found = true
			break
		}
	}
	if !found {
		c.state.Members = append(c.state.Members, member)
	}
	if c.state.Me != nil && c.state.Me.ID == member.ID {
		me := member
		c.state.Me = &me
	}
	st := c.snapshotStateLocked()
	c.mu.Unlock()
	c.emitEvent(EventState, st)
}

func (c *Controller) handleRequestEventGen(gen int, req protocol.Request) {
	c.mu.Lock()
	if c.closed || gen != c.wsGen {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.handleRequestEvent(req)
}

// handleRequestEvent 将 REST 动作结果或 WS 请求事件幂等写入并重算提醒。
func (c *Controller) handleRequestEvent(req protocol.Request) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.upsertRequestLocked(req)
	notifies, restore, sound := c.recomputeAlertsLocked(false)
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	c.emitEvent(EventState, st)
	c.runAlertEffects(notifies, restore, sound)
}

func (c *Controller) upsertRequestLocked(req protocol.Request) {
	active := make([]protocol.Request, 0, len(c.state.ActiveRequests)+1)
	for _, item := range c.state.ActiveRequests {
		if item.ID != req.ID {
			active = append(active, item)
		}
	}
	recent := make([]protocol.Request, 0, len(c.state.RecentRequests)+1)
	for _, item := range c.state.RecentRequests {
		if item.ID != req.ID {
			recent = append(recent, item)
		}
	}
	if req.Status == protocol.RequestPending || req.Status == protocol.RequestAccepted {
		active = append(active, req)
	} else {
		recent = append(recent, req)
	}
	sortRequestsDesc(active)
	sortRequestsDesc(recent)
	if len(recent) > protocol.HistoryLimit {
		recent = recent[:protocol.HistoryLimit]
	}
	c.state.ActiveRequests = active
	c.state.RecentRequests = recent
}

func (c *Controller) handleWSError(gen int, code, message string) {
	c.mu.Lock()
	stale := c.closed || gen != c.wsGen
	c.mu.Unlock()
	if stale {
		return
	}
	slog.Warn("帮开门服务端返回错误帧", "code", code, "message", message)
	c.emitEvent(EventError, protocol.ErrorBody{Code: code, Message: message})
}

func (c *Controller) handleUnauthorized(gen int, code, message string) {
	c.mu.Lock()
	stale := c.closed || gen != c.wsGen
	c.mu.Unlock()
	if stale {
		return
	}
	c.expireSession(message)
}

func (c *Controller) handleReplaced(gen int, message string) {
	c.mu.Lock()
	if c.closed || gen != c.wsGen {
		c.mu.Unlock()
		return
	}
	ws := c.currentWS
	c.currentWS = nil
	c.wsGen++
	c.state.Connection = ConnectionDisconnected
	c.state.ConnectionMessage = message
	c.alerts = map[uint]Alert{}
	c.state.Ringing = false
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	if ws != nil {
		ws.stop()
	}
	c.emitEvent(EventConnection, ConnectionEvent{State: ConnectionDisconnected, Message: message})
	c.emitEvent(EventError, protocol.ErrorBody{Code: protocol.CodeReplaced, Message: message})
	c.emitEvent(EventState, st)
}

// expireSession 处理令牌失效：清除令牌、停铃并回登录页提示。
func (c *Controller) expireSession(notice string) {
	if notice == "" {
		notice = "登录已过期，请重新登录"
	}
	c.mu.Lock()
	ws := c.currentWS
	c.currentWS = nil
	c.wsGen++
	c.cfg.DoorToken = ""
	if err := c.cfg.Save(); err != nil {
		slog.Warn("保存帮开门令牌清理失败", "err", err)
	}
	c.state.LoggedIn = false
	c.state.Connection = ConnectionDisconnected
	c.state.ConnectionMessage = ""
	c.state.AuthNotice = notice
	c.state.Me = nil
	c.state.Members = []protocol.Member{}
	c.state.ActiveRequests = []protocol.Request{}
	c.state.RecentRequests = []protocol.Request{}
	c.state.Ringing = false
	c.alerts = map[uint]Alert{}
	c.activated = map[uint]bool{}
	c.notified = map[uint]bool{}
	c.lastRing = time.Time{}
	st := c.snapshotStateLocked()
	c.mu.Unlock()

	if ws != nil {
		ws.stop()
	}
	c.emitEvent(EventConnection, ConnectionEvent{State: ConnectionDisconnected, Message: notice})
	c.emitEvent(EventError, protocol.ErrorBody{Code: protocol.CodeUnauthorized, Message: notice})
	c.emitEvent(EventState, st)
}

// recomputeAlertsLocked 根据当前活动求助重建提醒集合。
// 返回需要发出的系统通知、是否需要恢复窗口、是否需要立即响铃。
func (c *Controller) recomputeAlertsLocked(resume bool) (notifies []protocol.Request, restore bool, sound bool) {
	var myID uint
	if c.state.Me != nil {
		myID = c.state.Me.ID
	}
	dnd := c.state.ManualStatus == protocol.ManualDND
	eligible := c.state.LoggedIn &&
		c.state.Connection == ConnectionConnected &&
		!dnd &&
		myID != 0
	canPlay := eligible && c.state.NotifySound

	desired := map[uint]protocol.Request{}
	if myID != 0 {
		for _, req := range c.state.ActiveRequests {
			if req.Status != protocol.RequestPending && req.Status != protocol.RequestAccepted {
				continue
			}
			if req.RequesterID == myID {
				continue
			}
			if req.Scope == protocol.ScopeAll ||
				(req.Scope == protocol.ScopeMember && req.TargetMemberID == myID) {
				desired[req.ID] = req
			}
		}
	}

	wasAnyAlert := len(c.alerts) > 0
	for id := range c.alerts {
		if _, ok := desired[id]; !ok {
			delete(c.alerts, id)
		}
	}
	for id := range c.activated {
		if _, ok := desired[id]; !ok {
			delete(c.activated, id)
		}
	}
	for id := range c.notified {
		if _, ok := desired[id]; !ok {
			delete(c.notified, id)
		}
	}

	newlyActivated := false
	for id, req := range desired {
		alert := buildAlert(req, myID, c.state.Ringing)
		c.alerts[id] = alert
		if !eligible {
			continue
		}
		if !c.activated[id] {
			c.activated[id] = true
			newlyActivated = true
			if !c.notified[id] {
				c.notified[id] = true
				if c.state.NotifySystem {
					notifies = append(notifies, req)
				}
			}
		}
	}

	if newlyActivated {
		restore = true
		if canPlay {
			sound = true
		}
	}
	// 重连后快照里仍有活动求助：即使之前已通知过，也恢复立即响铃（不重复系统通知）。
	if resume && eligible && !wasAnyAlert && len(desired) > 0 && canPlay {
		sound = true
	}
	if sound {
		c.lastRing = time.Now()
	}

	ringing := eligible && c.state.NotifySound && len(c.alerts) > 0
	c.state.Ringing = ringing
	return notifies, restore, sound
}

func buildAlert(req protocol.Request, myID uint, ringing bool) Alert {
	permitted := myID != 0 && req.RequesterID != myID &&
		(req.Scope == protocol.ScopeAll ||
			(req.Scope == protocol.ScopeMember && req.TargetMemberID == myID))
	acceptedByMe := myID != 0 && req.AcceptedBy == myID
	canAccept := permitted && req.Status == protocol.RequestPending &&
		(req.AcceptedBy == 0 || req.AcceptedBy == myID)
	canOpen := permitted &&
		(req.Status == protocol.RequestPending || req.Status == protocol.RequestAccepted)
	return Alert{
		RequestID:          req.ID,
		RequesterID:        req.RequesterID,
		RequesterName:      req.RequesterName,
		RequesterAvatarURL: req.RequesterAvatarURL,
		Scope:              req.Scope,
		Message:            req.Message,
		Status:             req.Status,
		AcceptedByName:     req.AcceptedByName,
		OpenedByName:       req.OpenedByName,
		AcceptedByMe:       acceptedByMe,
		CanAccept:          canAccept,
		CanOpen:            canOpen,
		Ringing:            ringing,
		CreatedAt:          req.CreatedAt,
		ExpiresAt:          req.ExpiresAt,
	}
}

func (c *Controller) clearAlertsLocked() {
	c.alerts = map[uint]Alert{}
	c.activated = map[uint]bool{}
	c.notified = map[uint]bool{}
	c.lastRing = time.Time{}
	c.state.Ringing = false
}

func (c *Controller) runAlertEffects(notifies []protocol.Request, restore, sound bool) {
	if restore && c.deps.Restore != nil {
		c.deps.Restore()
	}
	for _, req := range notifies {
		if c.deps.Notify == nil {
			continue
		}
		title := "帮开门"
		body := fmt.Sprintf("%s 在门外：%s", req.RequesterName, req.Message)
		if err := c.deps.Notify.Notify(title, body); err != nil {
			slog.Warn("帮开门系统通知发送失败", "err", err, "request_id", req.ID)
		}
	}
	if sound && c.deps.Sound != nil {
		if err := c.deps.Sound.Play(); err != nil {
			slog.Warn("帮开门提示音播放失败", "err", err)
		}
	}
}

func (c *Controller) emitEvent(name string, data any) {
	if c.deps.Emit != nil {
		c.deps.Emit(name, data)
	}
}

func (c *Controller) doJSON(ctx context.Context, method, endpoint, token string, in any, out any, authenticated bool) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return apperr.New(apperr.CodeInternal, "请求序列化失败")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return apperr.Validation("服务端地址格式不正确")
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return apperr.Validation("无法连接服务端，请检查服务器地址或网络")
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if readErr != nil {
		return apperr.New(apperr.CodeInternal, "读取服务端响应失败")
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var envelope protocol.ErrorResponse
		code := ""
		message := ""
		if json.Unmarshal(data, &envelope) == nil && envelope.Error.Message != "" {
			code = envelope.Error.Code
			message = envelope.Error.Message
		}
		if message == "" {
			message = defaultHTTPErrorMessage(resp.StatusCode)
		}
		if authenticated && resp.StatusCode == http.StatusUnauthorized {
			c.expireSession(message)
			return apperr.Validation(message)
		}
		return mapHTTPError(resp.StatusCode, code, message)
	}

	if out != nil {
		if len(data) == 0 {
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return apperr.New(apperr.CodeInternal, "解析服务端响应失败")
		}
	}
	return nil
}

func mapHTTPError(status int, code, message string) error {
	if message == "" {
		message = defaultHTTPErrorMessage(status)
	}
	switch status {
	case http.StatusNotFound:
		return apperr.New(apperr.CodeNotFound, message)
	case http.StatusConflict:
		return apperr.New(apperr.CodeConflict, message)
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest, http.StatusTooManyRequests, http.StatusRequestEntityTooLarge:
		return apperr.Validation(message)
	default:
		if status >= 500 {
			return apperr.New(apperr.CodeInternal, message)
		}
		if code == protocol.CodeInternal {
			return apperr.New(apperr.CodeInternal, message)
		}
		return apperr.Validation(message)
	}
}

func defaultHTTPErrorMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "请求参数不正确"
	case http.StatusUnauthorized:
		return "英文名或共用口令不正确"
	case http.StatusForbidden:
		return "当前账号无权执行该操作"
	case http.StatusNotFound:
		return "请求的资源不存在"
	case http.StatusConflict:
		return "当前状态冲突，请刷新后重试"
	case http.StatusRequestEntityTooLarge:
		return "提交内容过大"
	case http.StatusTooManyRequests:
		return "操作过于频繁，请稍后再试"
	default:
		if status >= 500 {
			return "服务端暂时不可用"
		}
		return "请求失败"
	}
}

func normalizeServerURL(raw string) string {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		s = appinfo.DefaultDoorServerURL()
	}
	return s
}

func normalizeAndValidateServerURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = appinfo.DefaultDoorServerURL()
	}
	if s == "" {
		return "", errors.New("请输入服务器地址")
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", errors.New("服务器地址格式不正确")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("服务器地址必须以 http:// 或 https:// 开头")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func normalizedManual(raw string) protocol.ManualStatus {
	manual, ok := protocol.NormalizeManualStatus(protocol.ManualStatus(raw))
	if !ok {
		return protocol.ManualAuto
	}
	return manual
}

func copyMembers(src []protocol.Member) []protocol.Member {
	out := make([]protocol.Member, len(src))
	copy(out, src)
	return out
}

func copyRequests(src []protocol.Request) []protocol.Request {
	out := make([]protocol.Request, len(src))
	copy(out, src)
	return out
}

func sortRequestsDesc(list []protocol.Request) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt == list[j].CreatedAt {
			return list[i].ID > list[j].ID
		}
		return list[i].CreatedAt > list[j].CreatedAt
	})
}
