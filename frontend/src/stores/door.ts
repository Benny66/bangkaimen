import { defineStore } from 'pinia'
import { ref } from 'vue'
import { ElMessage } from 'element-plus'
import {
  DoorAcceptRequest,
  DoorLogin,
  DoorLogout,
  DoorOpenRequest,
  DoorReconnect,
  DoorSetManualStatus,
  DoorSetNotifyPrefs,
  GetDoorState,
} from '../../bindings/bangkaimeng/app.js'
import {
  DOOR_CONNECTION_EVENT,
  DOOR_ERROR_EVENT,
  DOOR_STATE_EVENT,
  emptyDoorState,
  type DoorConnectionEvent,
  type DoorErrorBody,
  type DoorState,
  type ManualStatus,
} from '../lib/door'
import { onEvent } from '../lib/event'
import { invoke, type AppError } from '../lib/invoke'
import { logInfo, logWarn } from '../lib/log'

function normalizeState(raw: unknown): DoorState {
  const base = emptyDoorState()
  if (!raw || typeof raw !== 'object') return base
  const data = raw as Partial<DoorState>
  return {
    ...base,
    ...data,
    members: data.members ?? [],
    active_requests: data.active_requests ?? [],
    recent_requests: data.recent_requests ?? [],
    alerts: data.alerts ?? [],
  }
}

// 帮开门桌面客户端全局状态：订阅 Go 侧 door:* 事件，并把绑定调用收敛为几个动作。
// 提醒横幅在 AppShell 全局展示，因此状态放在 Pinia 而不是单个页面内。
export const useDoorStore = defineStore('door', () => {
  const state = ref<DoorState>(emptyDoorState())
  const ready = ref(false)
  const actionPending = ref<number | null>(null)
  let initialized = false

  async function refresh(): Promise<void> {
    try {
      const raw = await invoke(() => GetDoorState(), 'GetDoorState')
      state.value = normalizeState(raw)
    } catch (err) {
      logWarn('读取帮开门状态失败', err)
    }
  }

  function init(): void {
    if (initialized) return
    initialized = true

    onEvent<DoorState>(DOOR_STATE_EVENT, (payload) => {
      state.value = normalizeState(payload)
    })
    onEvent<DoorConnectionEvent>(DOOR_CONNECTION_EVENT, (payload) => {
      state.value = {
        ...state.value,
        connection: payload.state,
        connection_message: payload.message ?? '',
      }
    })
    onEvent<DoorErrorBody>(DOOR_ERROR_EVENT, (payload) => {
      const message = payload.message || '帮开门连接出现异常'
      if (payload.code === 'REPLACED') {
        ElMessage.warning(message)
      } else if (payload.code === 'UNAUTHORIZED') {
        ElMessage.error(message)
      } else {
        ElMessage.error(message)
      }
    })

    void refresh().finally(() => {
      ready.value = true
      logInfo('帮开门前端状态已初始化')
    })
  }

  // 登录错误向上抛给登录表单做内联提示，不在这里弹 Toast 重复提示。
  async function login(serverURL: string, englishName: string, password: string): Promise<void> {
    await invoke(() => DoorLogin(serverURL, englishName, password), 'DoorLogin')
    await refresh()
  }

  async function runSimple(label: string, action: () => Promise<void>): Promise<void> {
    try {
      await invoke(action, label)
    } catch (err) {
      const e = err as AppError
      ElMessage.error(e.message || '操作失败')
      logWarn(`${label} 失败`, e)
    }
    await refresh()
  }

  async function logout(): Promise<void> {
    await runSimple('DoorLogout', () => DoorLogout())
  }

  async function setManualStatus(status: ManualStatus): Promise<void> {
    await runSimple('DoorSetManualStatus', () => DoorSetManualStatus(status))
  }

  async function setNotifyPrefs(sound: boolean, system: boolean): Promise<void> {
    await runSimple('DoorSetNotifyPrefs', () => DoorSetNotifyPrefs(sound, system))
  }

  async function reconnect(): Promise<void> {
    await runSimple('DoorReconnect', () => DoorReconnect())
  }

  async function runRequestAction(id: number, label: string, action: () => Promise<void>): Promise<void> {
    actionPending.value = id
    try {
      await invoke(action, label)
    } catch (err) {
      const e = err as AppError
      // 服务端中文错误（如已被他人接单/已过期）直接 Toast，随后刷新快照。
      ElMessage.error(e.message || '操作失败')
      logWarn(`${label} 失败`, e)
    } finally {
      if (actionPending.value === id) actionPending.value = null
    }
    await refresh()
  }

  async function accept(id: number): Promise<void> {
    await runRequestAction(id, 'DoorAcceptRequest', () => DoorAcceptRequest(id))
  }

  async function open(id: number): Promise<void> {
    await runRequestAction(id, 'DoorOpenRequest', () => DoorOpenRequest(id))
  }

  return {
    state,
    ready,
    actionPending,
    init,
    refresh,
    login,
    logout,
    setManualStatus,
    setNotifyPrefs,
    reconnect,
    accept,
    open,
  }
})