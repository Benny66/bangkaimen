// REST 请求与会话存储。口令只在登录调用期间存在于内存，绝不写入 localStorage。
import {
  PROTOCOL,
  type CreateRequestInput,
  type DoorRequest,
  type LoginResponse,
  type Member,
  type RequestsResponse,
  type Snapshot,
} from '../protocol'

const TOKEN_KEY = 'bangkaimen.token'
const MEMBER_KEY = 'bangkaimen.member'

export class ApiError extends Error {
  readonly status: number
  readonly code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError
}

export function loadToken(): string {
  try {
    return window.localStorage.getItem(TOKEN_KEY) ?? ''
  } catch {
    return ''
  }
}

export function loadCachedMember(): Member | null {
  try {
    const raw = window.localStorage.getItem(MEMBER_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<Member>
    if (typeof parsed.id === 'number' && typeof parsed.english_name === 'string') {
      return {
        id: parsed.id,
        english_name: parsed.english_name,
        avatar_url: typeof parsed.avatar_url === 'string' ? parsed.avatar_url : '',
        presence: parsed.presence ?? PROTOCOL.PRESENCE_OFFLINE,
      }
    }
    return null
  } catch {
    return null
  }
}

export function saveSession(token: string, member: Member): void {
  try {
    window.localStorage.setItem(TOKEN_KEY, token)
    window.localStorage.setItem(MEMBER_KEY, JSON.stringify(member))
  } catch {
    // 无痕模式等场景 localStorage 不可用时，本次会话仍以内存中的 token 运行。
  }
}

export function clearSession(): void {
  try {
    window.localStorage.removeItem(TOKEN_KEY)
    window.localStorage.removeItem(MEMBER_KEY)
  } catch {
    // 忽略存储异常。
  }
}

function fallbackMessage(status: number): string {
  switch (status) {
    case 401:
      return '登录已过期，请重新登录'
    case 413:
      return '请求内容过大'
    case 429:
      return '操作过于频繁，请稍后再试'
    default:
      return `请求失败（${status}）`
  }
}

async function request<T>(
  method: string,
  path: string,
  token?: string,
  body?: unknown,
): Promise<T> {
  const headers: Record<string, string> = {}
  if (token) headers.Authorization = `Bearer ${token}`
  if (body !== undefined) headers['Content-Type'] = 'application/json'

  let response: Response
  try {
    response = await fetch(path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      cache: 'no-store',
    })
  } catch {
    throw new ApiError(0, 'NETWORK', '网络连接失败，请检查网络后重试')
  }

  let text = ''
  try {
    text = await response.text()
  } catch {
    text = ''
  }
  let parsed: unknown = null
  if (text) {
    try {
      parsed = JSON.parse(text)
    } catch {
      parsed = null
    }
  }

  if (!response.ok) {
    const errorBody = (parsed as { error?: { code?: string; message?: string } } | null)?.error
    const code = errorBody?.code || 'INTERNAL'
    const message =
      (errorBody?.message && String(errorBody.message).trim()) || fallbackMessage(response.status)
    throw new ApiError(response.status, code, message)
  }
  return parsed as T
}

export const api = {
  login(englishName: string, password: string): Promise<LoginResponse> {
    return request<LoginResponse>('POST', '/api/auth/login', undefined, {
      english_name: englishName,
      password,
    })
  },

  snapshot(token: string): Promise<Snapshot> {
    return request<Snapshot>('GET', '/api/snapshot', token)
  },

  listRequests(token: string, limit = PROTOCOL.HISTORY_LIMIT): Promise<RequestsResponse> {
    return request<RequestsResponse>(
      'GET',
      `/api/requests?limit=${encodeURIComponent(String(limit))}`,
      token,
    )
  },

  createRequest(token: string, input: CreateRequestInput): Promise<DoorRequest> {
    return request<DoorRequest>('POST', '/api/requests', token, input)
  },

  cancelRequest(token: string, requestId: number): Promise<DoorRequest> {
    return request<DoorRequest>('POST', `/api/requests/${requestId}/cancel`, token)
  },
}