<script lang="ts" setup>
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Confirm, RequestNotificationPermission } from '../../bindings/bangkaimeng/app.js'
import BrandMark from './BrandMark.vue'
import { useDoorStore } from '../stores/door'
import { PRESENCE_TEXT, connectionText } from '../lib/door'
import { invoke, type AppError } from '../lib/invoke'
import DoorAvatar from './DoorAvatar.vue'

const store = useDoorStore()
const permissionHint = ref('')
const reconnecting = ref(false)

const loggedIn = computed(() => store.state.logged_in)
const connected = computed(() => store.state.connection === 'connected')
const replaced = computed(
  () => loggedIn.value && store.state.connection_message === '已在其他设备登录',
)
const canReconnect = computed(
  () => loggedIn.value && store.state.connection === 'disconnected' && !store.state.auth_notice,
)
const myPresence = computed(() => store.state.me?.presence ?? 'offline')

async function toggleSound() {
  await store.setNotifyPrefs(!store.state.notify_sound, store.state.notify_system)
}

async function toggleSystem() {
  await store.setNotifyPrefs(store.state.notify_sound, !store.state.notify_system)
}

async function requestPermission() {
  permissionHint.value = ''
  try {
    const granted = await invoke(() => RequestNotificationPermission(), 'RequestNotificationPermission')
    permissionHint.value = granted ? '系统通知已授权' : '系统通知未授权'
  } catch (err) {
    const e = err as AppError
    permissionHint.value = e.message || '请求通知授权失败'
    ElMessage.error(permissionHint.value)
  }
}

async function logout() {
  try {
    const ok = await invoke(() => Confirm('退出登录', '将清除本机令牌并断开帮开门连接，确定退出吗？'), 'Confirm')
    if (!ok) return
  } catch (err) {
    const e = err as AppError
    ElMessage.error(e.message || '确认框打开失败')
    return
  }
  await store.logout()
}

async function reconnect() {
  if (reconnecting.value) return
  reconnecting.value = true
  try {
    await store.reconnect()
  } finally {
    reconnecting.value = false
  }
}
</script>

<template>
  <section class="door-settings">
    <h2 class="door-settings__title">
      <BrandMark :size="28" alt="" />
      <span>帮开门</span>
    </h2>

    <template v-if="loggedIn">
      <div class="door-settings__row">
        <DoorAvatar
          :name="store.state.english_name"
          :url="store.state.me?.avatar_url || ''"
          :size="40"
        />
        <div class="door-settings__identity">
          <div class="door-settings__name">{{ store.state.english_name }}</div>
          <div class="door-settings__muted">
            {{ PRESENCE_TEXT[myPresence] || myPresence }} · {{ connectionText(store.state) }}
          </div>
        </div>
        <button
          v-if="canReconnect"
          class="door-settings__btn"
          type="button"
          :disabled="reconnecting"
          @click="reconnect"
        >
          {{ replaced ? '重新接管连接' : '重新连接' }}
        </button>
      </div>

      <p v-if="replaced" class="door-settings__warn">
        当前账号已在另一台设备上接管连接，本机已停止自动重连。
      </p>

      <div class="door-settings__row">
        <span class="door-settings__label">服务器</span>
        <span class="door-settings__path" :title="store.state.server_url">
          {{ store.state.server_url }}
        </span>
        <span v-if="connected" class="door-settings__ok">已连接</span>
        <span v-else class="door-settings__muted">{{ connectionText(store.state) }}</span>
      </div>

      <div class="door-settings__row">
        <span class="door-settings__label">提示音</span>
        <button
          class="door-settings__btn"
          :class="{ 'door-settings__btn--active': store.state.notify_sound }"
          type="button"
          @click="toggleSound"
        >
          {{ store.state.notify_sound ? '已开启' : '已关闭' }}
        </button>
        <span class="door-settings__muted">收到求助时播放提示音，并每 10 秒重复</span>
      </div>

      <div class="door-settings__row">
        <span class="door-settings__label">系统通知</span>
        <button
          class="door-settings__btn"
          :class="{ 'door-settings__btn--active': store.state.notify_system }"
          type="button"
          @click="toggleSystem"
        >
          {{ store.state.notify_system ? '已开启' : '已关闭' }}
        </button>
        <button class="door-settings__btn" type="button" @click="requestPermission">
          请求通知授权
        </button>
        <span v-if="permissionHint" class="door-settings__muted">{{ permissionHint }}</span>
      </div>

      <div class="door-settings__row">
        <span class="door-settings__label">账号</span>
        <button class="door-settings__btn door-settings__btn--danger" type="button" @click="logout">
          退出登录
        </button>
        <span class="door-settings__muted">退出会清除本机令牌，但保留服务器地址与通知偏好</span>
      </div>
    </template>

    <template v-else>
      <p v-if="store.state.auth_notice" class="door-settings__warn">
        {{ store.state.auth_notice }}
      </p>
      <div class="door-settings__row">
        <span class="door-settings__muted">尚未登录帮开门</span>
        <router-link class="door-settings__btn" to="/">去登录</router-link>
      </div>
    </template>
  </section>
</template>

<style scoped>
.door-settings {
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  background: var(--bg-raised);
  padding: var(--space-4);
  margin-bottom: var(--space-5);
  max-width: 760px;
}

.door-settings__title {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: 0 0 var(--space-3);
  font-size: var(--font-size-lg);
}

.door-settings__row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-3);
  margin-bottom: var(--space-3);
}

.door-settings__row:last-child {
  margin-bottom: 0;
}

.door-settings__identity {
  min-width: 140px;
}

.door-settings__name {
  font-weight: 700;
}

.door-settings__label {
  flex: none;
  width: 72px;
  color: var(--text-2);
}

.door-settings__path {
  max-width: 360px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-3);
  font-size: var(--font-size-sm);
}

.door-settings__muted {
  color: var(--text-3);
  font-size: var(--font-size-sm);
}

.door-settings__ok {
  color: var(--color-success);
  font-size: var(--font-size-sm);
}

.door-settings__warn {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  background: color-mix(in oklab, var(--color-warning) 16%, var(--bg-base));
  color: var(--color-warning);
  font-size: var(--font-size-sm);
}

.door-settings__btn {
  border: 1px solid var(--border-subtle);
  background: var(--bg-base);
  color: var(--text-2);
  padding: var(--space-2) var(--space-4);
  border-radius: var(--radius-md);
  font-size: var(--font-size-sm);
  cursor: pointer;
  transition: color var(--motion-fast) var(--ease-standard),
    border-color var(--motion-fast) var(--ease-standard);
}

.door-settings__btn--active {
  border-color: var(--color-primary);
  color: var(--color-primary);
  background: var(--color-primary-soft);
}

.door-settings__btn--danger {
  border-color: var(--color-danger);
  color: var(--color-danger);
}

.door-settings__btn:disabled {
  opacity: 0.6;
  cursor: default;
}
</style>