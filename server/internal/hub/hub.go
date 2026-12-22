// Package hub 是帮开门的实时核心：管理 WebSocket 连接、在线状态聚合、
// 求助单状态机与事件广播。
//
// 并发模型：Hub 持有一把互斥锁保护全部内存状态与求助状态迁移；WebSocket 每个连接
// 有独立读循环与写协程（有界发送队列 64 条，满则断开慢消费者）。成员与求助落库
// 在锁内完成（小团队单实例场景足够简单且保证“提交后再广播”）。
package hub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"bangkaimeng/pkg/protocol"
	"bangkaimeng/server/internal/auth"
	"bangkaimeng/server/internal/store"
)

// Error 是带 HTTP 状态码与业务码的业务错误，由 HTTP 层统一转为错误信封。
type Error struct {
	Status  int
	Code    string
	Message string
}

// Error 实现 error 接口。
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func newError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Options 是 Hub 的可选配置（零值取协议默认值）。
type Options struct {
	RequestTTL        time.Duration
	AvatarBaseURL     string
	AvatarExt         string
	HistoryLimit      int
	Now               func() time.Time
	AuthTimeout       time.Duration
	ReadTimeout       time.Duration
	RequestRateLimit  int
	RequestRateWindow time.Duration
}

type desktopSession struct {
	client       *wsClient
	screenLocked bool
	manual       protocol.ManualStatus
}

type memberState struct {
	id        uint
	name      string
	avatarURL string
	presence  protocol.Presence
	desktop   *desktopSession
}

// Hub 聚合存储、鉴权与实时连接。
type Hub struct {
	store      *store.Store
	auth       *auth.Manager
	requestTTL time.Duration
	avatarBase string
	avatarExt  string
	historyLim int
	now        func() time.Time
	authTO     time.Duration
	readTO     time.Duration
	limiter    *auth.Limiter

	mu      sync.Mutex
	members map[uint]*memberState
	clients map[*wsClient]struct{}
}

// New 创建 Hub 并从数据库加载成员（在线状态初始均为 offline）。
func New(st *store.Store, authMgr *auth.Manager, opts Options) (*Hub, error) {
	if st == nil {
		return nil, errors.New("store 不能为空")
	}
	if authMgr == nil {
		return nil, errors.New("auth 不能为空")
	}

	ttl := opts.RequestTTL
	if ttl <= 0 {
		ttl = protocol.DefaultRequestTTL
	}
	base, err := protocol.NormalizeAvatarBase(opts.AvatarBaseURL)
	if err != nil {
		return nil, err
	}
	ext, err := protocol.NormalizeAvatarExt(opts.AvatarExt)
	if err != nil {
		return nil, err
	}
	history := opts.HistoryLimit
	if history <= 0 {
		history = protocol.HistoryLimit
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	authTO := opts.AuthTimeout
	if authTO <= 0 {
		authTO = protocol.AuthTimeout
	}
	readTO := opts.ReadTimeout
	if readTO <= 0 {
		readTO = protocol.ReadTimeout
	}
	rateLimit := opts.RequestRateLimit
	if rateLimit <= 0 {
		rateLimit = protocol.RequestRateLimit
	}
	rateWindow := opts.RequestRateWindow
	if rateWindow <= 0 {
		rateWindow = protocol.RequestRateWindow
	}

	members, err := st.ListMembers()
	if err != nil {
		return nil, err
	}
	h := &Hub{
		store:      st,
		auth:       authMgr,
		requestTTL: ttl,
		avatarBase: base,
		avatarExt:  ext,
		historyLim: history,
		now:        now,
		authTO:     authTO,
		readTO:     readTO,
		limiter:    auth.NewLimiter(rateLimit, rateWindow, now),
		members:    make(map[uint]*memberState, len(members)),
		clients:    make(map[*wsClient]struct{}),
	}
	for _, m := range members {
		h.members[m.ID] = h.newMemberState(m)
	}
	return h, nil
}

func (h *Hub) newMemberState(m store.Member) *memberState {
	return &memberState{
		id:        m.ID,
		name:      m.EnglishName,
		avatarURL: protocol.AvatarURL(h.avatarBase, m.EnglishName, h.avatarExt),
		presence:  protocol.PresenceOffline,
	}
}

// Run 启动后台过期扫描（1 秒）与历史清理（1 小时），阻塞直到 ctx 结束。
func (h *Hub) Run(ctx context.Context) {
	expireTick := time.NewTicker(time.Second)
	cleanupTick := time.NewTicker(time.Hour)
	defer expireTick.Stop()
	defer cleanupTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-expireTick.C:
			h.ExpireNow()
		case <-cleanupTick.C:
			h.CleanupOld()
		}
	}
}

// ExpireNow 立即执行一次到期扫描（后台 ticker 与测试共用）。
func (h *Hub) ExpireNow() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expireDueLocked(h.now())
}

// CleanupOld 清理早于保留期的终态求助记录。
func (h *Hub) CleanupOld() {
	cutoff := h.now().Add(-protocol.RetentionPeriod).Unix()
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := h.store.CleanupBefore(cutoff); err != nil {
		slog.Error("清理历史求助失败", "err", err)
	}
}

// CloseAll 以指定关闭码关闭全部 WebSocket 连接（优雅退出时调用）。
func (h *Hub) CloseAll(code websocket.StatusCode, reason string) {
	h.mu.Lock()
	clients := make([]*wsClient, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()
	for _, c := range clients {
		c.closeWith(code, reason)
	}
}

func computePresence(st *memberState) protocol.Presence {
	if st.desktop == nil {
		return protocol.PresenceOffline
	}
	switch st.desktop.manual {
	case protocol.ManualDND:
		return protocol.PresenceDND
	case protocol.ManualAway:
		return protocol.PresenceAway
	}
	if st.desktop.screenLocked {
		return protocol.PresenceAway
	}
	return protocol.PresenceAtDesk
}

func (h *Hub) memberView(st *memberState) protocol.Member {
	return protocol.Member{
		ID:          st.id,
		EnglishName: st.name,
		AvatarURL:   st.avatarURL,
		Presence:    st.presence,
	}
}

func (h *Hub) requestView(row store.DoorRequest) protocol.Request {
	req := protocol.Request{
		ID:             row.ID,
		RequesterID:    row.RequesterID,
		Scope:          protocol.RequestScope(row.Scope),
		TargetMemberID: row.TargetMemberID,
		Message:        row.Message,
		Status:         protocol.RequestStatus(row.Status),
		AcceptedBy:     row.AcceptedBy,
		AcceptedAt:     row.AcceptedAt,
		OpenedBy:       row.OpenedBy,
		OpenedAt:       row.OpenedAt,
		CancelledAt:    row.CancelledAt,
		ExpiredAt:      row.ExpiredAt,
		CreatedAt:      row.CreatedAt,
		ExpiresAt:      row.ExpiresAt,
	}
	if m := h.members[row.RequesterID]; m != nil {
		req.RequesterName = m.name
		req.RequesterAvatarURL = m.avatarURL
	}
	if row.TargetMemberID != 0 {
		if m := h.members[row.TargetMemberID]; m != nil {
			req.TargetName = m.name
			req.TargetAvatarURL = m.avatarURL
		}
	}
	if row.AcceptedBy != 0 {
		if m := h.members[row.AcceptedBy]; m != nil {
			req.AcceptedByName = m.name
		}
	}
	if row.OpenedBy != 0 {
		if m := h.members[row.OpenedBy]; m != nil {
			req.OpenedByName = m.name
		}
	}
	return req
}

func (h *Hub) buildSnapshotLocked(memberID uint, now time.Time) (protocol.Snapshot, error) {
	states := make([]*memberState, 0, len(h.members))
	for _, st := range h.members {
		states = append(states, st)
	}
	sort.Slice(states, func(i, j int) bool {
		if states[i].name == states[j].name {
			return states[i].id < states[j].id
		}
		return states[i].name < states[j].name
	})

	members := make([]protocol.Member, 0, len(states))
	for _, st := range states {
		members = append(members, h.memberView(st))
	}
	meState := h.members[memberID]
	if meState == nil {
		return protocol.Snapshot{}, errors.New("成员不存在")
	}

	activeRows, err := h.store.ListActiveRequests(now.Unix())
	if err != nil {
		return protocol.Snapshot{}, err
	}
	recentRows, err := h.store.ListRecentRequests(h.historyLim)
	if err != nil {
		return protocol.Snapshot{}, err
	}
	active := make([]protocol.Request, 0, len(activeRows))
	for _, row := range activeRows {
		active = append(active, h.requestView(row))
	}
	recent := make([]protocol.Request, 0, len(recentRows))
	for _, row := range recentRows {
		recent = append(recent, h.requestView(row))
	}

	return protocol.Snapshot{
		Me:                h.memberView(meState),
		Members:           members,
		ActiveRequests:    active,
		RecentRequests:    recent,
		ServerTime:        now.Unix(),
		RequestTTLSeconds: int(h.requestTTL / time.Second),
	}, nil
}

// EnsureMember 按英文名查找或创建成员；新建时广播离线成员事件。
func (h *Hub) EnsureMember(englishName string) (protocol.Member, bool, *Error) {
	name, err := protocol.NormalizeEnglishName(englishName)
	if err != nil {
		return protocol.Member{}, false, newError(http.StatusBadRequest, protocol.CodeInvalidName, err.Error())
	}
	m, created, err := h.store.FindOrCreateMember(name)
	if err != nil {
		slog.Error("创建或查找成员失败", "err", err)
		return protocol.Member{}, false, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	st, existed := h.members[m.ID]
	if !existed {
		st = h.newMemberState(m)
		h.members[m.ID] = st
		// 新成员通过登录接口创建，尚无 WS 连接；广播让在线成员立即看到新人（离线）。
		h.broadcastLocked(protocol.FramePresenceChanged, h.memberView(st))
	}
	return h.memberView(st), created, nil
}

// SnapshotFor 返回指定成员的完整快照（会先处理到期求助）。
// CheckMember 校验令牌载荷对应的成员仍存在且英文名一致。
func (h *Hub) CheckMember(memberID uint, englishName string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.members[memberID]
	return st != nil && st.name == englishName
}

func (h *Hub) SnapshotFor(memberID uint) (protocol.Snapshot, *Error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	h.expireDueLocked(now)
	if h.members[memberID] == nil {
		return protocol.Snapshot{}, newError(http.StatusUnauthorized, protocol.CodeUnauthorized, "登录已过期，请重新登录")
	}
	snap, err := h.buildSnapshotLocked(memberID, now)
	if err != nil {
		slog.Error("构建快照失败", "err", err)
		return protocol.Snapshot{}, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	}
	return snap, nil
}

// ListRecentRequests 返回最近已结束求助（limit 默认 20，最大 50）。
func (h *Hub) ListRecentRequests(limit int) ([]protocol.Request, *Error) {
	if limit <= 0 {
		limit = protocol.HistoryLimit
	}
	if limit > 50 {
		limit = 50
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expireDueLocked(h.now())
	rows, err := h.store.ListRecentRequests(limit)
	if err != nil {
		slog.Error("查询历史求助失败", "err", err)
		return nil, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	}
	out := make([]protocol.Request, 0, len(rows))
	for _, row := range rows {
		out = append(out, h.requestView(row))
	}
	return out, nil
}

func (h *Hub) hasOnlineDesktopLocked() bool {
	for _, st := range h.members {
		if st.desktop != nil {
			return true
		}
	}
	return false
}

// CreateRequest 创建求助单（全员广播或点名），执行单活跃、限流与参数校验。
func (h *Hub) CreateRequest(requesterID uint, input protocol.CreateRequestInput) (protocol.Request, *Error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := h.now()
	h.expireDueLocked(now)
	if h.members[requesterID] == nil {
		return protocol.Request{}, newError(http.StatusUnauthorized, protocol.CodeUnauthorized, "登录已过期，请重新登录")
	}

	if input.Scope != protocol.ScopeAll && input.Scope != protocol.ScopeMember {
		return protocol.Request{}, newError(http.StatusBadRequest, protocol.CodeInvalidRequest, "求助范围不合法")
	}
	message, err := protocol.NormalizeMessage(input.Message)
	if err != nil {
		return protocol.Request{}, newError(http.StatusBadRequest, protocol.CodeMessageTooLong, err.Error())
	}

	if _, active, err := h.store.ActiveRequestByRequester(requesterID, now.Unix()); err != nil {
		slog.Error("查询活动求助失败", "err", err)
		return protocol.Request{}, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	} else if active {
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeActiveExists, "已有进行中的求助，请等待结束或先取消")
	}

	if !h.limiter.Allow(strconv.FormatUint(uint64(requesterID), 10)) {
		return protocol.Request{}, newError(http.StatusTooManyRequests, protocol.CodeRateLimited, "求助太频繁，请稍后再试")
	}

	targetID := uint(0)
	if input.Scope == protocol.ScopeMember {
		if input.TargetMemberID == 0 || input.TargetMemberID == requesterID {
			return protocol.Request{}, newError(http.StatusBadRequest, protocol.CodeInvalidTarget, "请选择其他成员")
		}
		if h.members[input.TargetMemberID] == nil {
			return protocol.Request{}, newError(http.StatusNotFound, protocol.CodeMemberNotFound, "成员不存在")
		}
		targetID = input.TargetMemberID
	} else if !h.hasOnlineDesktopLocked() {
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeNoOnlineMembers, "当前没有在线同事，请稍后再试")
	}

	nowUnix := now.Unix()
	row := store.DoorRequest{
		RequesterID:    requesterID,
		Scope:          string(input.Scope),
		TargetMemberID: targetID,
		Message:        message,
		Status:         string(protocol.RequestPending),
		CreatedAt:      nowUnix,
		UpdatedAt:      nowUnix,
		ExpiresAt:      now.Add(h.requestTTL).Unix(),
	}
	if err := h.store.CreateRequest(&row); err != nil {
		slog.Error("创建求助失败", "err", err)
		return protocol.Request{}, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	}
	view := h.requestView(row)
	h.broadcastLocked(protocol.FrameRequestCreated, view)
	return view, nil
}

// checkActorLocked 校验成员是否有权接单/开门，并返回成员状态。
func (h *Hub) checkActorLocked(row store.DoorRequest, actorID uint) (*memberState, *Error) {
	actor := h.members[actorID]
	if actor == nil {
		return nil, newError(http.StatusUnauthorized, protocol.CodeUnauthorized, "登录已过期，请重新登录")
	}
	if row.RequesterID == actorID {
		return nil, newError(http.StatusForbidden, protocol.CodeForbidden, "发起人不能操作自己的求助")
	}
	if protocol.RequestScope(row.Scope) == protocol.ScopeMember && row.TargetMemberID != actorID {
		return nil, newError(http.StatusForbidden, protocol.CodeForbidden, "只有被点名的成员可以操作该求助")
	}
	return actor, nil
}

func (h *Hub) getRequestLocked(id uint) (store.DoorRequest, *Error) {
	row, err := h.store.GetRequest(id)
	if err != nil {
		if store.IsNotFound(err) {
			return store.DoorRequest{}, newError(http.StatusNotFound, protocol.CodeRequestNotFound, "求助不存在")
		}
		slog.Error("查询求助失败", "err", err)
		return store.DoorRequest{}, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	}
	return row, nil
}

// AcceptRequest 接单：pending → accepted。
func (h *Hub) AcceptRequest(actorID, requestID uint) (protocol.Request, *Error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := h.now()
	h.expireDueLocked(now)
	row, apiErr := h.getRequestLocked(requestID)
	if apiErr != nil {
		return protocol.Request{}, apiErr
	}
	if _, apiErr := h.checkActorLocked(row, actorID); apiErr != nil {
		return protocol.Request{}, apiErr
	}

	status := protocol.RequestStatus(row.Status)
	switch status {
	case protocol.RequestAccepted:
		if row.AcceptedBy == actorID {
			return h.requestView(row), nil
		}
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeAlreadyAccepted, "已有其他同事接单")
	case protocol.RequestPending:
		// 继续迁移。
	default:
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeInvalidState, "求助已结束")
	}

	updated, changed, err := h.store.TransitionRequest(requestID,
		[]string{string(protocol.RequestPending)},
		map[string]any{
			"status":      string(protocol.RequestAccepted),
			"accepted_by": actorID,
			"accepted_at": now.Unix(),
		}, now.Unix())
	if err != nil {
		slog.Error("接单失败", "err", err)
		return protocol.Request{}, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	}
	if !changed {
		// 锁内理论上不会发生；按数据库最新状态返回幂等/冲突。
		latest, apiErr := h.getRequestLocked(requestID)
		if apiErr != nil {
			return protocol.Request{}, apiErr
		}
		if protocol.RequestStatus(latest.Status) == protocol.RequestAccepted && latest.AcceptedBy == actorID {
			return h.requestView(latest), nil
		}
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeAlreadyAccepted, "已有其他同事接单")
	}
	view := h.requestView(updated)
	h.broadcastLocked(protocol.FrameRequestUpdated, view)
	return view, nil
}

// OpenRequest 已开门：pending/accepted → opened；已 opened 再调用幂等返回。
func (h *Hub) OpenRequest(actorID, requestID uint) (protocol.Request, *Error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := h.now()
	h.expireDueLocked(now)
	row, apiErr := h.getRequestLocked(requestID)
	if apiErr != nil {
		return protocol.Request{}, apiErr
	}
	if _, apiErr := h.checkActorLocked(row, actorID); apiErr != nil {
		return protocol.Request{}, apiErr
	}

	status := protocol.RequestStatus(row.Status)
	if status == protocol.RequestOpened {
		return h.requestView(row), nil
	}
	if status == protocol.RequestCancelled || status == protocol.RequestExpired {
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeInvalidState, "求助已结束")
	}

	updated, changed, err := h.store.TransitionRequest(requestID,
		[]string{string(protocol.RequestPending), string(protocol.RequestAccepted)},
		map[string]any{
			"status":    string(protocol.RequestOpened),
			"opened_by": actorID,
			"opened_at": now.Unix(),
		}, now.Unix())
	if err != nil {
		slog.Error("标记已开门失败", "err", err)
		return protocol.Request{}, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	}
	if !changed {
		latest, apiErr := h.getRequestLocked(requestID)
		if apiErr != nil {
			return protocol.Request{}, apiErr
		}
		if protocol.RequestStatus(latest.Status) == protocol.RequestOpened {
			return h.requestView(latest), nil
		}
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeInvalidState, "求助已结束")
	}
	view := h.requestView(updated)
	h.broadcastLocked(protocol.FrameRequestUpdated, view)
	return view, nil
}

// CancelRequest 取消求助：仅发起人，pending/accepted → cancelled；已取消幂等。
func (h *Hub) CancelRequest(actorID, requestID uint) (protocol.Request, *Error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := h.now()
	h.expireDueLocked(now)
	if h.members[actorID] == nil {
		return protocol.Request{}, newError(http.StatusUnauthorized, protocol.CodeUnauthorized, "登录已过期，请重新登录")
	}
	row, apiErr := h.getRequestLocked(requestID)
	if apiErr != nil {
		return protocol.Request{}, apiErr
	}
	if row.RequesterID != actorID {
		return protocol.Request{}, newError(http.StatusForbidden, protocol.CodeForbidden, "只有发起人可以取消求助")
	}

	status := protocol.RequestStatus(row.Status)
	if status == protocol.RequestCancelled {
		return h.requestView(row), nil
	}
	if status == protocol.RequestOpened || status == protocol.RequestExpired {
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeInvalidState, "求助已结束")
	}

	updated, changed, err := h.store.TransitionRequest(requestID,
		[]string{string(protocol.RequestPending), string(protocol.RequestAccepted)},
		map[string]any{
			"status":       string(protocol.RequestCancelled),
			"cancelled_at": now.Unix(),
		}, now.Unix())
	if err != nil {
		slog.Error("取消求助失败", "err", err)
		return protocol.Request{}, newError(http.StatusInternalServerError, protocol.CodeInternal, "服务暂时不可用")
	}
	if !changed {
		latest, apiErr := h.getRequestLocked(requestID)
		if apiErr != nil {
			return protocol.Request{}, apiErr
		}
		if protocol.RequestStatus(latest.Status) == protocol.RequestCancelled {
			return h.requestView(latest), nil
		}
		return protocol.Request{}, newError(http.StatusConflict, protocol.CodeInvalidState, "求助已结束")
	}
	view := h.requestView(updated)
	h.broadcastLocked(protocol.FrameRequestUpdated, view)
	return view, nil
}

func (h *Hub) expireDueLocked(now time.Time) {
	due, err := h.store.ExpireDue(now.Unix())
	if err != nil {
		slog.Error("扫描到期求助失败", "err", err)
		return
	}
	for _, row := range due {
		h.broadcastLocked(protocol.FrameRequestUpdated, h.requestView(row))
	}
}

func (h *Hub) broadcastLocked(frameType string, data any) {
	h.broadcastLockedExcept(frameType, data, nil)
}

func (h *Hub) broadcastLockedExcept(frameType string, data any, except *wsClient) {
	raw, err := protocol.MarshalFrame(frameType, data)
	if err != nil {
		slog.Error("序列化广播帧失败", "type", frameType, "err", err)
		return
	}
	for c := range h.clients {
		if c == except {
			continue
		}
		if !c.send(raw) {
			// 发送队列已满（慢消费者）：关闭连接，读循环退出后会 unregister。
			c.closeNow()
		}
	}
}

func (h *Hub) sendToClient(c *wsClient, frameType string, data any) {
	raw, err := protocol.MarshalFrame(frameType, data)
	if err != nil {
		slog.Error("序列化单发帧失败", "type", frameType, "err", err)
		return
	}
	c.send(raw)
}

func (h *Hub) sendErrorToClient(c *wsClient, code, message string) {
	h.sendToClient(c, protocol.FrameError, protocol.ErrorBody{Code: code, Message: message})
}

func (h *Hub) updateClientState(c *wsClient, screenLocked bool, manual protocol.ManualStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.members[c.memberID]
	if st == nil || st.desktop == nil || st.desktop.client != c {
		return
	}
	st.desktop.screenLocked = screenLocked
	st.desktop.manual = manual
	next := computePresence(st)
	if next == st.presence {
		return
	}
	st.presence = next
	h.broadcastLocked(protocol.FramePresenceChanged, h.memberView(st))
}

func (h *Hub) unregisterClient(c *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, c)
	if c.role != protocol.ClientDesktop || c.memberID == 0 {
		return
	}
	st := h.members[c.memberID]
	if st == nil || st.desktop == nil || st.desktop.client != c {
		return
	}
	st.desktop = nil
	if st.presence != protocol.PresenceOffline {
		st.presence = protocol.PresenceOffline
		h.broadcastLocked(protocol.FramePresenceChanged, h.memberView(st))
	}
}

// registerClientLocked 把已鉴权连接加入 Hub；桌面连接会替换旧连接并更新在线状态。
// 返回需要在校外关闭的旧桌面连接（可能为 nil）。
func (h *Hub) registerClientLocked(c *wsClient, screenLocked bool, manual protocol.ManualStatus) *wsClient {
	now := h.now()
	h.expireDueLocked(now)

	st := h.members[c.memberID]
	if st == nil {
		return nil
	}

	var old *wsClient
	presenceChanged := false
	if c.role == protocol.ClientDesktop {
		if st.desktop != nil {
			old = st.desktop.client
			delete(h.clients, old)
		}
		st.desktop = &desktopSession{client: c, screenLocked: screenLocked, manual: manual}
		next := computePresence(st)
		if next != st.presence {
			st.presence = next
			presenceChanged = true
		}
	}
	h.clients[c] = struct{}{}

	snap, err := h.buildSnapshotLocked(c.memberID, now)
	if err != nil {
		slog.Error("构建连接快照失败", "err", err)
		delete(h.clients, c)
		if c.role == protocol.ClientDesktop && st.desktop != nil && st.desktop.client == c {
			st.desktop = nil
			st.presence = computePresence(st)
		}
		raw, _ := protocol.MarshalFrame(protocol.FrameError, protocol.ErrorBody{
			Code: protocol.CodeInternal, Message: "服务暂时不可用",
		})
		c.sendErrorAndClose(websocket.StatusInternalError, protocol.CodeInternal, "服务暂时不可用", raw)
		return old
	}
	if raw, err := protocol.MarshalFrame(protocol.FrameSnapshot, snap); err == nil {
		if !c.send(raw) {
			c.closeNow()
		}
	} else {
		slog.Error("序列化快照失败", "err", err)
	}
	if presenceChanged {
		// 新连接已从快照拿到自己的最新状态，不重复发给自己；其他已认证连接需要更新。
		h.broadcastLockedExcept(protocol.FramePresenceChanged, h.memberView(st), c)
	}
	return old
}

var errAuthFrameTimeout = errors.New("鉴权超时")

// ServeWS 处理 /ws 的 WebSocket 升级、首帧鉴权与后续消息循环。
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	// 鉴权使用首帧 token 而非 Cookie，不存在跨站携带凭据问题；跳过 Origin 校验以兼容
	// 本地开发代理与桌面客户端（不发送 Origin）。
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		slog.Warn("WebSocket 升级失败", "err", err)
		return
	}
	conn.SetReadLimit(protocol.MaxWSMessageBytes)

	// 注意：coder/websocket 在 Read 的 ctx 超时后会直接关闭连接而不会发送关闭帧，
	// 因此鉴权超时必须由独立计时器触发，才能先下发 error 帧再以 4001 关闭。
	type authReadResult struct {
		frame protocol.Frame
		err   error
	}
	authCh := make(chan authReadResult, 1)
	go func() {
		f, err := readFrame(r.Context(), conn)
		authCh <- authReadResult{frame: f, err: err}
	}()
	authTimer := time.NewTimer(h.authTO)
	var frame protocol.Frame
	select {
	case res := <-authCh:
		frame, err = res.frame, res.err
		authTimer.Stop()
	case <-authTimer.C:
		err = errAuthFrameTimeout
	}
	if err != nil {
		switch {
		case errors.Is(err, errAuthFrameTimeout) || errors.Is(err, context.DeadlineExceeded):
			rejectWS(conn, protocol.WSCloseAuthFailed, protocol.CodeAuthTimeout, "鉴权超时")
		case errors.Is(err, errInvalidFrame) || errors.Is(err, errFrameNotText):
			rejectWS(conn, protocol.WSCloseAuthFailed, protocol.CodeInvalidMessage, "鉴权消息格式不正确")
		default:
			// 客户端在鉴权前直接断开，无需再回写。
		}
		return
	}
	if frame.Type != protocol.FrameAuth {
		rejectWS(conn, protocol.WSCloseAuthFailed, protocol.CodeInvalidMessage, "首帧必须是 auth")
		return
	}
	var authData protocol.AuthData
	if err := frame.DecodeData(&authData); err != nil {
		rejectWS(conn, protocol.WSCloseAuthFailed, protocol.CodeInvalidMessage, "鉴权消息格式不正确")
		return
	}
	if authData.Client != protocol.ClientH5 && authData.Client != protocol.ClientDesktop {
		rejectWS(conn, protocol.WSCloseAuthFailed, protocol.CodeInvalidMessage, "连接角色不合法")
		return
	}
	manual, ok := protocol.NormalizeManualStatus(authData.ManualStatus)
	if !ok {
		rejectWS(conn, protocol.WSCloseAuthFailed, protocol.CodeInvalidMessage, "手动状态不合法")
		return
	}
	claims, err := h.auth.Verify(authData.Token)
	if err != nil {
		rejectWS(conn, protocol.WSCloseAuthFailed, protocol.CodeUnauthorized, "登录已过期，请重新登录")
		return
	}

	h.mu.Lock()
	st := h.members[claims.MemberID]
	validMember := st != nil && st.name == claims.EnglishName
	h.mu.Unlock()
	if !validMember {
		rejectWS(conn, protocol.WSCloseAuthFailed, protocol.CodeUnauthorized, "登录已过期，请重新登录")
		return
	}

	c := newWSClient(conn, authData.Client, claims.MemberID)
	h.mu.Lock()
	old := h.registerClientLocked(c, authData.ScreenLocked, manual)
	h.mu.Unlock()
	if old != nil {
		old.sendErrorAndClose(websocket.StatusCode(protocol.WSCloseReplaced), protocol.CodeReplaced, "已在其他设备登录")
	}

	defer func() {
		h.unregisterClient(c)
		c.closeWith(websocket.StatusNormalClosure, "")
	}()

	for {
		readCtx, cancelRead := context.WithTimeout(r.Context(), h.readTO)
		frame, err := readFrame(readCtx, conn)
		cancelRead()
		if err != nil {
			if errors.Is(err, errInvalidFrame) || errors.Is(err, errFrameNotText) {
				h.sendErrorToClient(c, protocol.CodeInvalidMessage, "消息格式不正确")
				continue
			}
			return
		}
		switch frame.Type {
		case protocol.FramePing:
			h.sendToClient(c, protocol.FramePong, nil)
		case protocol.FrameClientState:
			if c.role != protocol.ClientDesktop {
				h.sendErrorToClient(c, protocol.CodeInvalidMessage, "仅桌面客户端可上报状态")
				continue
			}
			var state protocol.ClientStateData
			if err := frame.DecodeData(&state); err != nil {
				h.sendErrorToClient(c, protocol.CodeInvalidMessage, "状态消息格式不正确")
				continue
			}
			stateManual, ok := protocol.NormalizeManualStatus(state.ManualStatus)
			if !ok {
				h.sendErrorToClient(c, protocol.CodeInvalidMessage, "手动状态不合法")
				continue
			}
			h.updateClientState(c, state.ScreenLocked, stateManual)
		default:
			h.sendErrorToClient(c, protocol.CodeInvalidMessage, "未知消息类型")
		}
	}
}

func rejectWS(conn *websocket.Conn, closeCode websocket.StatusCode, errCode, message string) {
	raw, err := protocol.MarshalFrame(protocol.FrameError, protocol.ErrorBody{Code: errCode, Message: message})
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = conn.Write(ctx, websocket.MessageText, raw)
		cancel()
	}
	_ = conn.Close(closeCode, errCode)
}

var (
	errFrameNotText = errors.New("WS 帧必须是文本消息")
	// errInvalidFrame 表示传输正常但帧内容不合法（非 JSON / 缺少 type 等），处理循环应回错误后继续。
	errInvalidFrame = errors.New("WS 帧格式不合法")
)

func readFrame(ctx context.Context, conn *websocket.Conn) (protocol.Frame, error) {
	typ, data, err := conn.Read(ctx)
	if err != nil {
		return protocol.Frame{}, err
	}
	if typ != websocket.MessageText {
		return protocol.Frame{}, errFrameNotText
	}
	frame, err := protocol.ParseFrame(data)
	if err != nil {
		return protocol.Frame{}, fmt.Errorf("%w: %v", errInvalidFrame, err)
	}
	return frame, nil
}

// ---- WS 连接封装：独立写协程 + 有界发送队列 ----

type outMsg struct {
	data        []byte
	closeCode   websocket.StatusCode
	closeReason string
}

type wsClient struct {
	conn     *websocket.Conn
	role     string
	memberID uint
	out      chan outMsg
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

func newWSClient(conn *websocket.Conn, role string, memberID uint) *wsClient {
	c := &wsClient{
		conn:     conn,
		role:     role,
		memberID: memberID,
		out:      make(chan outMsg, 64),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go c.writeLoop()
	return c
}

func (c *wsClient) writeLoop() {
	defer close(c.done)
	for {
		select {
		case <-c.stop:
			_ = c.conn.CloseNow()
			return
		case msg := <-c.out:
			if len(msg.data) > 0 {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				err := c.conn.Write(ctx, websocket.MessageText, msg.data)
				cancel()
				if err != nil {
					_ = c.conn.CloseNow()
					return
				}
			}
			if msg.closeCode != 0 {
				_ = c.conn.Close(msg.closeCode, msg.closeReason)
				return
			}
		}
	}
}

func (c *wsClient) send(data []byte) bool {
	select {
	case <-c.done:
		return false
	case <-c.stop:
		return false
	default:
	}
	select {
	case c.out <- outMsg{data: data}:
		return true
	case <-c.done:
		return false
	default:
		c.closeNow()
		return false
	}
}

func (c *wsClient) closeWith(code websocket.StatusCode, reason string) {
	select {
	case <-c.done:
		return
	case <-c.stop:
		return
	default:
	}
	select {
	case c.out <- outMsg{closeCode: code, closeReason: reason}:
	case <-c.done:
	default:
		c.closeNow()
	}
}

func (c *wsClient) sendErrorAndClose(code websocket.StatusCode, errCode, message string, prebuilt ...[]byte) {
	var raw []byte
	if len(prebuilt) > 0 && len(prebuilt[0]) > 0 {
		raw = prebuilt[0]
	} else {
		var err error
		raw, err = protocol.MarshalFrame(protocol.FrameError, protocol.ErrorBody{Code: errCode, Message: message})
		if err != nil {
			c.closeNow()
			return
		}
	}
	select {
	case <-c.done:
		// 写协程已退出（对端已断开等）：兜底直接关连接。
		c.closeNow()
		return
	case <-c.stop:
		return
	default:
	}
	select {
	case c.out <- outMsg{data: raw, closeCode: code, closeReason: errCode}:
	case <-c.done:
		c.closeNow()
	default:
		c.closeNow()
	}
}

func (c *wsClient) closeNow() {
	c.stopOnce.Do(func() {
		close(c.stop)
		_ = c.conn.CloseNow()
	})
}
