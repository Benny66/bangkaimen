// Package protocol 是帮开门三端（服务端、手机 H5、桌面客户端）共享的协议唯一真相。
//
// 约定：
//   - 枚举值与前端镜像（h5/src/protocol.ts、frontend/src/lib/door.ts）保持一致；
//   - JSON 字段统一 snake_case；
//   - 时间戳统一使用 Unix 秒（int64）。
package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// 连接角色（WS 首帧 auth 的 client 字段）。
const (
	ClientH5      = "h5"
	ClientDesktop = "desktop"
)

// Presence 是成员对外的在线状态，由服务端根据桌面连接、锁屏与手动状态聚合。
type Presence string

const (
	PresenceAtDesk  Presence = "at_desk"
	PresenceAway    Presence = "away"
	PresenceDND     Presence = "dnd"
	PresenceOffline Presence = "offline"
)

// ManualStatus 是成员在桌面客户端手动选择的状态。
type ManualStatus string

const (
	ManualAuto ManualStatus = "auto"
	ManualAway ManualStatus = "away"
	ManualDND  ManualStatus = "dnd"
)

// Valid 报告手动状态取值是否合法。
func (m ManualStatus) Valid() bool {
	return m == ManualAuto || m == ManualAway || m == ManualDND
}

// NormalizeManualStatus 把空值规范为 auto；非法值返回 false。
func NormalizeManualStatus(m ManualStatus) (ManualStatus, bool) {
	if m == "" {
		return ManualAuto, true
	}
	if m.Valid() {
		return m, true
	}
	return "", false
}

// RequestScope 是求助范围：全员广播或点名单个成员。
type RequestScope string

const (
	ScopeAll    RequestScope = "all"
	ScopeMember RequestScope = "member"
)

// RequestStatus 是求助单状态。
type RequestStatus string

const (
	RequestPending   RequestStatus = "pending"
	RequestAccepted  RequestStatus = "accepted"
	RequestOpened    RequestStatus = "opened"
	RequestCancelled RequestStatus = "cancelled"
	RequestExpired   RequestStatus = "expired"
)

// IsTerminal 报告求助单是否已结束（不可再变更）。
func (s RequestStatus) IsTerminal() bool {
	return s == RequestOpened || s == RequestCancelled || s == RequestExpired
}

// WebSocket 帧类型（帧结构固定为 {"type":"...","data":{...}}）。
const (
	FrameAuth            = "auth"
	FrameClientState     = "client_state"
	FramePing            = "ping"
	FramePong            = "pong"
	FrameSnapshot        = "snapshot"
	FramePresenceChanged = "presence.changed"
	FrameRequestCreated  = "request.created"
	FrameRequestUpdated  = "request.updated"
	FrameError           = "error"
)

// REST 与 WebSocket 错误码（HTTP 状态码与业务码分开，业务码大写蛇形）。
const (
	CodeInvalidRequest     = "INVALID_REQUEST"
	CodeInvalidName        = "INVALID_NAME"
	CodeInvalidTarget      = "INVALID_TARGET"
	CodeMessageTooLong     = "MESSAGE_TOO_LONG"
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	CodeUnauthorized       = "UNAUTHORIZED"
	CodeForbidden          = "FORBIDDEN"
	CodeMemberNotFound     = "MEMBER_NOT_FOUND"
	CodeRequestNotFound    = "REQUEST_NOT_FOUND"
	CodeActiveExists       = "ACTIVE_REQUEST_EXISTS"
	CodeNoOnlineMembers    = "NO_ONLINE_MEMBERS"
	CodeAlreadyAccepted    = "ALREADY_ACCEPTED"
	CodeInvalidState       = "INVALID_STATE"
	CodePayloadTooLarge    = "PAYLOAD_TOO_LARGE"
	CodeRateLimited        = "RATE_LIMITED"
	CodeInternal           = "INTERNAL"

	// 以下仅用于 WebSocket 错误帧。
	CodeAuthTimeout    = "AUTH_TIMEOUT"
	CodeInvalidMessage = "INVALID_MESSAGE"
	CodeReplaced       = "REPLACED"
)

// 协议层常量（三端必须一致）。
const (
	AuthTimeout         = 5 * time.Second
	PingInterval        = 15 * time.Second
	ReadTimeout         = 45 * time.Second
	DefaultRequestTTL   = 120 * time.Second
	MinRequestTTL       = 30 * time.Second
	MaxRequestTTL       = 600 * time.Second
	DefaultSessionTTL   = 720 * time.Hour
	RetentionPeriod     = 7 * 24 * time.Hour
	HistoryLimit        = 20
	H5RecentLimit       = 10
	LoginRateLimit      = 10
	LoginRateWindow     = time.Minute
	RequestRateLimit    = 5
	RequestRateWindow   = time.Minute
	MaxMessageRunes     = 80
	MaxJSONBodyBytes    = 64 << 10
	MaxWSMessageBytes   = 16 << 10
	DefaultRequestText  = "我在门外，帮我开一下门"
	DefaultAvatarBase   = "/avatars/"
	DefaultAvatarExt    = "png"
	DefaultServerURL    = "https://door.example.com"
	RequestTTLSeconds   = int(DefaultRequestTTL / time.Second)
	WSCloseAuthFailed   = 4001
	WSCloseReplaced     = 4002
	WSCloseMessageLarge = 1009
)

// Member 是成员对外展示信息（不含令牌等敏感字段）。
type Member struct {
	ID          uint     `json:"id"`
	EnglishName string   `json:"english_name"`
	AvatarURL   string   `json:"avatar_url"`
	Presence    Presence `json:"presence"`
}

// Request 是求助单对外展示信息。
type Request struct {
	ID                 uint          `json:"id"`
	RequesterID        uint          `json:"requester_id"`
	RequesterName      string        `json:"requester_name"`
	RequesterAvatarURL string        `json:"requester_avatar_url"`
	Scope              RequestScope  `json:"scope"`
	TargetMemberID     uint          `json:"target_member_id,omitempty"`
	TargetName         string        `json:"target_name,omitempty"`
	TargetAvatarURL    string        `json:"target_avatar_url,omitempty"`
	Message            string        `json:"message"`
	Status             RequestStatus `json:"status"`
	AcceptedBy         uint          `json:"accepted_by,omitempty"`
	AcceptedByName     string        `json:"accepted_by_name,omitempty"`
	AcceptedAt         int64         `json:"accepted_at,omitempty"`
	OpenedBy           uint          `json:"opened_by,omitempty"`
	OpenedByName       string        `json:"opened_by_name,omitempty"`
	OpenedAt           int64         `json:"opened_at,omitempty"`
	CancelledAt        int64         `json:"cancelled_at,omitempty"`
	ExpiredAt          int64         `json:"expired_at,omitempty"`
	CreatedAt          int64         `json:"created_at"`
	ExpiresAt          int64         `json:"expires_at"`
}

// Snapshot 是鉴权成功后下发的完整状态，也是 H5/客户端重连后的恢复依据。
type Snapshot struct {
	Me                Member    `json:"me"`
	Members           []Member  `json:"members"`
	ActiveRequests    []Request `json:"active_requests"`
	RecentRequests    []Request `json:"recent_requests"`
	ServerTime        int64     `json:"server_time"`
	RequestTTLSeconds int       `json:"request_ttl_seconds"`
}

// LoginRequest 是 POST /api/auth/login 的请求体。
type LoginRequest struct {
	EnglishName string `json:"english_name"`
	Password    string `json:"password"`
}

// LoginResponse 是登录成功响应。
type LoginResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	Member    Member `json:"member"`
}

// CreateRequestInput 是 POST /api/requests 的请求体。
type CreateRequestInput struct {
	Scope          RequestScope `json:"scope"`
	TargetMemberID uint         `json:"target_member_id"`
	Message        string       `json:"message"`
}

// ErrorBody 是统一错误信封中的错误对象。
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResponse 是 REST 失败响应的统一结构。
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// Frame 是 WebSocket 帧的统一结构。
type Frame struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// AuthData 是 WS 首帧 auth 的载荷。
type AuthData struct {
	Token        string       `json:"token"`
	Client       string       `json:"client"`
	ScreenLocked bool         `json:"screen_locked,omitempty"`
	ManualStatus ManualStatus `json:"manual_status,omitempty"`
}

// ClientStateData 是桌面客户端上报锁屏/手动状态的载荷。
type ClientStateData struct {
	ScreenLocked bool         `json:"screen_locked"`
	ManualStatus ManualStatus `json:"manual_status"`
}

// MarshalFrame 序列化一个 WS 帧；data 为 nil 时不带 data 字段。
func MarshalFrame(frameType string, data any) ([]byte, error) {
	frame := Frame{Type: frameType}
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return nil, fmt.Errorf("序列化 WS 载荷失败: %w", err)
		}
		frame.Data = raw
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return nil, fmt.Errorf("序列化 WS 帧失败: %w", err)
	}
	return raw, nil
}

// ParseFrame 解析 WS 帧并要求 type 非空。
func ParseFrame(raw []byte) (Frame, error) {
	var frame Frame
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&frame); err != nil {
		return Frame{}, fmt.Errorf("解析 WS 帧失败: %w", err)
	}
	if strings.TrimSpace(frame.Type) == "" {
		return Frame{}, errors.New("WS 帧缺少 type")
	}
	return frame, nil
}

// DecodeData 把帧的 data 解到目标结构；data 为空返回 nil。
func (f Frame) DecodeData(dst any) error {
	if len(f.Data) == 0 || bytes.Equal(f.Data, []byte("null")) {
		return nil
	}
	if err := json.Unmarshal(f.Data, dst); err != nil {
		return fmt.Errorf("解析 WS 帧载荷失败: %w", err)
	}
	return nil
}

var englishNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,23}$`)

// ErrInvalidEnglishName 表示英文名不符合规则。
var ErrInvalidEnglishName = errors.New("英文名需为 2-24 位字母、数字、- 或 _，且以字母开头")

// NormalizeEnglishName 规范并校验英文名：去首尾空白、转小写，再按 ASCII 规则校验。
func NormalizeEnglishName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if !englishNamePattern.MatchString(name) {
		return "", ErrInvalidEnglishName
	}
	return name, nil
}

// ErrMessageTooLong 表示求助消息超过长度上限。
var ErrMessageTooLong = errors.New("求助消息最多 80 个字")

// NormalizeMessage 去首尾空白；空值使用默认文案；按字符数限制最长 80。
func NormalizeMessage(raw string) (string, error) {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return DefaultRequestText, nil
	}
	if utf8.RuneCountInString(msg) > MaxMessageRunes {
		return "", ErrMessageTooLong
	}
	return msg, nil
}

var avatarExtPattern = regexp.MustCompile(`^[a-z0-9]{1,5}$`)

// NormalizeAvatarExt 规范头像扩展名（不带点、小写）；空值回退 png。
func NormalizeAvatarExt(raw string) (string, error) {
	ext := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), ".")))
	if ext == "" {
		return DefaultAvatarExt, nil
	}
	if !avatarExtPattern.MatchString(ext) {
		return "", errors.New("头像扩展名仅支持 1-5 位小写字母或数字")
	}
	return ext, nil
}

// NormalizeAvatarBase 规范头像基础路径。
// 相对路径必须以 / 开头并以 / 结尾；绝对地址只接受 http/https，且不得带查询串或片段。
func NormalizeAvatarBase(raw string) (string, error) {
	base := strings.TrimSpace(raw)
	if base == "" {
		return DefaultAvatarBase, nil
	}
	if strings.Contains(base, "://") {
		u, err := url.Parse(base)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", errors.New("头像基础地址必须是 http/https 绝对地址或 / 开头的相对路径")
		}
		if u.RawQuery != "" || u.Fragment != "" {
			return "", errors.New("头像基础地址不能带查询串或片段")
		}
		if strings.Contains(u.Path, "..") {
			return "", errors.New("头像基础地址不能包含 ..")
		}
		if !strings.HasSuffix(u.Path, "/") {
			u.Path += "/"
		}
		return u.String(), nil
	}
	if strings.ContainsAny(base, "?#\\") || strings.Contains(base, "..") {
		return "", errors.New("头像基础路径不能包含 ..、?、# 或反斜杠")
	}
	if !strings.HasPrefix(base, "/") {
		base = "/" + base
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	return base, nil
}

// AvatarURL 按「基础路径 + 规范化英文名 + 扩展名」拼接头像地址。
// 调用前通常已通过 NormalizeAvatarBase / NormalizeAvatarExt 校验；此处对空值与斜杠做容错。
func AvatarURL(base, englishName, ext string) string {
	b := strings.TrimSpace(base)
	if b == "" {
		b = DefaultAvatarBase
	}
	if !strings.HasSuffix(b, "/") {
		b += "/"
	}
	e := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ext), ".")))
	if e == "" {
		e = DefaultAvatarExt
	}
	name := strings.ToLower(strings.TrimSpace(englishName))
	return b + url.PathEscape(name) + "." + e
}
