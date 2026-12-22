package door

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"bangkaimeng/pkg/protocol"
)

// ConnectionState 是桌面客户端与服务端的连接状态。
type ConnectionState string

const (
	ConnectionDisconnected ConnectionState = "disconnected"
	ConnectionConnecting   ConnectionState = "connecting"
	ConnectionConnected    ConnectionState = "connected"
)

// ConnectionEvent 是 door:connection 事件的载荷。
type ConnectionEvent struct {
	State   ConnectionState `json:"state"`
	Message string          `json:"message,omitempty"`
}

// wsOptions 是 WebSocket 客户端内部参数，默认值来自 pkg/protocol，测试可缩短。
type wsOptions struct {
	DialTimeout     time.Duration
	PingInterval    time.Duration
	ReadTimeout     time.Duration
	BackoffMin      time.Duration
	BackoffMax      time.Duration
	MaxMessageBytes int64
	Jitter          func() float64
}

func defaultWSOptions() wsOptions {
	return wsOptions{
		DialTimeout:     10 * time.Second,
		PingInterval:    protocol.PingInterval,
		ReadTimeout:     protocol.ReadTimeout,
		BackoffMin:      time.Second,
		BackoffMax:      30 * time.Second,
		MaxMessageBytes: protocol.MaxWSMessageBytes,
		Jitter:          rand.Float64,
	}
}

func (o wsOptions) withDefaults() wsOptions {
	d := defaultWSOptions()
	if o.DialTimeout <= 0 {
		o.DialTimeout = d.DialTimeout
	}
	if o.PingInterval <= 0 {
		o.PingInterval = d.PingInterval
	}
	if o.ReadTimeout <= 0 {
		o.ReadTimeout = d.ReadTimeout
	}
	if o.BackoffMin <= 0 {
		o.BackoffMin = d.BackoffMin
	}
	if o.BackoffMax <= 0 {
		o.BackoffMax = d.BackoffMax
	}
	if o.BackoffMax < o.BackoffMin {
		o.BackoffMax = o.BackoffMin
	}
	if o.MaxMessageBytes <= 0 {
		o.MaxMessageBytes = d.MaxMessageBytes
	}
	if o.Jitter == nil {
		o.Jitter = d.Jitter
	}
	return o
}

// wsCallbacks 是底层 WS 客户端向上层控制器回调的事件集合。
type wsCallbacks struct {
	OnStatus          func(state ConnectionState, message string)
	OnSnapshot        func(snapshot protocol.Snapshot)
	OnPresenceChanged func(member protocol.Member)
	OnRequestCreated  func(req protocol.Request)
	OnRequestUpdated  func(req protocol.Request)
	OnError           func(code, message string)
	OnUnauthorized    func(code, message string)
	OnReplaced        func(message string)
}

type wsOutcome int

const (
	outcomeRetry wsOutcome = iota
	outcomeStopped
	outcomeUnauthorized
	outcomeReplaced
)

// wsClient 负责单条 WebSocket 连接的生命周期：首帧鉴权、心跳、读循环与指数退避重连。
type wsClient struct {
	serverURL string
	token     string
	opts      wsOptions
	cb        wsCallbacks

	mu       sync.Mutex
	conn     *websocket.Conn
	writeMu  sync.Mutex
	locked   bool
	manual   protocol.ManualStatus
	cancel   context.CancelFunc
	done     chan struct{}
	stopping bool
}

func newWSClient(serverURL, token string, locked bool, manual protocol.ManualStatus, opts wsOptions, cb wsCallbacks) *wsClient {
	return &wsClient{
		serverURL: strings.TrimRight(strings.TrimSpace(serverURL), "/"),
		token:     token,
		opts:      opts.withDefaults(),
		cb:        cb,
		locked:    locked,
		manual:    manual,
	}
}

// start 启动后台连接循环；重复调用无效。
func (c *wsClient) start() {
	c.mu.Lock()
	if c.stopping || c.done != nil {
		c.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	done := make(chan struct{})
	c.done = done
	c.mu.Unlock()

	go func() {
		defer close(done)
		c.loop(ctx)
	}()
}

// stop 取消重连并关闭当前连接；不会阻塞等待循环退出（可从回调中安全调用）。
func (c *wsClient) stop() {
	c.mu.Lock()
	c.stopping = true
	cancel := c.cancel
	conn := c.conn
	c.cancel = nil
	c.conn = nil
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "client stop")
	}
}

// waitStopped 等待连接循环退出，最多等待 timeout。
func (c *wsClient) waitStopped(timeout time.Duration) bool {
	c.mu.Lock()
	done := c.done
	c.mu.Unlock()
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (c *wsClient) setConn(conn *websocket.Conn) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping {
		return false
	}
	c.conn = conn
	return true
}

func (c *wsClient) clearConn(conn *websocket.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == conn {
		c.conn = nil
	}
}

func (c *wsClient) loop(ctx context.Context) {
	attempt := 0
	for {
		if ctx.Err() != nil {
			return
		}
		c.notifyStatus(ConnectionConnecting, "")
		outcome, authenticated, err := c.runOnce(ctx)
		if ctx.Err() != nil || outcome == outcomeStopped {
			return
		}
		if authenticated {
			attempt = 0
		}
		switch outcome {
		case outcomeUnauthorized:
			// 鉴权失败由上层清除令牌并回登录页，不再重连。
			return
		case outcomeReplaced:
			// 4002：同成员的新桌面连接替换了本连接；继续重连会导致两端互踢。
			return
		}

		if err != nil {
			slog.Debug("帮开门 WebSocket 断开，准备重连", "err", err, "attempt", attempt)
			c.notifyStatus(ConnectionDisconnected, "连接已断开，正在重连")
		}
		delay := backoffDelay(attempt, c.opts.BackoffMin, c.opts.BackoffMax, c.opts.Jitter())
		attempt++
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *wsClient) notifyStatus(state ConnectionState, message string) {
	if c.cb.OnStatus != nil {
		c.cb.OnStatus(state, message)
	}
}

func (c *wsClient) writeFrame(conn *websocket.Conn, raw []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, raw)
}

func (c *wsClient) runOnce(ctx context.Context) (wsOutcome, bool, error) {
	wsURL, err := websocketURL(c.serverURL)
	if err != nil {
		return outcomeRetry, false, err
	}
	dialCtx, cancelDial := context.WithTimeout(ctx, c.opts.DialTimeout)
	conn, _, err := websocket.Dial(dialCtx, wsURL, nil)
	cancelDial()
	if err != nil {
		return outcomeRetry, false, fmt.Errorf("连接服务端失败: %w", err)
	}
	defer func() {
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}()
	conn.SetReadLimit(c.opts.MaxMessageBytes)

	if !c.setConn(conn) {
		return outcomeStopped, false, nil
	}
	defer c.clearConn(conn)

	c.mu.Lock()
	locked, manual := c.locked, c.manual
	c.mu.Unlock()
	authRaw, err := protocol.MarshalFrame(protocol.FrameAuth, protocol.AuthData{
		Token:        c.token,
		Client:       protocol.ClientDesktop,
		ScreenLocked: locked,
		ManualStatus: manual,
	})
	if err != nil {
		return outcomeRetry, false, err
	}
	if err := c.writeFrame(conn, authRaw); err != nil {
		return outcomeRetry, false, fmt.Errorf("发送鉴权帧失败: %w", err)
	}

	var lastRecv atomic.Int64
	lastRecv.Store(time.Now().UnixNano())

	pingStop := make(chan struct{})
	defer close(pingStop)
	go c.pingLoop(ctx, conn, &lastRecv, pingStop)

	authenticated := false
	for {
		msgType, data, readErr := conn.Read(ctx)
		if readErr != nil {
			if ctx.Err() != nil {
				return outcomeStopped, authenticated, nil
			}
			code := websocket.CloseStatus(readErr)
			switch code {
			case websocket.StatusCode(protocol.WSCloseAuthFailed):
				c.handleUnauthorized(protocol.CodeUnauthorized, "登录已过期，请重新登录")
				return outcomeUnauthorized, authenticated, nil
			case websocket.StatusCode(protocol.WSCloseReplaced):
				c.handleReplaced("已在其他设备登录")
				return outcomeReplaced, authenticated, nil
			}
			return outcomeRetry, authenticated, readErr
		}
		lastRecv.Store(time.Now().UnixNano())
		if msgType != websocket.MessageText {
			continue
		}
		frame, parseErr := protocol.ParseFrame(data)
		if parseErr != nil {
			slog.Debug("帮开门 WS 收到非法帧，忽略", "err", parseErr)
			continue
		}
		switch frame.Type {
		case protocol.FrameSnapshot:
			var snap protocol.Snapshot
			if err := frame.DecodeData(&snap); err != nil {
				slog.Warn("帮开门 snapshot 解码失败", "err", err)
				continue
			}
			authenticated = true
			c.notifyStatus(ConnectionConnected, "")
			if c.cb.OnSnapshot != nil {
				c.cb.OnSnapshot(snap)
			}
			c.sendLatestClientState(conn)
		case protocol.FramePresenceChanged:
			var member protocol.Member
			if err := frame.DecodeData(&member); err == nil && c.cb.OnPresenceChanged != nil {
				c.cb.OnPresenceChanged(member)
			}
		case protocol.FrameRequestCreated:
			var req protocol.Request
			if err := frame.DecodeData(&req); err == nil && c.cb.OnRequestCreated != nil {
				c.cb.OnRequestCreated(req)
			}
		case protocol.FrameRequestUpdated:
			var req protocol.Request
			if err := frame.DecodeData(&req); err == nil && c.cb.OnRequestUpdated != nil {
				c.cb.OnRequestUpdated(req)
			}
		case protocol.FramePong:
			// 已在上方刷新 lastRecv。
		case protocol.FramePing:
			if raw, err := protocol.MarshalFrame(protocol.FramePong, nil); err == nil {
				_ = c.writeFrame(conn, raw)
			}
		case protocol.FrameError:
			var body protocol.ErrorBody
			if err := frame.DecodeData(&body); err != nil {
				continue
			}
			switch body.Code {
			case protocol.CodeUnauthorized, protocol.CodeAuthTimeout:
				c.handleUnauthorized(body.Code, body.Message)
				return outcomeUnauthorized, authenticated, nil
			case protocol.CodeReplaced:
				c.handleReplaced(body.Message)
				return outcomeReplaced, authenticated, nil
			default:
				if c.cb.OnError != nil {
					c.cb.OnError(body.Code, body.Message)
				}
			}
		default:
			// 未知类型忽略，保持连接（向前兼容）。
		}
	}
}

func (c *wsClient) handleUnauthorized(code, message string) {
	if message == "" {
		message = "登录已过期，请重新登录"
	}
	if c.cb.OnUnauthorized != nil {
		c.cb.OnUnauthorized(code, message)
	}
}

func (c *wsClient) handleReplaced(message string) {
	if message == "" {
		message = "已在其他设备登录"
	}
	if c.cb.OnReplaced != nil {
		c.cb.OnReplaced(message)
	}
}

func (c *wsClient) pingLoop(ctx context.Context, conn *websocket.Conn, lastRecv *atomic.Int64, stop <-chan struct{}) {
	ticker := time.NewTicker(c.opts.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-ticker.C:
			if time.Since(time.Unix(0, lastRecv.Load())) > c.opts.ReadTimeout {
				slog.Warn("帮开门 WS 心跳超时，主动断开重连")
				_ = conn.Close(websocket.StatusGoingAway, "heartbeat timeout")
				return
			}
			raw, err := protocol.MarshalFrame(protocol.FramePing, nil)
			if err != nil {
				continue
			}
			if err := c.writeFrame(conn, raw); err != nil {
				slog.Debug("帮开门 WS 心跳发送失败", "err", err)
				_ = conn.Close(websocket.StatusGoingAway, "ping failed")
				return
			}
		}
	}
}

func (c *wsClient) sendLatestClientState(conn *websocket.Conn) {
	c.mu.Lock()
	locked, manual := c.locked, c.manual
	c.mu.Unlock()
	c.writeClientState(conn, locked, manual)
}

func (c *wsClient) writeClientState(conn *websocket.Conn, locked bool, manual protocol.ManualStatus) {
	raw, err := protocol.MarshalFrame(protocol.FrameClientState, protocol.ClientStateData{
		ScreenLocked: locked,
		ManualStatus: manual,
	})
	if err != nil {
		return
	}
	if err := c.writeFrame(conn, raw); err != nil {
		slog.Debug("帮开门 WS 上报状态失败", "err", err)
	}
}

// sendClientState 记录最新状态并尝试立即通过当前连接上报；未连接时仅缓存待重连鉴权使用。
func (c *wsClient) sendClientState(locked bool, manual protocol.ManualStatus) bool {
	c.mu.Lock()
	c.locked = locked
	c.manual = manual
	conn := c.conn
	stopping := c.stopping
	c.mu.Unlock()
	if stopping || conn == nil {
		return false
	}
	c.writeClientState(conn, locked, manual)
	return true
}

// websocketURL 把 http(s) 的服务端地址转换为 ws(s) 的 /ws 端点地址。
func websocketURL(serverURL string) (string, error) {
	base := strings.TrimSpace(serverURL)
	if base == "" {
		return "", errors.New("服务端地址不能为空")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", errors.New("服务端地址格式不正确")
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return "", errors.New("服务端地址必须以 http:// 或 https:// 开头")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// backoffDelay 计算第 attempt 次重连等待时间：min 起指数增长、上限 max，并带 ±25% 抖动。
func backoffDelay(attempt int, min, max time.Duration, rand01 float64) time.Duration {
	if min <= 0 {
		min = time.Second
	}
	if max < min {
		max = min
	}
	if attempt < 0 {
		attempt = 0
	}
	base := float64(min) * math.Pow(2, float64(attempt))
	if base > float64(max) || math.IsInf(base, 0) || math.IsNaN(base) {
		base = float64(max)
	}
	if rand01 < 0 {
		rand01 = 0
	}
	if rand01 >= 1 {
		rand01 = 0.999999
	}
	factor := 0.75 + rand01*0.5 // 0.75 ~ 1.25
	delay := time.Duration(base * factor)
	if delay > max {
		delay = max
	}
	if delay < 0 {
		delay = min
	}
	return delay
}
