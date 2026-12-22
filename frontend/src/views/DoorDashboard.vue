<script lang="ts" setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useDoorStore } from '../stores/door'
import {
  DESKTOP_RECENT_LIMIT,
  MANUAL_STATUS_OPTIONS,
  PRESENCE_DETAIL,
  PRESENCE_TEXT,
  canAcceptRequest,
  canOpenRequest,
  connectionText,
  formatTime,
  requestStatusText,
  requestTargetLabel,
  sortMembers,
  type DoorRequest,
  type ManualStatus,
  type Presence,
} from '../lib/door'
import DoorAvatar from '../components/DoorAvatar.vue'
import DoorLogin from './DoorLogin.vue'
import BrandMark from '../components/BrandMark.vue'

const store = useDoorStore()
const now = ref(Math.floor(Date.now() / 1000))
const reconnecting = ref(false)
let ticker: number | undefined

onMounted(() => {
  store.init()
  ticker = window.setInterval(() => {
    now.value = Math.floor(Date.now() / 1000)
  }, 1000)
})

onUnmounted(() => {
  if (ticker !== undefined) window.clearInterval(ticker)
})

const connected = computed(() => store.state.connection === 'connected')
const meId = computed(() => store.state.me?.id ?? 0)
const members = computed(() => sortMembers(store.state.members ?? []))
const activeRequests = computed<DoorRequest[]>(() =>
  [...(store.state.active_requests ?? [])].sort(
    (a, b) => b.created_at - a.created_at || b.id - a.id,
  ),
)
const recentRequests = computed<DoorRequest[]>(() =>
  [...(store.state.recent_requests ?? [])]
    .sort((a, b) => b.created_at - a.created_at || b.id - a.id)
    .slice(0, DESKTOP_RECENT_LIMIT),
)
const myPresence = computed<Presence>(() => store.state.me?.presence ?? 'offline')
const connectionLabel = computed(() => connectionText(store.state))
const connectionTone = computed(() => {
  if (store.state.auth_notice) return 'danger'
  if (store.state.connection === 'connected') return 'ok'
  if (store.state.connection_message === '已在其他设备登录') return 'danger'
  if (store.state.connection === 'connecting') return 'warn'
  return 'muted'
})
const replaced = computed(
  () => store.state.logged_in && store.state.connection_message === '已在其他设备登录',
)
const canReconnect = computed(
  () => store.state.logged_in && store.state.connection === 'disconnected' && !store.state.auth_notice,
)
const lockHint = computed(() => {
  if (store.state.manual_status === 'dnd') return '勿扰中：不响铃、不发送系统通知、不置前窗口'
  if (store.state.screen_locked) return '屏幕已锁定，同事看到的状态为暂离'
  return '屏幕未锁定'
})
const manualHint = computed(
  () => MANUAL_STATUS_OPTIONS.find((item) => item.value === store.state.manual_status)?.hint ?? '',
)

function pad2(n: number): string {
  return n < 10 ? `0${n}` : String(n)
}

function remainingText(req: DoorRequest): string {
  const left = Math.max(0, req.expires_at - now.value)
  if (left <= 0) return '即将过期'
  const minutes = Math.floor(left / 60)
  const seconds = left % 60
  return `${minutes}:${pad2(seconds)}`
}

function timeOf(unixSeconds: number): string {
  return formatTime(unixSeconds, now.value * 1000)
}

function canAccept(req: DoorRequest): boolean {
  return canAcceptRequest(req, meId.value)
}

function canOpen(req: DoorRequest): boolean {
  return canOpenRequest(req, meId.value)
}

async function onManual(status: ManualStatus) {
  if (store.state.manual_status === status) return
  await store.setManualStatus(status)
}

async function onReconnect() {
  if (reconnecting.value) return
  reconnecting.value = true
  try {
    await store.reconnect()
  } finally {
    reconnecting.value = false
  }
}

async function onAccept(req: DoorRequest) {
  await store.accept(req.id)
}

async function onOpen(req: DoorRequest) {
  await store.open(req.id)
}
</script>

<template>
  <section class="door">
    <p v-if="!store.ready" class="door__loading">正在读取帮开门状态…</p>

    <DoorLogin v-else-if="!store.state.logged_in" />

    <template v-else>
      <header class="door__header">
        <div class="door__brand">
          <BrandMark :size="34" alt="" />
          <h1 class="door__title">帮开门</h1>
        </div>
        <p class="door__subtitle">同事在门外时，这里会响铃提醒；你可以在下方查看谁在工位并帮同事开门。</p>
      </header>

      <section class="door-card">
        <div class="door-card__me">
          <DoorAvatar
            :name="store.state.english_name"
            :url="store.state.me?.avatar_url || ''"
            :size="52"
          />
          <div class="door-card__info">
            <div class="door-card__name">
              {{ store.state.english_name }}
              <span class="door-tag">我</span>
            </div>
            <div class="door-card__line">
              <span class="door-dot" :class="`door-dot--${myPresence}`"></span>
              我的状态：{{ PRESENCE_TEXT[myPresence] || myPresence }}
              <span class="door-card__muted">· {{ PRESENCE_DETAIL[myPresence] }}</span>
            </div>
            <div class="door-card__muted">{{ lockHint }}</div>
          </div>
          <div class="door-card__conn">
            <span class="door-badge" :class="`door-badge--${connectionTone}`">
              {{ connectionLabel }}
            </span>
            <button
              v-if="canReconnect"
              class="door-btn door-btn--small"
              type="button"
              :disabled="reconnecting"
              @click="onReconnect"
            >
              {{ replaced ? '重新接管连接' : '重新连接' }}
            </button>
          </div>
        </div>

        <p v-if="replaced" class="door-card__warn">
          当前账号已在另一台设备上接管连接，本机已停止自动重连。点击「重新接管连接」可重新接管（会替换对方）。
        </p>

        <div class="door-card__manual">
          <span class="door-card__label">手动状态</span>
          <div class="door-segment">
            <button
              v-for="opt in MANUAL_STATUS_OPTIONS"
              :key="opt.value"
              class="door-segment__btn"
              :class="{ 'door-segment__btn--active': store.state.manual_status === opt.value }"
              type="button"
              @click="onManual(opt.value)"
            >
              {{ opt.label }}
            </button>
          </div>
          <span class="door-card__muted">{{ manualHint }}</span>
        </div>
      </section>

      <section class="door-section">
        <header class="door-section__header">
          <h2 class="door-section__title">成员名册</h2>
          <span class="door-section__count">{{ members.length }} 人</span>
        </header>
        <ul v-if="members.length > 0" class="door-members">
          <li
            v-for="member in members"
            :key="member.id"
            class="door-member"
            :class="{ 'door-member--self': member.id === meId }"
          >
            <DoorAvatar :name="member.english_name" :url="member.avatar_url" :size="42" />
            <div class="door-member__main">
              <div class="door-member__name">
                {{ member.english_name }}
                <span v-if="member.id === meId" class="door-tag">我</span>
              </div>
              <div class="door-member__status">
                <span class="door-dot" :class="`door-dot--${member.presence}`"></span>
                {{ PRESENCE_TEXT[member.presence] || member.presence }}
                <span class="door-member__detail">{{ PRESENCE_DETAIL[member.presence] }}</span>
              </div>
            </div>
          </li>
        </ul>
        <p v-else class="door-empty">暂无成员</p>
      </section>

      <section class="door-section">
        <header class="door-section__header">
          <h2 class="door-section__title">当前活动求助</h2>
          <span class="door-section__count">{{ activeRequests.length }} 条</span>
        </header>
        <div v-if="activeRequests.length > 0" class="door-requests">
          <article v-for="req in activeRequests" :key="req.id" class="door-req">
            <DoorAvatar :name="req.requester_name" :url="req.requester_avatar_url" :size="40" />
            <div class="door-req__main">
              <div class="door-req__head">
                <span class="door-req__name">{{ req.requester_name }}</span>
                <span class="door-tag door-tag--soft">{{ requestTargetLabel(req) }}</span>
                <span class="door-req__status" :class="`door-req__status--${req.status}`">
                  {{ requestStatusText(req) }}
                </span>
              </div>
              <p class="door-req__message">{{ req.message }}</p>
              <div class="door-req__meta">
                发起于 {{ timeOf(req.created_at) }} · 剩余 {{ remainingText(req) }}（至
                {{ timeOf(req.expires_at) }}）
              </div>
            </div>
            <div v-if="canAccept(req) || canOpen(req)" class="door-req__actions">
              <button
                v-if="canAccept(req)"
                class="door-btn door-btn--primary"
                type="button"
                :disabled="!connected || store.actionPending === req.id"
                @click="onAccept(req)"
              >
                我来开
              </button>
              <button
                v-if="canOpen(req)"
                class="door-btn"
                type="button"
                :disabled="!connected || store.actionPending === req.id"
                @click="onOpen(req)"
              >
                已开门
              </button>
            </div>
          </article>
        </div>
        <p v-else class="door-empty">当前没有活动求助</p>
      </section>

      <section class="door-section">
        <header class="door-section__header">
          <h2 class="door-section__title">最近记录</h2>
          <span class="door-section__count">最近 {{ recentRequests.length }} 条</span>
        </header>
        <ul v-if="recentRequests.length > 0" class="door-history">
          <li v-for="req in recentRequests" :key="req.id" class="door-history__item">
            <div class="door-history__row">
              <span class="door-history__name">{{ req.requester_name }}</span>
              <span class="door-history__target">{{ requestTargetLabel(req) }}</span>
              <span class="door-history__status" :class="`door-history__status--${req.status}`">
                {{ requestStatusText(req) }}
              </span>
              <span class="door-history__time">{{ timeOf(req.created_at) }}</span>
            </div>
            <div class="door-history__message">{{ req.message }}</div>
          </li>
        </ul>
        <p v-else class="door-empty">暂无历史记录</p>
      </section>
    </template>
  </section>
</template>

<style scoped>
.door {
  max-width: 920px;
}

.door__loading {
  color: var(--text-2);
}

.door__header {
  margin-bottom: var(--space-4);
}

.door__brand {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin-bottom: var(--space-1);
}

.door__title {
  margin: 0;
  font-size: var(--font-size-xl);
}

.door__subtitle {
  margin: 0;
  color: var(--text-2);
  font-size: var(--font-size-sm);
}

.door-card {
  background: var(--bg-raised);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  padding: var(--space-4);
  margin-bottom: var(--space-5);
  box-shadow: var(--shadow-sm);
}

.door-card__me {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-3);
}

.door-card__info {
  flex: 1 1 160px;
  min-width: 0;
}

.door-card__name {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--font-size-lg);
  font-weight: 700;
  margin-bottom: var(--space-1);
}

.door-card__line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  font-size: var(--font-size-sm);
  color: var(--text-1);
  margin-bottom: var(--space-1);
}

.door-card__muted {
  color: var(--text-3);
  font-size: var(--font-size-xs);
}

.door-card__conn {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: var(--space-2);
  flex: none;
}

.door-card__warn {
  margin: var(--space-3) 0 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  background: color-mix(in oklab, var(--color-warning) 16%, var(--bg-base));
  color: var(--color-warning);
  font-size: var(--font-size-sm);
}

.door-card__manual {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-3);
  margin-top: var(--space-4);
  padding-top: var(--space-3);
  border-top: 1px solid var(--border-subtle);
}

.door-card__label {
  color: var(--text-2);
  font-size: var(--font-size-sm);
}

.door-segment {
  display: inline-flex;
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-md);
  overflow: hidden;
}

.door-segment__btn {
  border: none;
  border-right: 1px solid var(--border-subtle);
  background: var(--bg-base);
  color: var(--text-2);
  padding: var(--space-1) var(--space-3);
  font-size: var(--font-size-sm);
  cursor: pointer;
}

.door-segment__btn:last-child {
  border-right: none;
}

.door-segment__btn--active {
  background: var(--color-primary-soft);
  color: var(--color-primary);
  font-weight: 600;
}

.door-badge {
  padding: 2px var(--space-2);
  border-radius: var(--radius-full);
  font-size: var(--font-size-xs);
  font-weight: 600;
  border: 1px solid var(--border-subtle);
}

.door-badge--ok {
  color: var(--color-success);
  border-color: var(--color-success);
  background: color-mix(in oklab, var(--color-success) 12%, transparent);
}

.door-badge--warn {
  color: var(--color-warning);
  border-color: var(--color-warning);
  background: color-mix(in oklab, var(--color-warning) 12%, transparent);
}

.door-badge--danger {
  color: var(--color-danger);
  border-color: var(--color-danger);
  background: color-mix(in oklab, var(--color-danger) 12%, transparent);
}

.door-badge--muted {
  color: var(--text-3);
}

.door-tag {
  display: inline-flex;
  align-items: center;
  padding: 1px var(--space-2);
  border-radius: var(--radius-full);
  background: var(--color-primary-soft);
  color: var(--color-primary);
  font-size: var(--font-size-xs);
  font-weight: 600;
}

.door-tag--soft {
  background: var(--bg-hover);
  color: var(--text-2);
}

.door-dot {
  display: inline-block;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex: none;
  margin-right: var(--space-1);
  vertical-align: middle;
}

.door-dot--at_desk {
  background: var(--color-success);
}

.door-dot--away {
  background: var(--color-warning);
}

.door-dot--dnd {
  background: var(--color-danger);
}

.door-dot--offline {
  background: var(--text-3);
}

.door-section {
  margin-bottom: var(--space-5);
}

.door-section__header {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  margin-bottom: var(--space-2);
}

.door-section__title {
  margin: 0;
  font-size: var(--font-size-lg);
}

.door-section__count {
  color: var(--text-3);
  font-size: var(--font-size-sm);
}

.door-members {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(230px, 100%), 1fr));
  gap: var(--space-2);
}

.door-member {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-3);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-md);
  background: var(--bg-raised);
}

.door-member--self {
  border-style: dashed;
  background: var(--color-primary-soft);
}

.door-member__main {
  min-width: 0;
  flex: 1;
}

.door-member__name {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-weight: 600;
  margin-bottom: 2px;
}

.door-member__status {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-1);
  color: var(--text-2);
  font-size: var(--font-size-xs);
}

.door-member__detail {
  color: var(--text-3);
  margin-left: var(--space-1);
}

.door-requests {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.door-req {
  display: flex;
  align-items: flex-start;
  flex-wrap: wrap;
  gap: var(--space-3);
  padding: var(--space-3);
  border: 1px solid var(--border-subtle);
  border-left: 3px solid var(--color-warning);
  border-radius: var(--radius-md);
  background: var(--bg-raised);
}

.door-req__main {
  flex: 1 1 160px;
  min-width: 0;
}

.door-req__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-bottom: var(--space-1);
}

.door-req__name {
  font-weight: 700;
}

.door-req__status {
  font-size: var(--font-size-sm);
  color: var(--color-warning);
  white-space: nowrap;
}

.door-req__status--accepted {
  color: var(--color-primary);
}

.door-req__message {
  margin: 0 0 var(--space-1);
  color: var(--text-1);
  word-break: break-word;
}

.door-req__meta {
  color: var(--text-3);
  font-size: var(--font-size-xs);
}

.door-req__actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  flex: none;
  margin-left: auto;
}

.door-btn {
  border: 1px solid var(--border-strong);
  background: var(--bg-base);
  color: var(--text-1);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  font-size: var(--font-size-sm);
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  transition: opacity var(--motion-fast) var(--ease-standard);
}

.door-btn--primary {
  border-color: var(--color-primary);
  background: var(--color-primary);
  color: var(--color-on-danger);
}

.door-btn--small {
  padding: var(--space-1) var(--space-2);
  font-size: var(--font-size-xs);
}

.door-btn:disabled {
  opacity: 0.5;
  cursor: default;
}

.door-history {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.door-history__item {
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-md);
  background: var(--bg-raised);
}

.door-history__row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  font-size: var(--font-size-sm);
  margin-bottom: var(--space-1);
}

.door-history__name {
  font-weight: 600;
}

.door-history__target {
  color: var(--text-2);
}

.door-history__status {
  color: var(--text-2);
}

.door-history__status--opened {
  color: var(--color-success);
}

.door-history__status--cancelled,
.door-history__status--expired {
  color: var(--text-3);
}

.door-history__time {
  margin-left: auto;
  color: var(--text-3);
  font-size: var(--font-size-xs);
}

.door-history__message {
  color: var(--text-2);
  font-size: var(--font-size-xs);
  word-break: break-word;
}

.door-empty {
  margin: 0;
  padding: var(--space-4);
  border: 1px dashed var(--border-subtle);
  border-radius: var(--radius-md);
  color: var(--text-3);
  text-align: center;
  font-size: var(--font-size-sm);
}
</style>