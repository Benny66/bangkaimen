package protocol

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// TestH5ProtocolMirror 校验 h5/src/protocol.ts 的 PROTOCOL 区块与 Go 侧协议常量逐项一致。
//
// 护栏要求：解析不到任何键值时必须失败（避免写法变更后护栏静默通过）；
// 若解析结果为空，请同步更新本测试的正则规则。
func TestH5ProtocolMirror(t *testing.T) {
	path := filepath.Join("..", "..", "h5", "src", "protocol.ts")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 H5 协议镜像失败（%s）: %v", path, err)
	}

	blockStart := regexp.MustCompile(`(?m)^export const PROTOCOL = \{`)
	loc := blockStart.FindIndex(src)
	if loc == nil {
		t.Fatal("H5 协议镜像中未找到 `export const PROTOCOL = {` 区块，写法可能已变更，请同步更新护栏解析规则")
	}
	rest := src[loc[1]:]
	blockEnd := regexp.MustCompile(`(?m)^\} as const`)
	endLoc := blockEnd.FindIndex(rest)
	if endLoc == nil {
		t.Fatal("H5 协议镜像中未找到 `} as const` 结束标记，写法可能已变更，请同步更新护栏解析规则")
	}
	block := string(rest[:endLoc[0]])

	entryPattern := regexp.MustCompile(`(?m)^\s*([A-Z0-9_]+)\s*:\s*(?:'([^']*)'|(-?\d+))\s*,?\s*$`)
	matches := entryPattern.FindAllStringSubmatch(block, -1)
	if len(matches) == 0 {
		t.Fatal("H5 协议镜像解析到 0 个键值，写法可能已变更，请同步更新护栏解析规则")
	}

	got := make(map[string]any, len(matches))
	for _, m := range matches {
		key := m[1]
		if m[2] != "" || (m[2] == "" && m[3] == "") {
			got[key] = m[2]
			continue
		}
		n, err := strconv.ParseInt(m[3], 10, 64)
		if err != nil {
			t.Fatalf("解析镜像键 %s 的数字失败: %v", key, err)
		}
		got[key] = n
	}

	want := map[string]any{
		// 时间 / 限流 / 大小常量
		"AUTH_TIMEOUT_MS":             AuthTimeout.Milliseconds(),
		"PING_INTERVAL_MS":            PingInterval.Milliseconds(),
		"READ_TIMEOUT_MS":             ReadTimeout.Milliseconds(),
		"DEFAULT_REQUEST_TTL_SECONDS": int64(DefaultRequestTTL / time.Second),
		"MIN_REQUEST_TTL_SECONDS":     int64(MinRequestTTL / time.Second),
		"MAX_REQUEST_TTL_SECONDS":     int64(MaxRequestTTL / time.Second),
		"DEFAULT_SESSION_TTL_HOURS":   int64(DefaultSessionTTL / time.Hour),
		"RETENTION_DAYS":              int64(RetentionPeriod / (24 * time.Hour)),
		"HISTORY_LIMIT":               int64(HistoryLimit),
		"H5_RECENT_LIMIT":             int64(H5RecentLimit),
		"LOGIN_RATE_LIMIT":            int64(LoginRateLimit),
		"LOGIN_RATE_WINDOW_SECONDS":   int64(LoginRateWindow / time.Second),
		"REQUEST_RATE_LIMIT":          int64(RequestRateLimit),
		"REQUEST_RATE_WINDOW_SECONDS": int64(RequestRateWindow / time.Second),
		"MAX_MESSAGE_RUNES":           int64(MaxMessageRunes),
		"MAX_JSON_BODY_BYTES":         int64(MaxJSONBodyBytes),
		"MAX_WS_MESSAGE_BYTES":        int64(MaxWSMessageBytes),
		"WS_CLOSE_AUTH_FAILED":        int64(WSCloseAuthFailed),
		"WS_CLOSE_REPLACED":           int64(WSCloseReplaced),
		"WS_CLOSE_MESSAGE_TOO_LARGE":  int64(WSCloseMessageLarge),

		// 连接角色
		"CLIENT_H5":      ClientH5,
		"CLIENT_DESKTOP": ClientDesktop,

		// 在线状态
		"PRESENCE_AT_DESK": string(PresenceAtDesk),
		"PRESENCE_AWAY":    string(PresenceAway),
		"PRESENCE_DND":     string(PresenceDND),
		"PRESENCE_OFFLINE": string(PresenceOffline),

		// 手动状态
		"MANUAL_AUTO": string(ManualAuto),
		"MANUAL_AWAY": string(ManualAway),
		"MANUAL_DND":  string(ManualDND),

		// 求助范围与状态
		"SCOPE_ALL":        string(ScopeAll),
		"SCOPE_MEMBER":     string(ScopeMember),
		"STATUS_PENDING":   string(RequestPending),
		"STATUS_ACCEPTED":  string(RequestAccepted),
		"STATUS_OPENED":    string(RequestOpened),
		"STATUS_CANCELLED": string(RequestCancelled),
		"STATUS_EXPIRED":   string(RequestExpired),

		// WebSocket 帧类型
		"FRAME_AUTH":             FrameAuth,
		"FRAME_CLIENT_STATE":     FrameClientState,
		"FRAME_PING":             FramePing,
		"FRAME_PONG":             FramePong,
		"FRAME_SNAPSHOT":         FrameSnapshot,
		"FRAME_PRESENCE_CHANGED": FramePresenceChanged,
		"FRAME_REQUEST_CREATED":  FrameRequestCreated,
		"FRAME_REQUEST_UPDATED":  FrameRequestUpdated,
		"FRAME_ERROR":            FrameError,

		// 业务错误码
		"ERROR_INVALID_REQUEST":       CodeInvalidRequest,
		"ERROR_INVALID_NAME":          CodeInvalidName,
		"ERROR_INVALID_TARGET":        CodeInvalidTarget,
		"ERROR_MESSAGE_TOO_LONG":      CodeMessageTooLong,
		"ERROR_INVALID_CREDENTIALS":   CodeInvalidCredentials,
		"ERROR_UNAUTHORIZED":          CodeUnauthorized,
		"ERROR_FORBIDDEN":             CodeForbidden,
		"ERROR_MEMBER_NOT_FOUND":      CodeMemberNotFound,
		"ERROR_REQUEST_NOT_FOUND":     CodeRequestNotFound,
		"ERROR_ACTIVE_REQUEST_EXISTS": CodeActiveExists,
		"ERROR_NO_ONLINE_MEMBERS":     CodeNoOnlineMembers,
		"ERROR_ALREADY_ACCEPTED":      CodeAlreadyAccepted,
		"ERROR_INVALID_STATE":         CodeInvalidState,
		"ERROR_PAYLOAD_TOO_LARGE":     CodePayloadTooLarge,
		"ERROR_RATE_LIMITED":          CodeRateLimited,
		"ERROR_INTERNAL":              CodeInternal,
		"ERROR_AUTH_TIMEOUT":          CodeAuthTimeout,
		"ERROR_INVALID_MESSAGE":       CodeInvalidMessage,
		"ERROR_REPLACED":              CodeReplaced,

		// 默认值
		"DEFAULT_REQUEST_TEXT": DefaultRequestText,
		"DEFAULT_AVATAR_BASE":  DefaultAvatarBase,
		"DEFAULT_AVATAR_EXT":   DefaultAvatarExt,
		"DEFAULT_SERVER_URL":   DefaultServerURL,
	}

	for key, wantVal := range want {
		gotVal, ok := got[key]
		if !ok {
			t.Errorf("H5 协议镜像缺少键 %s（应为 %v）", key, wantVal)
			continue
		}
		if !reflect.DeepEqual(gotVal, wantVal) {
			t.Errorf("H5 协议镜像键 %s = %v，与 Go 常量的 %v 不一致", key, gotVal, wantVal)
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("H5 协议镜像存在未在 Go 协议常量中登记的多余键 %s", key)
		}
	}
}
