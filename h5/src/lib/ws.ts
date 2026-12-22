// 手机 H5 的 WebSocket 客户端：首帧 auth、15 秒 ping、指数退避重连。
import {
  PROTOCOL,
  type AuthData,
  type DoorRequest,
  type ErrorBody,
  type Frame,
  type Member,
  type Snapshot,
} from '../protocol'

export type WsStatus = 'connecting' | 'connected' | 'disconnected'

export interface DoorSocketHandlers {
  onStatus(status: WsStatus): void
  onSnapshot(snapshot: Snapshot): void
  onPresenceChanged(member: Member): void
  onRequestCreated(request: DoorRequest): void
  onRequestUpdated(request: DoorRequest): void
  onUnauthorized(message: string): void
  onError(code: string, message: string): void
}

export class DoorSocket {
  private ws: WebSocket | null = null
  private token = ''
  private readonly handlers: DoorSocketHandlers
  private stopped = true
  private authorized = false
  private authFailed = false
  private attempt = 0
  private reconnectTimer: number | null = null
  private pingTimer: number | null = null
  private lastMessageAt = 0
  private status: WsStatus = 'disconnected'

  constructor(handlers: DoorSocketHandlers) {
    this.handlers = handlers
  }

  get isConnected(): boolean {
    return this.authorized && this.ws?.readyState === WebSocket.OPEN
  }

  start(token: string): void {
    this.stop()
    this.token = token
    this.stopped = false
    this.authFailed = false
    this.authorized = false
    this.attempt = 0
    this.connect()
  }

  stop(): void {
    this.stopped = true
    this.authorized = false
    this.clearReconnectTimer()
    this.clearPingTimer()
    const ws = this.ws
    this.ws = null
    if (ws) {
      ws.onopen = null
      ws.onmessage = null
      ws.onerror = null
      ws.onclose = null
      try {
        ws.close(1000, 'client stop')
      } catch {
        // 连接可能尚未建立，忽略关闭异常。
      }
    }
    this.setStatus('disconnected')
  }

  /** 回到前台或怀疑断线时立即发起一次重连（不重置正在进行的连接）。 */
  reconnectNow(): void {
    if (this.stopped) return
    if (this.ws && (this.ws.readyState === WebSocket.OPEN || this.ws.readyState === WebSocket.CONNECTING)) {
      return
    }
    this.clearReconnectTimer()
    this.attempt = 0
    this.connect()
  }

  private setStatus(next: WsStatus): void {
    if (next === this.status) return
    this.status = next
    this.handlers.onStatus(next)
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer !== null) {
      window.clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
  }

  private clearPingTimer(): void {
    if (this.pingTimer !== null) {
      window.clearInterval(this.pingTimer)
      this.pingTimer = null
    }
  }

  private connect(): void {
    if (this.stopped) return
    this.clearReconnectTimer()
    if (this.attempt === 0) this.setStatus('connecting')
    const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws'
    const url = `${scheme}://${window.location.host}/ws`

    let ws: WebSocket
    try {
      ws = new WebSocket(url)
    } catch {
      this.scheduleReconnect()
      return
    }
    this.ws = ws

    ws.onopen = () => {
      if (this.ws !== ws || this.stopped) {
        try {
          ws.close()
        } catch {
          // 忽略关闭异常。
        }
        return
      }
      const auth: AuthData = { token: this.token, client: PROTOCOL.CLIENT_H5 }
      try {
        ws.send(JSON.stringify({ type: PROTOCOL.FRAME_AUTH, data: auth }))
      } catch {
        this.scheduleReconnect()
      }
    }

    ws.onmessage = (event: MessageEvent) => {
      if (this.ws !== ws) return
      if (typeof event.data === 'string') {
        this.handleMessage(event.data)
      }
    }

    ws.onerror = () => {
      // 浏览器随后会触发 onclose，由 onclose 统一调度重连。
    }

    ws.onclose = (event: CloseEvent) => {
      if (this.ws !== ws) return
      this.ws = null
      this.authorized = false
      this.clearPingTimer()
      if (this.stopped) return
      if (event.code === PROTOCOL.WS_CLOSE_AUTH_FAILED && !this.authFailed) {
        this.authFailed = true
        this.handlers.onUnauthorized('登录已过期，请重新登录')
        return
      }
      if (this.authFailed) return
      this.scheduleReconnect()
    }
  }

  private scheduleReconnect(): void {
    if (this.stopped) return
    this.setStatus('disconnected')
    const base = Math.min(30000, 1000 * Math.pow(2, Math.min(this.attempt, 5)))
    const jitter = 0.75 + Math.random() * 0.5
    const delay = Math.round(base * jitter)
    this.attempt += 1
    this.clearReconnectTimer()
    this.reconnectTimer = window.setTimeout(() => {
      this.reconnectTimer = null
      this.connect()
    }, delay)
  }

  private startPing(): void {
    this.clearPingTimer()
    this.lastMessageAt = Date.now()
    this.pingTimer = window.setInterval(() => {
      const ws = this.ws
      if (!ws || ws.readyState !== WebSocket.OPEN || !this.authorized) return
      if (Date.now() - this.lastMessageAt >= PROTOCOL.READ_TIMEOUT_MS) {
        try {
          ws.close(4000, 'heartbeat timeout')
        } catch {
          // 忽略关闭异常。
        }
        return
      }
      try {
        ws.send(JSON.stringify({ type: PROTOCOL.FRAME_PING }))
      } catch {
        try {
          ws.close()
        } catch {
          // 忽略关闭异常。
        }
      }
    }, PROTOCOL.PING_INTERVAL_MS)
  }

  private handleMessage(raw: string): void {
    let frame: Frame
    try {
      frame = JSON.parse(raw) as Frame
    } catch {
      return
    }
    if (!frame || typeof frame.type !== 'string') return
    this.lastMessageAt = Date.now()

    switch (frame.type) {
      case PROTOCOL.FRAME_SNAPSHOT: {
        const snapshot = frame.data as Snapshot | undefined
        if (!snapshot || typeof snapshot !== 'object') return
        this.authorized = true
        this.authFailed = false
        this.attempt = 0
        this.startPing()
        this.setStatus('connected')
        this.handlers.onSnapshot(snapshot)
        break
      }
      case PROTOCOL.FRAME_PRESENCE_CHANGED: {
        const member = frame.data as Member | undefined
        if (member && typeof member.id === 'number') this.handlers.onPresenceChanged(member)
        break
      }
      case PROTOCOL.FRAME_REQUEST_CREATED: {
        const request = frame.data as DoorRequest | undefined
        if (request && typeof request.id === 'number') this.handlers.onRequestCreated(request)
        break
      }
      case PROTOCOL.FRAME_REQUEST_UPDATED: {
        const request = frame.data as DoorRequest | undefined
        if (request && typeof request.id === 'number') this.handlers.onRequestUpdated(request)
        break
      }
      case PROTOCOL.FRAME_PONG:
        break
      case PROTOCOL.FRAME_ERROR: {
        const body = (frame.data ?? {}) as Partial<ErrorBody>
        const code = typeof body.code === 'string' ? body.code : PROTOCOL.ERROR_INTERNAL
        const message = typeof body.message === 'string' ? body.message : '实时连接出现异常'
        if (code === PROTOCOL.ERROR_UNAUTHORIZED) {
          this.authFailed = true
          this.handlers.onUnauthorized(message || '登录已过期，请重新登录')
        } else if (code === PROTOCOL.ERROR_AUTH_TIMEOUT) {
          this.authFailed = true
          this.handlers.onUnauthorized('登录已过期，请重新登录')
        } else {
          this.handlers.onError(code, message)
        }
        break
      }
      default:
        break
    }
  }
}