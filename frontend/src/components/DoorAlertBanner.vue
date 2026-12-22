<script lang="ts" setup>
import { computed } from 'vue'
import { useDoorStore } from '../stores/door'
import { requestStatusText, type Alert } from '../lib/door'
import DoorAvatar from './DoorAvatar.vue'

const store = useDoorStore()

const alerts = computed<Alert[]>(() => store.state.alerts ?? [])
const visible = computed(() => store.state.logged_in && alerts.value.length > 0)
const connected = computed(() => store.state.connection === 'connected')

function scopeText(alert: Alert): string {
  return alert.scope === 'member' ? '点名你' : '全员求助'
}

async function onAccept(alert: Alert) {
  await store.accept(alert.request_id)
}

async function onOpen(alert: Alert) {
  await store.open(alert.request_id)
}
</script>

<template>
  <section v-if="visible" class="banner" aria-live="assertive">
    <article
      v-for="alert in alerts"
      :key="alert.request_id"
      class="banner__item"
      :class="{ 'banner__item--ringing': alert.ringing }"
    >
      <DoorAvatar :name="alert.requester_name" :url="alert.requester_avatar_url" :size="44" />
      <div class="banner__main">
        <div class="banner__headline">
          <span class="banner__name">{{ alert.requester_name }}</span>
          <span class="banner__tag">{{ scopeText(alert) }}</span>
          <span class="banner__status">{{ requestStatusText(alert) }}</span>
        </div>
        <p class="banner__message">{{ alert.message }}</p>
      </div>
      <div class="banner__actions">
        <button
          v-if="alert.can_accept"
          class="banner__btn banner__btn--primary"
          type="button"
          :disabled="!connected || store.actionPending === alert.request_id"
          @click="onAccept(alert)"
        >
          我来开
        </button>
        <button
          v-if="alert.can_open"
          class="banner__btn"
          type="button"
          :disabled="!connected || store.actionPending === alert.request_id"
          @click="onOpen(alert)"
        >
          已开门
        </button>
      </div>
    </article>
  </section>
</template>

<style scoped>
.banner {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin-bottom: var(--space-4);
}

.banner__item {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border: 1px solid var(--color-warning);
  border-left-width: 4px;
  border-radius: var(--radius-lg);
  background: var(--bg-raised);
  box-shadow: var(--shadow-md);
}

.banner__item--ringing {
  animation: banner-pulse 1.2s var(--ease-in-out) infinite;
}

@keyframes banner-pulse {
  0%,
  100% {
    box-shadow: var(--shadow-md);
  }
  50% {
    box-shadow: var(--shadow-lg);
  }
}

.banner__main {
  flex: 1 1 160px;
  min-width: 0;
}

.banner__headline {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-bottom: var(--space-1);
}

.banner__name {
  font-weight: 700;
  color: var(--text-1);
}

.banner__tag {
  white-space: nowrap;
  padding: 1px var(--space-2);
  border-radius: var(--radius-full);
  background: var(--color-primary-soft);
  color: var(--color-primary);
  font-size: var(--font-size-xs);
  font-weight: 600;
}

.banner__status {
  color: var(--color-warning);
  font-size: var(--font-size-xs);
  white-space: nowrap;
}

.banner__message {
  margin: 0;
  color: var(--text-2);
  font-size: var(--font-size-sm);
  word-break: break-word;
}

.banner__actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  flex: none;
  margin-left: auto;
}

@media (max-width: 720px) {
  .banner__actions {
    width: 100%;
    justify-content: flex-end;
  }
}

.banner__btn {
  border: 1px solid var(--border-strong);
  background: var(--bg-base);
  color: var(--text-1);
  padding: var(--space-2) var(--space-4);
  border-radius: var(--radius-md);
  font-size: var(--font-size-sm);
  font-weight: 600;
  cursor: pointer;
  transition: opacity var(--motion-fast) var(--ease-standard);
}

.banner__btn--primary {
  border-color: var(--color-primary);
  background: var(--color-primary);
  color: var(--color-on-danger);
}

.banner__btn:disabled {
  opacity: 0.5;
  cursor: default;
}
</style>