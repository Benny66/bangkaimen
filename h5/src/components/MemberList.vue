<script setup lang="ts">
import AvatarImage from './AvatarImage.vue'
import { PRESENCE_TEXT, type Member } from '../protocol'

const props = defineProps<{
  members: Member[]
  meId: number
  disabled: boolean
}>()

const emit = defineEmits<{
  (e: 'select', member: Member): void
}>()

function isSelf(member: Member): boolean {
  return member.id === props.meId
}

function onSelect(member: Member): void {
  if (props.disabled || isSelf(member)) return
  emit('select', member)
}
</script>

<template>
  <ul class="members">
    <li v-for="member in props.members" :key="member.id">
      <button
        class="member"
        :class="[`member--${member.presence}`, { 'member--self': isSelf(member) }]"
        type="button"
        :disabled="props.disabled || isSelf(member)"
        :aria-label="`${member.english_name}，${PRESENCE_TEXT[member.presence] || member.presence}${isSelf(member) ? '，我' : ''}`"
        @click="onSelect(member)"
      >
        <AvatarImage :name="member.english_name" :url="member.avatar_url" :size="44" />
        <span class="member__info">
          <span class="member__name-row">
            <span class="member__name">{{ member.english_name }}</span>
            <span v-if="isSelf(member)" class="me-tag">我</span>
          </span>
          <span class="member__status">
            <span class="status-dot" :class="`status-dot--${member.presence}`" aria-hidden="true"></span>
            {{ PRESENCE_TEXT[member.presence] || member.presence }}
          </span>
        </span>
        <span v-if="!isSelf(member)" class="member__action" aria-hidden="true">
          点名
          <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
            <path d="m9 6 6 6-6 6" />
          </svg>
        </span>
      </button>
    </li>
  </ul>
</template>

<style scoped>
.members {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.member {
  box-sizing: border-box;
  width: 100%;
  min-height: 64px;
  padding: 10px 12px;
  display: flex;
  align-items: center;
  gap: 12px;
  border: 1px solid var(--border);
  border-radius: 16px;
  background: var(--surface);
  color: var(--text);
  text-align: left;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  transition: transform 0.1s ease, border-color 0.15s ease, box-shadow 0.15s ease;
}

.member:active:not(:disabled) {
  transform: scale(0.99);
  border-color: #bfd2ff;
  box-shadow: 0 6px 16px rgba(37, 99, 235, 0.1);
}

.member:disabled {
  cursor: default;
}

.member:disabled:not(.member--self) {
  opacity: 0.62;
}

.member--self {
  background: var(--surface-soft);
  border-style: dashed;
}

.member--at_desk {
  border-left: 3px solid #16a34a;
}

.member--away {
  border-left: 3px solid #d97706;
}

.member--dnd {
  border-left: 3px solid #dc2626;
}

.member--offline {
  border-left: 3px solid #cbd5e1;
}

.member__info {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.member__name-row {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.member__name {
  font-size: 16px;
  font-weight: 700;
  color: var(--text-strong);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.me-tag {
  flex: 0 0 auto;
  padding: 1px 7px;
  border-radius: 999px;
  background: #e0ecff;
  color: #1d4ed8;
  font-size: 11px;
  font-weight: 700;
  line-height: 1.5;
}

.member__status {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: var(--text-muted);
  white-space: nowrap;
}

.status-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex: 0 0 auto;
}

.status-dot--at_desk {
  background: #16a34a;
  box-shadow: 0 0 0 3px rgba(22, 163, 74, 0.14);
}

.status-dot--away {
  background: #d97706;
  box-shadow: 0 0 0 3px rgba(217, 119, 6, 0.14);
}

.status-dot--dnd {
  background: #dc2626;
  box-shadow: 0 0 0 3px rgba(220, 38, 38, 0.14);
}

.status-dot--offline {
  background: #94a3b8;
  box-shadow: 0 0 0 3px rgba(148, 163, 184, 0.16);
}

.member__action {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 5px 7px 5px 9px;
  border-radius: 999px;
  background: var(--surface-soft);
  color: var(--primary);
  font-size: 12px;
  font-weight: 600;
}
</style>