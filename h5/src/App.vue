<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import logoUrl from './assets/logo.svg'
import AvatarImage from './components/AvatarImage.vue'
import LoginView from './components/LoginView.vue'
import MemberList from './components/MemberList.vue'
import RequestCard from './components/RequestCard.vue'
import {
  api,
  clearSession,
  isApiError,
  loadCachedMember,
  loadToken,
  saveSession,
} from './lib/api'
import {
  formatTime,
  requestStatusText,
  runeLength,
  sortMembers,
  truncateRunes,
  vibrate,
} from './lib/display'
import { DoorSocket, type WsStatus } from './lib/ws'
import {
  PROTOCOL,
  REQUEST_MESSAGE_PRESETS,
  type CreateRequestInput,
  type DoorRequest,
  type Member,
  type Snapshot,
} from './protocol'

type View = 'booting' | 'login' | 'main'
type NoticeKind = 'info' | 'error'

const view = ref<View>('booting')
const bootError = ref('')

const token = ref(loadToken())
const me = ref<Member | null>(loadCachedMember())
const snapshot = ref<Snapshot | null>(null)

const loginLoading = ref(false)
const loginNotice = ref('')
const loginError = ref('')

const wsStatus = ref<WsStatus>('disconnected')
const creating = ref(false)
const cancelling = ref(false)
const confirmTarget = ref<Member | null>(null)

const messageText = ref<string>(PROTOCOL.DEFAULT_REQUEST_TEXT)
const limitWarned = ref(false)

const actionNotice = ref('')
const actionNoticeKind = ref<NoticeKind>('info')
let actionNoticeTimer: number | null = null

const nowMs = ref(Date.now())
const clockOffsetMs = ref(0)
let tickTimer: number | null = null
const expiredCheckId = ref(0)

function applySnapshot(snap: Snapshot): void {
  snapshot.value = {
    ...snap,
    members: snap.members ? [...snap.members] : [],
    active_requests: snap.active_requests ? [...snap.active_requests] : [],
    recent_requests: snap.recent_requests ? [...snap.recent_requests] : [],
  }
  me.value = snap.me
  clockOffsetMs.value = snap.server_time * 1000 - Date.now()
  nowMs.value = Date.now()
  if (token.value) saveSession(token.value, snap.me)
}

function updateMember(member: Member): void {
  const snap = snapshot.value
  if (!snap) return
  const index = snap.members.findIndex((m) => m.id === member.id)
  if (index >= 0) {
    snap.members.splice(index, 1, member)
  } else {
    snap.members.push(member)
  }
  const myId = me.value?.id ?? snap.me.id
  if (member.id === myId) {
    me.value = member
    snap.me = member
    if (token.value) saveSession(token.value, member)
  }
  snapshot.value = { ...snap, members: [...snap.members] }
}

function upsertRequest(req: DoorRequest): void {
  const snap = snapshot.value
  if (!snap) return
  const isActive = req.status === 'pending' || req.status === 'accepted'
  const active = snap.active_requests.filter((r) => r.id !== req.id)
  const recent = snap.recent_requests.filter((r) => r.id !== req.id)
  if (isActive) {
    active.unshift(req)
    active.sort((a, b) => b.created_at - a.created_at || b.id - a.id)
  } else {
    recent.unshift(req)
    recent.sort((a, b) => b.created_at - a.created_at || b.id - a.id)
    recent.splice(PROTOCOL.HISTORY_LIMIT)
  }
  snapshot.value = { ...snap, active_requests: active, recent_requests: recent }
}

function flashNotice(message: string, kind: NoticeKind = 'info'): void {
  actionNotice.value = message
  actionNoticeKind.value = kind
  if (actionNoticeTimer !== null) window.clearTimeout(actionNoticeTimer)
  actionNoticeTimer = window.setTimeout(() => {
    actionNotice.value = ''
    actionNoticeKind.value = 'info'
    actionNoticeTimer = null
  }, 4500)
}

function expireSession(message: string): void {
  socket.stop()
  clearSession()
  token.value = ''
  me.value = null
  snapshot.value = null
  wsStatus.value = 'disconnected'
  view.value = 'login'
  loginNotice.value = message
  loginError.value = ''
  loginLoading.value = false
  creating.value = false
  cancelling.value = false
  confirmTarget.value = null
  actionNotice.value = ''
  actionNoticeKind.value = 'info'
  if (actionNoticeTimer !== null) {
    window.clearTimeout(actionNoticeTimer)
    actionNoticeTimer = null
  }
  expiredCheckId.value = 0
}

function startRealtime(): void {
  if (!token.value) return
  wsStatus.value = 'connecting'
  socket.start(token.value)
}

async function fetchSnapshotIntoState(): Promise<void> {
  const currentToken = token.value
  if (!currentToken) return
  const snap = await api.snapshot(currentToken)
  if (!token.value || token.value !== currentToken) return
  applySnapshot(snap)
}

async function refreshSnapshot(silent = true): Promise<boolean> {
  try {
    await fetchSnapshotIntoState()
    return true
  } catch (error) {
    if (isApiError(error) && error.status === 401) {
      expireSession('登录已过期，请重新登录')
      return false
    }
    if (!silent) {
      flashNotice(isApiError(error) ? error.message : '刷新状态失败，请稍后重试', 'error')
    }
    return false
  }
}

async function restoreSession(): Promise<void> {
  if (!token.value) {
    view.value = 'login'
    return
  }
  view.value = 'booting'
  bootError.value = ''
  try {
    const snap = await api.snapshot(token.value)
    applySnapshot(snap)
    view.value = 'main'
    startRealtime()
  } catch (error) {
    if (isApiError(error) && error.status === 401) {
      expireSession('登录已过期，请重新登录')
    } else if (isApiError(error)) {
      bootError.value = error.message
    } else {
      bootError.value = '加载失败，请稍后重试'
    }
  }
}

async function handleLogin(payload: { englishName: string; password: string }): Promise<void> {
  if (loginLoading.value) return
  loginLoading.value = true
  loginError.value = ''
  loginNotice.value = ''
  try {
    const result = await api.login(payload.englishName, payload.password)
    token.value = result.token
    me.value = result.member
    saveSession(result.token, result.member)
    snapshot.value = null
    clockOffsetMs.value = 0
    messageText.value = PROTOCOL.DEFAULT_REQUEST_TEXT
    limitWarned.value = false
    view.value = 'main'
    startRealtime()
    void refreshSnapshot(true)
  } catch (error) {
    loginError.value = isApiError(error) ? error.message : '登录失败，请稍后重试'
  } finally {
    loginLoading.value = false
  }
}

function logout(): void {
  expireSession('')
}

const socket = new DoorSocket({
  onStatus(status) {
    wsStatus.value = status
  },
  onSnapshot(snap) {
    applySnapshot(snap)
  },
  onPresenceChanged(member) {
    updateMember(member)
  },
  onRequestCreated(req) {
    upsertRequest(req)
    if (req.requester_id !== me.value?.id) vibrate([30, 30, 30])
  },
  onRequestUpdated(req) {
    const snap = snapshot.value
    const previous =
      snap?.active_requests.find((r) => r.id === req.id) ??
      snap?.recent_requests.find((r) => r.id === req.id)
    upsertRequest(req)
    if (!previous || previous.status !== req.status) vibrate([60, 40, 60])
  },
  onUnauthorized(message) {
    expireSession(message || '登录已过期，请重新登录')
  },
  onError(code, message) {
    if (code !== PROTOCOL.ERROR_INVALID_MESSAGE) {
      flashNotice(message, 'error')
    }
  },
})

const members = computed<Member[]>(() => {
  const list = snapshot.value?.members ?? []
  if (list.length === 0 && me.value) return [me.value]
  return sortMembers(list)
})

const myId = computed(() => me.value?.id ?? snapshot.value?.me.id ?? 0)

const onlineCount = computed(() => members.value.filter((m) => m.presence !== 'offline').length)

const ownActive = computed<DoorRequest | null>(() => {
  const id = myId.value
  if (!id || !snapshot.value) return null
  return (
    snapshot.value.active_requests.find(
      (r) => r.requester_id === id && (r.status === 'pending' || r.status === 'accepted'),
    ) ?? null
  )
})

const latestOwnRequest = computed<DoorRequest | null>(() => {
  if (ownActive.value) return ownActive.value
  const id = myId.value
  if (!id || !snapshot.value) return null
  const ownRecent = snapshot.value.recent_requests
    .filter((r) => r.requester_id === id)
    .sort((a, b) => b.created_at - a.created_at || b.id - a.id)
  return ownRecent[0] ?? null
})

const othersActive = computed<DoorRequest[]>(() => {
  const id = myId.value
  if (!snapshot.value) return []
  return snapshot.value.active_requests
    .filter((r) => r.requester_id !== id && (r.status === 'pending' || r.status === 'accepted'))
    .sort((a, b) => b.created_at - a.created_at || b.id - a.id)
})

const recentRecords = computed<DoorRequest[]>(() => {
  const list = snapshot.value?.recent_requests ?? []
  return [...list]
    .filter((r) => r.status === 'opened' || r.status === 'cancelled' || r.status === 'expired')
    .sort((a, b) => b.created_at - a.created_at || b.id - a.id)
    .slice(0, PROTOCOL.H5_RECENT_LIMIT)
})

const entryDisabled = computed(
  () => wsStatus.value !== 'connected' || Boolean(ownActive.value) || creating.value || !snapshot.value,
)

const entryDisabledReason = computed(() => {
  if (wsStatus.value !== 'connected') {
    return wsStatus.value === 'connecting' ? '正在连接实时服务…' : '连接已断开，正在重连'
  }
  if (ownActive.value) return '已有进行中的求助，结束后可再次发起'
  if (creating.value) return '正在发送求助…'
  if (!snapshot.value) return '正在同步状态…'
  return ''
})

const allButtonHint = computed(() => {
  if (entryDisabledReason.value) return entryDisabledReason.value
  if (onlineCount.value === 0) return '当前没有同事桌面在线'
  return `当前 ${onlineCount.value} 位同事桌面在线`
})

const connectionText = computed(() =>
  wsStatus.value === 'connecting' ? '正在连接实时服务…' : '连接已断开，正在重连',
)

const messageCount = computed(() => runeLength(messageText.value))
const selectedPreset = computed(() =>
  REQUEST_MESSAGE_PRESETS.includes(messageText.value) ? messageText.value : '',
)
const showMessageLimit = computed(
  () => limitWarned.value || messageCount.value >= PROTOCOL.MAX_MESSAGE_RUNES,
)

const confirmPresenceText = computed(() => {
  if (!confirmTarget.value) return ''
  return confirmTarget.value.presence === 'dnd' ? '勿扰' : '离线'
})

const ownRemaining = computed<number | null>(() => {
  const req = ownActive.value
  if (!req) return null
  return remainingSeconds(req)
})

watch(messageText, (value) => {
  if (runeLength(value) > PROTOCOL.MAX_MESSAGE_RUNES) {
    messageText.value = truncateRunes(value, PROTOCOL.MAX_MESSAGE_RUNES)
    limitWarned.value = true
  } else if (runeLength(value) < PROTOCOL.MAX_MESSAGE_RUNES) {
    limitWarned.value = false
  }
})

watch([ownRemaining, ownActive], ([remaining, active]) => {
  if (!active) {
    expiredCheckId.value = 0
    return
  }
  if (remaining !== null && remaining <= 0 && expiredCheckId.value !== active.id) {
    expiredCheckId.value = active.id
    void refreshSnapshot(true)
  }
})

function remainingSeconds(req: DoorRequest): number {
  const serverNow = nowMs.value + clockOffsetMs.value
  return Math.max(0, Math.ceil((req.expires_at * 1000 - serverNow) / 1000))
}

function selectPreset(text: string): void {
  messageText.value = text
}

function handleAllClick(): void {
  if (entryDisabled.value) return
  void submitRequest('all')
}

function handleMemberClick(member: Member): void {
  if (entryDisabled.value || member.id === myId.value) return
  if (member.presence === 'offline' || member.presence === 'dnd') {
    confirmTarget.value = member
    return
  }
  void submitRequest('member', member)
}

function cancelConfirm(): void {
  confirmTarget.value = null
}

function confirmSend(): void {
  const target = confirmTarget.value
  confirmTarget.value = null
  if (!target) return
  void submitRequest('member', target)
}

async function submitRequest(scope: 'all' | 'member', target?: Member): Promise<void> {
  if (entryDisabled.value) return
  const text = messageText.value.trim()
  if (runeLength(text) > PROTOCOL.MAX_MESSAGE_RUNES) {
    flashNotice('最多 80 个字', 'error')
    return
  }
  creating.value = true
  try {
    const input: CreateRequestInput = { scope, message: text }
    if (scope === 'member' && target) input.target_member_id = target.id
    const created = await api.createRequest(token.value, input)
    upsertRequest(created)
    flashNotice(
      scope === 'all' ? '已通知全员，等待同事回应' : `已点名 ${target?.english_name ?? '同事'}，等待回应`,
      'info',
    )
  } catch (error) {
    if (isApiError(error)) {
      if (error.status === 401) {
        expireSession('登录已过期，请重新登录')
        return
      }
      if (error.code === PROTOCOL.ERROR_ACTIVE_REQUEST_EXISTS) {
        await refreshSnapshot(true)
      }
      flashNotice(error.message, 'error')
    } else {
      flashNotice('发送失败，请稍后重试', 'error')
    }
  } finally {
    creating.value = false
  }
}

async function cancelOwn(): Promise<void> {
  const req = ownActive.value
  if (!req || cancelling.value) return
  cancelling.value = true
  try {
    const updated = await api.cancelRequest(token.value, req.id)
    upsertRequest(updated)
  } catch (error) {
    if (isApiError(error)) {
      if (error.status === 401) {
        expireSession('登录已过期，请重新登录')
        return
      }
      flashNotice(error.message, 'error')
      await refreshSnapshot(true)
    } else {
      flashNotice('取消失败，请稍后重试', 'error')
    }
  } finally {
    cancelling.value = false
  }
}

function recentResultText(req: DoorRequest): string {
  return requestStatusText(req, false)
}

function recentMeta(req: DoorRequest): string {
  return req.scope === 'member'
    ? `点名 ${req.target_name || '同事'}`
    : '全员'
}

function onVisibilityChange(): void {
  if (document.visibilityState !== 'visible') return
  if (!token.value || view.value !== 'main') return
  nowMs.value = Date.now()
  void refreshSnapshot(true)
  socket.reconnectNow()
}

onMounted(() => {
  document.addEventListener('visibilitychange', onVisibilityChange)
  tickTimer = window.setInterval(() => {
    nowMs.value = Date.now()
  }, 1000)
  void restoreSession()
})

onBeforeUnmount(() => {
  document.removeEventListener('visibilitychange', onVisibilityChange)
  if (tickTimer !== null) window.clearInterval(tickTimer)
  if (actionNoticeTimer !== null) window.clearTimeout(actionNoticeTimer)
  socket.stop()
})
</script>

<template>
  <LoginView
    v-if="view === 'login'"
    :loading="loginLoading"
    :notice="loginNotice"
    :error="loginError"
    @submit="handleLogin"
    @clear-error="loginError = ''"
  />

  <main v-else-if="view === 'booting'" class="boot">
    <div class="boot__card">
      <div v-if="!bootError" class="boot__loading" role="status">
        <span class="boot__spinner" aria-hidden="true"></span>
        <p>正在恢复登录状态…</p>
      </div>
      <template v-else>
        <p class="boot__error" role="alert">{{ bootError }}</p>
        <div class="boot__actions">
          <button class="boot__btn boot__btn--primary" type="button" @click="restoreSession">重试</button>
          <button class="boot__btn" type="button" @click="logout">重新登录</button>
        </div>
      </template>
    </div>
  </main>

  <div v-else class="app-shell">
    <header class="topbar">
      <div class="brand">
        <img class="brand__mark" :src="logoUrl" width="34" height="34" alt="" aria-hidden="true" />
        <span class="brand__name">帮开门</span>
      </div>
      <div class="user-area">
        <span v-if="me" class="user-chip">
          <AvatarImage :name="me.english_name" :url="me.avatar_url" :size="30" />
          <span class="user-chip__name">{{ me.english_name }}</span>
        </span>
        <button class="logout-btn" type="button" @click="logout">退出</button>
      </div>
    </header>

    <div v-if="wsStatus !== 'connected'" class="conn-bar" role="status">
      <span class="conn-bar__spinner" aria-hidden="true"></span>
      {{ connectionText }}
    </div>

    <div
      v-if="actionNotice"
      class="alert"
      :class="actionNoticeKind === 'error' ? 'alert--error' : 'alert--notice'"
      role="alert"
    >
      {{ actionNotice }}
    </div>

    <section class="section composer" aria-labelledby="composer-title">
      <div class="section-head">
        <h2 id="composer-title" class="section-title">发起求助</h2>
        <span class="section-sub">选一句要说的话</span>
      </div>

      <div class="preset-list" role="group" aria-label="预设消息">
        <button
          v-for="preset in REQUEST_MESSAGE_PRESETS"
          :key="preset"
          class="preset-chip"
          :class="{ 'preset-chip--active': selectedPreset === preset }"
          type="button"
          :aria-pressed="selectedPreset === preset"
          :disabled="creating"
          @click="selectPreset(preset)"
        >
          {{ preset }}
        </button>
      </div>

      <div class="message-box">
        <input
          v-model="messageText"
          class="message-box__input"
          type="text"
          name="door_message"
          placeholder="也可以自己写一句（最多 80 字）"
          enterkeyhint="done"
          autocomplete="off"
          aria-label="求助消息"
        />
        <span class="message-box__count" :class="{ 'message-box__count--warn': showMessageLimit }">
          {{ messageCount }}/{{ PROTOCOL.MAX_MESSAGE_RUNES }}
        </span>
      </div>
      <p v-if="showMessageLimit" class="message-limit" role="status">最多 80 个字</p>

      <button class="shout-btn" type="button" :disabled="entryDisabled" @click="handleAllClick">
        <span class="shout-btn__icon" aria-hidden="true">
          <svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9" />
            <path d="M10 21h4" />
          </svg>
        </span>
        <span class="shout-btn__text">
          <strong>{{ creating ? '正在发送…' : '一键喊全员开门' }}</strong>
          <small>{{ allButtonHint }}</small>
        </span>
      </button>
    </section>

    <section v-if="latestOwnRequest" class="section" aria-labelledby="own-title">
      <div class="section-head">
        <h2 id="own-title" class="section-title">我的求助</h2>
        <span v-if="ownActive" class="section-sub">同事已收到提醒</span>
        <span v-else class="section-sub">最近一次求助</span>
      </div>
      <RequestCard
        :request="latestOwnRequest"
        :own="true"
        :remaining-seconds="ownActive ? ownRemaining : null"
        :can-cancel="Boolean(ownActive)"
        :cancelling="cancelling"
        :now-ms="nowMs"
        @cancel="cancelOwn"
      />
    </section>

    <section v-if="othersActive.length > 0" class="section" aria-labelledby="others-title">
      <div class="section-head">
        <h2 id="others-title" class="section-title">其他同事正在求助</h2>
      </div>
      <div class="stack-list">
        <RequestCard
          v-for="req in othersActive"
          :key="req.id"
          :request="req"
          :own="false"
          :remaining-seconds="remainingSeconds(req)"
          :now-ms="nowMs"
        />
      </div>
    </section>

    <section class="section" aria-labelledby="members-title">
      <div class="section-head">
        <h2 id="members-title" class="section-title">谁可能在工位</h2>
        <span class="section-sub">{{ members.length }} 人 · {{ onlineCount }} 人在线</span>
      </div>
      <MemberList :members="members" :me-id="myId" :disabled="entryDisabled" @select="handleMemberClick" />
      <p v-if="entryDisabledReason" class="section-foot">{{ entryDisabledReason }}</p>
    </section>

    <section class="section" aria-labelledby="recent-title">
      <div class="section-head">
        <h2 id="recent-title" class="section-title">最近记录</h2>
        <span class="section-sub">最近 {{ PROTOCOL.H5_RECENT_LIMIT }} 条</span>
      </div>
      <ul v-if="recentRecords.length > 0" class="recent-list">
        <li v-for="item in recentRecords" :key="item.id" class="recent-item">
          <AvatarImage :name="item.requester_name" :url="item.requester_avatar_url" :size="32" />
          <div class="recent-item__body">
            <p class="recent-item__line">
              <strong>{{ item.requester_name }}</strong>
              <span>{{ recentMeta(item) }}</span>
            </p>
            <p class="recent-item__result" :class="`recent-item__result--${item.status}`">
              {{ recentResultText(item) }}
            </p>
          </div>
          <time class="recent-item__time">{{ formatTime(item.created_at, nowMs) }}</time>
        </li>
      </ul>
      <p v-else class="empty-card">还没有已结束的求助记录</p>
    </section>

    <footer class="footnote">仅用于通知同事来刷卡开门 · 共用口令模式</footer>

    <div v-if="confirmTarget" class="modal-mask" @click.self="cancelConfirm">
      <div class="modal" role="dialog" aria-modal="true" aria-labelledby="confirm-title">
        <h3 id="confirm-title" class="modal__title">还要点名 {{ confirmTarget.english_name }} 吗？</h3>
        <p class="modal__text">
          对方当前{{ confirmPresenceText }}，可能收不到或看不到提醒。你仍然可以发送，对方上线后会看到这条求助。
        </p>
        <div class="modal__actions">
          <button class="modal__btn" type="button" @click="cancelConfirm">再想想</button>
          <button class="modal__btn modal__btn--primary" type="button" @click="confirmSend">仍要发送</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.boot {
  min-height: 100dvh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px 18px;
}

.boot__card {
  width: 100%;
  max-width: 380px;
  padding: 26px 20px;
  border-radius: 22px;
  background: var(--surface);
  border: 1px solid var(--border);
  box-shadow: 0 14px 36px rgba(22, 40, 76, 0.1);
  text-align: center;
}

.boot__loading {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
  color: var(--text-muted);
  font-size: 14px;
}

.boot__spinner {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  border: 3px solid #dbe7ff;
  border-top-color: var(--primary);
  animation: boot-spin 0.8s linear infinite;
}

@keyframes boot-spin {
  to {
    transform: rotate(360deg);
  }
}

.boot__error {
  margin: 0 0 16px;
  color: #9f1239;
  font-size: 14px;
  line-height: 1.6;
}

.boot__actions {
  display: flex;
  gap: 10px;
}

.boot__btn {
  flex: 1 1 0;
  min-height: 46px;
  border-radius: 12px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text);
  font-size: 15px;
  font-weight: 600;
  cursor: pointer;
}

.boot__btn--primary {
  border: none;
  background: var(--primary);
  color: #fff;
}

.app-shell {
  box-sizing: border-box;
  width: 100%;
  max-width: 520px;
  margin: 0 auto;
  padding: env(safe-area-inset-top) 14px calc(30px + env(safe-area-inset-bottom));
  overflow-x: clip;
}

.topbar {
  position: sticky;
  top: 0;
  z-index: 20;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 12px 2px 10px;
  background: rgba(242, 245, 251, 0.88);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
}

.brand {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 0 0 auto;
}

.brand__mark {
  width: 34px;
  height: 34px;
  flex: none;
  border-radius: 11px;
  display: block;
  box-shadow: 0 6px 14px rgba(37, 99, 235, 0.25);
}

.brand__name {
  font-size: 19px;
  font-weight: 800;
  letter-spacing: 0.02em;
  color: var(--text-strong);
}

.user-area {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

.user-chip {
  min-width: 0;
  max-width: 100%;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 9px 3px 3px;
  border-radius: 999px;
  background: var(--surface);
  border: 1px solid var(--border);
}

.user-chip__name {
  min-width: 0;
  font-size: 13px;
  font-weight: 700;
  color: var(--text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.logout-btn {
  flex: 0 0 auto;
  min-height: 40px;
  padding: 0 10px;
  border: none;
  border-radius: 10px;
  background: transparent;
  color: var(--text-muted);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.logout-btn:active {
  background: rgba(15, 23, 42, 0.06);
}

.conn-bar {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin: 2px 0 10px;
  padding: 9px 12px;
  border-radius: 12px;
  background: #fff4e5;
  border: 1px solid #fed7aa;
  color: #9a3412;
  font-size: 13px;
  font-weight: 600;
}

.conn-bar__spinner {
  width: 13px;
  height: 13px;
  border-radius: 50%;
  border: 2px solid rgba(154, 52, 18, 0.25);
  border-top-color: #9a3412;
  animation: boot-spin 0.8s linear infinite;
}

.section {
  margin-top: 16px;
}

.section-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 10px;
  margin: 0 2px 9px;
}

.section-title {
  margin: 0;
  font-size: 16px;
  font-weight: 800;
  color: var(--text-strong);
}

.section-sub {
  font-size: 12px;
  color: var(--text-faint);
  white-space: nowrap;
}

.section-foot {
  margin: 8px 2px 0;
  font-size: 12px;
  color: var(--text-faint);
}

.composer {
  margin-top: 6px;
  padding: 14px;
  border-radius: 20px;
  background: var(--surface);
  border: 1px solid var(--border);
  box-shadow: 0 10px 26px rgba(22, 40, 76, 0.07);
}

.preset-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.preset-chip {
  min-height: 40px;
  padding: 0 12px;
  border-radius: 999px;
  border: 1px solid var(--border);
  background: var(--surface-soft);
  color: var(--text);
  font-size: 13px;
  line-height: 1.3;
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease, color 0.15s ease;
}

.preset-chip--active {
  border-color: var(--primary);
  background: #eaf2ff;
  color: #1d4ed8;
  font-weight: 700;
}

.preset-chip:disabled {
  opacity: 0.6;
}

.message-box {
  position: relative;
  margin-top: 10px;
}

.message-box__input {
  box-sizing: border-box;
  width: 100%;
  min-height: 48px;
  padding: 0 62px 0 13px;
  border-radius: 12px;
  border: 1.5px solid var(--border);
  background: var(--surface-soft);
  color: var(--text-strong);
  font-size: 15px;
  outline: none;
}

.message-box__input::placeholder {
  color: var(--text-faint);
}

.message-box__input:focus {
  border-color: var(--primary);
  background: #fff;
  box-shadow: 0 0 0 3px rgba(37, 99, 235, 0.12);
}

.message-box__count {
  position: absolute;
  right: 12px;
  top: 50%;
  transform: translateY(-50%);
  font-size: 12px;
  color: var(--text-faint);
  font-variant-numeric: tabular-nums;
  pointer-events: none;
}

.message-box__count--warn {
  color: #b45309;
  font-weight: 700;
}

.message-limit {
  margin: 5px 2px 0;
  font-size: 12px;
  color: #b45309;
}

.shout-btn {
  margin-top: 12px;
  box-sizing: border-box;
  width: 100%;
  min-height: 58px;
  padding: 10px 16px;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 12px;
  border: none;
  border-radius: 16px;
  background: linear-gradient(135deg, #f97316, #ea580c);
  color: #fff;
  cursor: pointer;
  box-shadow: 0 12px 26px rgba(234, 88, 12, 0.3);
  transition: transform 0.1s ease, opacity 0.15s ease, box-shadow 0.15s ease;
  -webkit-tap-highlight-color: transparent;
}

.shout-btn:active:not(:disabled) {
  transform: scale(0.985);
}

.shout-btn:disabled {
  background: #d7deea;
  color: #f8fafc;
  box-shadow: none;
  cursor: default;
}

.shout-btn__icon {
  flex: 0 0 auto;
  display: inline-flex;
}

.shout-btn__text {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 1px;
  min-width: 0;
  text-align: left;
}

.shout-btn__text strong {
  font-size: 17px;
  font-weight: 800;
  line-height: 1.3;
  letter-spacing: 0.01em;
}

.shout-btn__text small {
  font-size: 12px;
  opacity: 0.92;
  line-height: 1.35;
}

.stack-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.recent-list {
  list-style: none;
  margin: 0;
  padding: 0 12px;
  border-radius: 18px;
  background: var(--surface);
  border: 1px solid var(--border);
  box-shadow: 0 8px 22px rgba(22, 40, 76, 0.05);
}

.recent-item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 11px 0;
  border-bottom: 1px solid var(--border);
}

.recent-item:last-child {
  border-bottom: none;
}

.recent-item__body {
  flex: 1 1 auto;
  min-width: 0;
}

.recent-item__line {
  margin: 0;
  font-size: 13.5px;
  color: var(--text);
  line-height: 1.45;
  word-break: break-word;
}

.recent-item__line strong {
  color: var(--text-strong);
  font-weight: 700;
}

.recent-item__line span {
  color: var(--text-muted);
  margin-left: 4px;
}

.recent-item__result {
  margin: 3px 0 0;
  font-size: 13px;
  font-weight: 600;
  line-height: 1.4;
  color: var(--text-muted);
}

.recent-item__result--opened {
  color: #15803d;
}

.recent-item__result--expired {
  color: #b45309;
}

.recent-item__time {
  flex: 0 0 auto;
  padding-top: 1px;
  font-size: 11.5px;
  color: var(--text-faint);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.empty-card {
  margin: 0;
  padding: 18px 14px;
  border-radius: 16px;
  border: 1px dashed var(--border);
  background: rgba(255, 255, 255, 0.65);
  color: var(--text-faint);
  font-size: 13px;
  text-align: center;
}

.footnote {
  margin: 22px 0 0;
  text-align: center;
  font-size: 11.5px;
  color: var(--text-faint);
}

.modal-mask {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 18px;
  background: rgba(15, 23, 42, 0.48);
}

.modal {
  box-sizing: border-box;
  width: 100%;
  max-width: 400px;
  padding: 20px 18px 16px;
  border-radius: 22px;
  background: var(--surface);
  box-shadow: 0 24px 60px rgba(15, 23, 42, 0.28);
}

.modal__title {
  margin: 0;
  font-size: 17px;
  font-weight: 800;
  color: var(--text-strong);
  line-height: 1.4;
  word-break: break-word;
}

.modal__text {
  margin: 9px 0 18px;
  font-size: 14px;
  line-height: 1.65;
  color: var(--text-muted);
}

.modal__actions {
  display: flex;
  gap: 10px;
}

.modal__btn {
  flex: 1 1 0;
  min-height: 48px;
  border-radius: 13px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text);
  font-size: 15px;
  font-weight: 700;
  cursor: pointer;
}

.modal__btn--primary {
  border: none;
  background: linear-gradient(135deg, #2563eb, #3b82f6);
  color: #fff;
  box-shadow: 0 8px 18px rgba(37, 99, 235, 0.25);
}
</style>