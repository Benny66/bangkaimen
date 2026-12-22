// 展示层工具：状态文案、排序、头像兜底色、时间格式与轻量交互辅助。
import {
  PRESENCE_ORDER,
  type DoorRequest,
  type Member,
} from '../protocol'

/** 求助状态文案；进行中卡片与历史记录共用同一套口径。 */
export function requestStatusText(req: DoorRequest, forActiveCard = false): string {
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
      return forActiveCard ? '已超时，可重新发送' : '已超时'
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

export function requestSummary(req: DoorRequest): string {
  if (req.scope === 'member') {
    return `→ ${req.target_name || '同事'}`
  }
  return '→ 全员'
}

/** 按 at_desk → away → dnd → offline 排序，同状态内按英文名升序。 */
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

/** 由英文名得到稳定的兜底底色编号（0-5，对应 CSS 中的 avatar-tone-*）。 */
export function avatarToneOf(name: string): number {
  let hash = 0
  for (const ch of name.toLowerCase()) {
    hash = (hash * 31 + ch.codePointAt(0)!) >>> 0
  }
  return hash % 6
}

export function runeLength(text: string): number {
  return Array.from(text).length
}

export function truncateRunes(text: string, max: number): string {
  const list = Array.from(text)
  return list.length <= max ? text : list.slice(0, max).join('')
}

function pad2(n: number): string {
  return n < 10 ? `0${n}` : String(n)
}

/** 把 Unix 秒格式化为本地时间：当天显示 HH:mm，跨天显示 MM-DD HH:mm。 */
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

/** 支持时触发震动（iOS Safari 等不支持时静默跳过）。 */
export function vibrate(pattern: number | number[]): void {
  try {
    if (typeof navigator !== 'undefined' && typeof navigator.vibrate === 'function') {
      navigator.vibrate(pattern)
    }
  } catch {
    // 忽略不支持或被权限拒绝的情况。
  }
}