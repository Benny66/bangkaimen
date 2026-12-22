<script lang="ts" setup>
import { computed, ref, watch } from 'vue'
import { avatarToneOf, initialsOf } from '../lib/door'

const props = withDefaults(
  defineProps<{
    name: string
    url?: string
    size?: number
  }>(),
  { url: '', size: 40 },
)

const failed = ref(false)
watch(
  () => props.url,
  () => {
    failed.value = false
  },
)

const showImage = computed(() => Boolean(props.url) && !failed.value)
const boxStyle = computed(() => ({
  width: `${props.size}px`,
  height: `${props.size}px`,
  fontSize: `${Math.max(13, Math.round(props.size * 0.4))}px`,
}))
const toneClass = computed(() => `avatar-tone-${avatarToneOf(props.name)}`)
</script>

<template>
  <span
    class="avatar"
    :class="showImage ? 'avatar--image' : toneClass"
    :style="boxStyle"
    aria-hidden="true"
  >
    <img v-if="showImage" :src="url" alt="" loading="lazy" @error="failed = true" />
    <span v-else class="avatar__initial">{{ initialsOf(name) }}</span>
  </span>
</template>

<style scoped>
.avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  border-radius: 50%;
  overflow: hidden;
  color: var(--color-on-danger);
  font-weight: 700;
  line-height: 1;
  user-select: none;
  box-shadow: inset 0 0 0 1px var(--border-strong);
}

.avatar--image {
  background: var(--bg-hover);
}

.avatar img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.avatar__initial {
  transform: translateY(-0.02em);
}

.avatar-tone-0 {
  background: linear-gradient(135deg, var(--color-primary-700), var(--color-primary-400));
}

.avatar-tone-1 {
  background: linear-gradient(135deg, var(--color-success), var(--color-primary-400));
}

.avatar-tone-2 {
  background: linear-gradient(135deg, var(--color-warning), var(--color-primary-400));
}

.avatar-tone-3 {
  background: linear-gradient(135deg, var(--color-danger), var(--color-warning));
}

.avatar-tone-4 {
  background: linear-gradient(135deg, var(--color-primary-800), var(--color-primary-300));
}

.avatar-tone-5 {
  background: linear-gradient(135deg, var(--text-3), var(--text-2));
}
</style>