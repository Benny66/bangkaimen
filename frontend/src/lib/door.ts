// 帮开门桌面客户端协议镜像与展示规则。
//
// 单一真相在 Go 侧：`internal/door/controller.go`（State/Alert/ConnectionEvent/事件名）
// 与 `pkg/protocol/protocol.go`（成员、求助、状态枚举）。本文件只做同形镜像，
// 不新增业务规则；展示文案/排序尽量与手机 H5（h5/src/protocol.ts、lib/display.ts）保持一致。

export const DOOR_EVENT = {
  State: 'door:state',
  Connection: 'door:connection',
  Error: 'door:error',
} as const

export const DOOR_STATE_EVENT = DOOR_EVENT.State
export const DOOR_CONNECTION_EVENT = DOOR_EVENT.Connection
export const DOOR_ERROR_EVENT = DOOR_EVENT.Error

export const DEFAULT_SERVER_URL = 'https://door.example.com'
export const DESKTOP_RECENT_LIMIT = 10

export type Presence = 'at_desk' | 'away' | 'dnd' | 'offline'
export type ManualStatus = 'auto' | 'away' | 'dnd'
export type ConnectionState = 'disconnected' | 'connecting' | 'connected'
export type RequestScope = 'all' | 'member'
export type RequestStatus = 'pending' | 'accepted' | 'opened' | 'cancelled' | 'expired'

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

export const MANUAL_STATUS_OPTIONS: readonly { value: ManualStatus; label: string; hint: string }[] = [
  { value: 'auto', label: '自动', hint: '按锁屏情况自动判断在工位/暂离' },
  { value: 'away', label: '暂离', hint: '手动告诉同事当前暂离' },
  { value: 'dnd', label: '勿扰', hint: '不响铃、不通知、不置前窗口' },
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

export interface Alert {
  request_id: number
  requester_id: number
  requester_name: string
  requester_avatar_url: string
  scope: RequestScope
  message: string
  status: RequestStatus
  accepted_by_name?: string
  opened_by_name?: string
  accepted_by_me: boolean
  can_accept: boolean
  can_open: boolean
  ringing: boolean
  created_at: number
  expires_at: number
}

export interface DoorState {
  logged_in: boolean
  server_url: string
  english_name: string
  me: Member | null
  manual_status: ManualStatus
  screen_locked: boolean
  connection: ConnectionState
  connection_message?: string
  auth_notice?: string
  members: Member[] | null
  active_requests: DoorRequest[] | null
  recent_requests: DoorRequest[] | null
  alerts: Alert[] | null
  ringing: boolean
  notify_sound: boolean
  notify_system: boolean
  server_time: number
  request_ttl_seconds: number
}

/** mirror Go door.ConnectionEvent。 */
export interface DoorConnectionEvent {
  state: ConnectionState
  message?: string
}

/** mirror Go pkg/protocol.ErrorBody（WS 错误帧）。 */
export interface DoorErrorBody {
  code: string
  message: string
}

export function emptyDoorState(): DoorState {
  return {
    logged_in: false,
    server_url: DEFAULT_SERVER_URL,
    english_name: '',
    me: null,
    manual_status: 'auto',
    screen_locked: false,
    connection: 'disconnected',
    connection_message: '',
    auth_notice: '',
    members: [],
    active_requests: [],
    recent_requests: [],
    alerts: [],
    ringing: false,
    notify_sound: true,
    notify_system: true,
    server_time: 0,
    request_ttl_seconds: 120,
  }
}

/** 按 at_desk → away → dnd → offline 排序，同状态内按英文名升序（与 H5 一致）。 */
export function sortMembers(members: readonly Member[]): Member[] {
  const order = new Map<string, number>(PRESENCE_ORDER.map((p, i) => [p, i]))
  return [...members].sort((a, b) => {
    const pa = order.get(a.presence) ?? PRESENCE_ORDER.length
    const pb = order.get(b.presence) ?? PRESENCE_ORDER.length
    if (pa !== pb) return pa - pb
    return a.english_name.localeCompare(b.english_name, 'en')
  })
}

export function initialsOf(name: string): string {
  const trimmed = name.trim()
  if (!trimmed) return '?'
  const first = Array.from(trimmed)[0] ?? '?'
  return first.toUpperCase()
}

/** 由英文名得到稳定的兜底底色编号（0-5，对应 CSS 的 avatar-tone-*）。 */
export function avatarToneOf(name: string): number {
  let hash = 0
  for (const ch of name.toLowerCase()) {
    hash = (hash * 31 + (ch.codePointAt(0) ?? 0)) >>> 0
  }
  return hash % 6
}

function pad2(n: number): string {
  return n < 10 ? `0${n}` : String(n)
}

/** 把 Unix 秒格式化为本地时间：当天显示 HH:mm，跨天显示 MM-DD HH:mm（与 H5 一致）。 */
export function formatTime(unixSeconds: number, nowMs = Date.now()): string {
  if (!unixSeconds) return ''
  const date = new Date(unixSeconds * 1000)
  const now = new Date(nowMs)
  const sameDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate()
  const clock = `${pad2(date.getHours())}:${pad2(date.getMinutes())}`
  if (sameDay) return clock
  return `${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${clock}`
}

export function requestStatusText(req: DoorRequest | Alert): string {
  switch (req.status) {
    case 'pending':
      return '已发送，等待回应'
    case 'accepted':
      return `${req.accepted_by_name || '有人'} 正在过来`
    case 'opened':
      return `${req.opened_by_name || '有人'} 已开门`
    case 'cancelled':
      return '已取消'
    case 'expired':
      return '已超时'
    default:
      return ''
  }
}

export function requestTargetLabel(req: DoorRequest): string {
  if (req.scope === 'member') {
    return `点名 ${req.target_name || '同事'}`
  }
  return '全员'
}

/** 当前成员是否可对该活动求助点击「我来开」（与 Go 控制器 buildAlert 规则一致）。 */
export function canAcceptRequest(req: DoorRequest, meId: number): boolean {
  if (!meId || req.requester_id === meId) return false
  const permitted =
    req.scope === 'all' || (req.scope === 'member' && req.target_member_id === meId)
  if (!permitted) return false
  return req.status === 'pending' && (!req.accepted_by || req.accepted_by === meId)
}

/** 当前成员是否可对该活动求助点击「已开门」。 */
export function canOpenRequest(req: DoorRequest, meId: number): boolean {
  if (!meId || req.requester_id === meId) return false
  const permitted =
    req.scope === 'all' || (req.scope === 'member' && req.target_member_id === meId)
  if (!permitted) return false
  return req.status === 'pending' || req.status === 'accepted'
}

/** 连接状态对应的中文展示；被替换/令牌失效单独区分。 */
export function connectionText(state: DoorState): string {
  if (state.auth_notice) return state.auth_notice
  if (state.connection === 'connected') return '已连接'
  if (state.connection_message === '已在其他设备登录') return '已在其他设备登录'
  if (state.connection === 'connecting') return '连接中…'
  if (state.connection_message) return state.connection_message
  return '未连接'
}