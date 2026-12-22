<script setup lang="ts">
import { computed } from 'vue'
import AvatarImage from './AvatarImage.vue'
import {
  formatTime,
  requestStatusText,
  requestTargetLabel,
} from '../lib/display'
import type { DoorRequest } from '../protocol'

const props = withDefaults(
  defineProps<{
    request: DoorRequest
    own: boolean
    remainingSeconds: number | null
    canCancel?: boolean
    cancelling?: boolean
    nowMs?: number
  }>(),
  { canCancel: false, cancelling: false, nowMs: 0 },
)

const emit = defineEmits<{
  (e: 'cancel'): void
}>()

const active = computed(
  () => props.request.status === 'pending' || props.request.status === 'accepted',
)
const statusText = computed(() => requestStatusText(props.request, props.own))
const targetLabel = computed(() => requestTargetLabel(props.request))
const cardClass = computed(() => [
  `request-card--${props.request.status}`,
  { 'request-card--own': props.own, 'request-card--live': active.value },
])
const hasCountdown = computed(() => active.value && props.remainingSeconds !== null)
</script>

<template>
  <article class="request-card" :class="cardClass">
    <header class="request-card__head">
      <div class="request-card__who">
        <span v-if="props.own" class="request-card__icon" aria-hidden="true">
          <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 3v3M12 18v3M3 12h3M18 12h3M5.6 5.6l2.1 2.1M16.3 16.3l2.1 2.1M18.4 5.6l-2.1 2.1M7.7 16.3l-2.1 2.1" />
            <circle cx="12" cy="12" r="3.2" />
          </svg>
        </span>
        <AvatarImage
          v-else
          :name="props.request.requester_name"
          :url="props.request.requester_avatar_url"
          :size="34"
        />
        <div class="request-card__titles">
          <p class="request-card__title">
            {{ props.own ? '我的求助' : `${props.request.requester_name} 的求助` }}
          </p>
          <p class="request-card__meta">
            {{ targetLabel }}
            <span aria-hidden="true">·</span>
            {{ formatTime(props.request.created_at, props.nowMs || undefined) }}
          </p>
        </div>
        <span class="request-card__status" :class="`request-card__status--${props.request.status}`">
          {{ statusText }}
        </span>
      </div>
    </header>

    <p class="request-card__message">{{ props.request.message }}</p>

    <footer v-if="hasCountdown || props.canCancel" class="request-card__foot">
      <span v-if="hasCountdown" class="countdown">
        <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="9" />
          <path d="M12 7v5l3 2" />
        </svg>
        剩余 {{ props.remainingSeconds }} 秒
      </span>
      <span v-else class="request-card__spacer"></span>

      <button
        v-if="props.canCancel"
        class="cancel-btn"
        type="button"
        :disabled="props.cancelling"
        @click="emit('cancel')"
      >
        {{ props.cancelling ? '取消中…' : '取消求助' }}
      </button>
    </footer>
  </article>
</template>

<style scoped>
.request-card {
  border-radius: 18px;
  padding: 14px;
  border: 1px solid var(--border);
  background: var(--surface);
  box-shadow: 0 8px 22px rgba(22, 40, 76, 0.06);
}

.request-card--own.request-card--live {
  border-color: #bfd4ff;
  background: linear-gradient(180deg, #f7faff, #ffffff);
  box-shadow: 0 10px 26px rgba(37, 99, 235, 0.12);
}

.request-card--accepted {
  border-color: #b7e4c7;
  background: linear-gradient(180deg, #f4fcf7, #ffffff);
}

.request-card--opened {
  border-color: #bbf0cf;
  background: #f6fdf8;
}

.request-card--cancelled,
.request-card--expired {
  background: var(--surface-soft);
  box-shadow: none;
}

.request-card__head {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.request-card__who {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.request-card__icon {
  flex: 0 0 auto;
  width: 34px;
  height: 34px;
  border-radius: 12px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  background: linear-gradient(135deg, #2563eb, #38bdf8);
}

.request-card__titles {
  flex: 1 1 auto;
  min-width: 0;
}

.request-card__title {
  margin: 0;
  font-size: 14px;
  font-weight: 700;
  color: var(--text-strong);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.request-card__meta {
  margin: 2px 0 0;
  font-size: 12px;
  color: var(--text-faint);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.request-card__status {
  flex: 0 1 auto;
  max-width: 48%;
  text-align: right;
  font-size: 13px;
  font-weight: 700;
  line-height: 1.4;
  color: var(--primary);
}

.request-card__status--accepted {
  color: #15803d;
}

.request-card__status--opened {
  color: #15803d;
}

.request-card__status--cancelled {
  color: var(--text-muted);
}

.request-card__status--expired {
  color: #b45309;
}

.request-card__message {
  margin: 12px 0 0;
  padding: 10px 12px;
  border-radius: 12px;
  background: var(--surface-soft);
  color: var(--text-strong);
  font-size: 15px;
  line-height: 1.5;
  word-break: break-word;
}

.request-card__foot {
  margin-top: 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-height: 44px;
}

.request-card__spacer {
  flex: 1 1 auto;
}

.countdown {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}

.cancel-btn {
  min-height: 44px;
  padding: 0 18px;
  border-radius: 12px;
  border: 1px solid #fecdd3;
  background: #fff5f6;
  color: #be123c;
  font-size: 14px;
  font-weight: 700;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  transition: transform 0.1s ease, opacity 0.15s ease;
}

.cancel-btn:active:not(:disabled) {
  transform: scale(0.97);
}

.cancel-btn:disabled {
  opacity: 0.6;
  cursor: default;
}
</style>