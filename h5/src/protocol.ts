// 帮开门手机 H5 协议镜像。
//
// 唯一的协议真相在 Go 的 pkg/protocol/protocol.go；本文件只做类型、枚举与常量的镜像，
// 由 pkg/protocol/mirror_test.go 校验 PROTOCOL 区块的键值，禁止在这里私自新增业务规则。

export const PROTOCOL = {
  // 时间 / 限流 / 大小常量
  AUTH_TIMEOUT_MS: 5000,
  PING_INTERVAL_MS: 15000,
  READ_TIMEOUT_MS: 45000,
  DEFAULT_REQUEST_TTL_SECONDS: 120,
  MIN_REQUEST_TTL_SECONDS: 30,
  MAX_REQUEST_TTL_SECONDS: 600,
  DEFAULT_SESSION_TTL_HOURS: 720,
  RETENTION_DAYS: 7,
  HISTORY_LIMIT: 20,
  H5_RECENT_LIMIT: 10,
  LOGIN_RATE_LIMIT: 10,
  LOGIN_RATE_WINDOW_SECONDS: 60,
  REQUEST_RATE_LIMIT: 5,
  REQUEST_RATE_WINDOW_SECONDS: 60,
  MAX_MESSAGE_RUNES: 80,
  MAX_JSON_BODY_BYTES: 65536,
  MAX_WS_MESSAGE_BYTES: 16384,
  WS_CLOSE_AUTH_FAILED: 4001,
  WS_CLOSE_REPLACED: 4002,
  WS_CLOSE_MESSAGE_TOO_LARGE: 1009,

  // 连接角色
  CLIENT_H5: 'h5',
  CLIENT_DESKTOP: 'desktop',

  // 在线状态
  PRESENCE_AT_DESK: 'at_desk',
  PRESENCE_AWAY: 'away',
  PRESENCE_DND: 'dnd',
  PRESENCE_OFFLINE: 'offline',

  // 手动状态（桌面端）
  MANUAL_AUTO: 'auto',
  MANUAL_AWAY: 'away',
  MANUAL_DND: 'dnd',

  // 求助范围
  SCOPE_ALL: 'all',
  SCOPE_MEMBER: 'member',

  // 求助单状态
  STATUS_PENDING: 'pending',
  STATUS_ACCEPTED: 'accepted',
  STATUS_OPENED: 'opened',
  STATUS_CANCELLED: 'cancelled',
  STATUS_EXPIRED: 'expired',

  // WebSocket 帧类型
  FRAME_AUTH: 'auth',
  FRAME_CLIENT_STATE: 'client_state',
  FRAME_PING: 'ping',
  FRAME_PONG: 'pong',
  FRAME_SNAPSHOT: 'snapshot',
  FRAME_PRESENCE_CHANGED: 'presence.changed',
  FRAME_REQUEST_CREATED: 'request.created',
  FRAME_REQUEST_UPDATED: 'request.updated',
  FRAME_ERROR: 'error',

  // 业务错误码
  ERROR_INVALID_REQUEST: 'INVALID_REQUEST',
  ERROR_INVALID_NAME: 'INVALID_NAME',
  ERROR_INVALID_TARGET: 'INVALID_TARGET',
  ERROR_MESSAGE_TOO_LONG: 'MESSAGE_TOO_LONG',
  ERROR_INVALID_CREDENTIALS: 'INVALID_CREDENTIALS',
  ERROR_UNAUTHORIZED: 'UNAUTHORIZED',
  ERROR_FORBIDDEN: 'FORBIDDEN',
  ERROR_MEMBER_NOT_FOUND: 'MEMBER_NOT_FOUND',
  ERROR_REQUEST_NOT_FOUND: 'REQUEST_NOT_FOUND',
  ERROR_ACTIVE_REQUEST_EXISTS: 'ACTIVE_REQUEST_EXISTS',
  ERROR_NO_ONLINE_MEMBERS: 'NO_ONLINE_MEMBERS',
  ERROR_ALREADY_ACCEPTED: 'ALREADY_ACCEPTED',
  ERROR_INVALID_STATE: 'INVALID_STATE',
  ERROR_PAYLOAD_TOO_LARGE: 'PAYLOAD_TOO_LARGE',
  ERROR_RATE_LIMITED: 'RATE_LIMITED',
  ERROR_INTERNAL: 'INTERNAL',
  ERROR_AUTH_TIMEOUT: 'AUTH_TIMEOUT',
  ERROR_INVALID_MESSAGE: 'INVALID_MESSAGE',
  ERROR_REPLACED: 'REPLACED',

  // 默认值
  DEFAULT_REQUEST_TEXT: '我在门外，帮我开一下门',
  DEFAULT_AVATAR_BASE: '/avatars/',
  DEFAULT_AVATAR_EXT: 'png',
  DEFAULT_SERVER_URL: 'https://door.example.com',
} as const

export type ClientRole = (typeof PROTOCOL)['CLIENT_H5' | 'CLIENT_DESKTOP']
export type Presence = 'at_desk' | 'away' | 'dnd' | 'offline'
export type ManualStatus = 'auto' | 'away' | 'dnd'
export type RequestScope = 'all' | 'member'
export type RequestStatus = 'pending' | 'accepted' | 'opened' | 'cancelled' | 'expired'
export type FrameType =
  | 'auth'
  | 'client_state'
  | 'ping'
  | 'pong'
  | 'snapshot'
  | 'presence.changed'
  | 'request.created'
  | 'request.updated'
  | 'error'

export const PRESENCE_ORDER: readonly Presence[] = ['at_desk', 'away', 'dnd', 'offline']

export const PRESENCE_TEXT: Record<Presence, string> = {
  at_desk: '可能在工位',
  away: '暂离',
  dnd: '勿扰',
  offline: '离线',
}

export const PRESENCE_DETAIL: Record<Presence, string> = {
  at_desk: '桌面在线且未锁屏',
  away: '暂离或锁屏',
  dnd: '已开启勿扰',
  offline: '桌面客户端未连接',
}

export const REQUEST_MESSAGE_PRESETS: readonly string[] = [
  PROTOCOL.DEFAULT_REQUEST_TEXT,
  '帮我开下门，谢谢',
  '到门口了，麻烦开下门',
]

export interface Member {
  id: number
  english_name: string
  avatar_url: string
  presence: Presence
}

export interface DoorRequest {
  id: number
  requester_id: number
  requester_name: string
  requester_avatar_url: string
  scope: RequestScope
  target_member_id?: number
  target_name?: string
  target_avatar_url?: string
  message: string
  status: RequestStatus
  accepted_by?: number
  accepted_by_name?: string
  accepted_at?: number
  opened_by?: number
  opened_by_name?: string
  opened_at?: number
  cancelled_at?: number
  expired_at?: number
  created_at: number
  expires_at: number
}

export interface Snapshot {
  me: Member
  members: Member[]
  active_requests: DoorRequest[]
  recent_requests: DoorRequest[]
  server_time: number
  request_ttl_seconds: number
}

export interface LoginRequest {
  english_name: string
  password: string
}

export interface LoginResponse {
  token: string
  expires_at: number
  member: Member
}

export interface CreateRequestInput {
  scope: RequestScope
  target_member_id?: number
  message?: string
}

export interface ErrorBody {
  code: string
  message: string
}

export interface ErrorResponse {
  error: ErrorBody
}

export interface Frame<T = unknown> {
  type: FrameType | string
  data?: T
}

export interface AuthData {
  token: string
  client: ClientRole
  screen_locked?: boolean
  manual_status?: ManualStatus
}

export interface RequestsResponse {
  requests: DoorRequest[]
}