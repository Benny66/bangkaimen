<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { avatarToneOf, initialsOf } from '../lib/display'

const props = withDefaults(
  defineProps<{
    name: string
    url?: string
    size?: number
  }>(),
  { url: '', size: 44 },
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
  color: #fff;
  font-weight: 700;
  line-height: 1;
  user-select: none;
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.28);
}

.avatar--image {
  background: #e6ebf5;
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
  background: linear-gradient(135deg, #3b82f6, #60a5fa);
}

.avatar-tone-1 {
  background: linear-gradient(135deg, #0d9488, #2dd4bf);
}

.avatar-tone-2 {
  background: linear-gradient(135deg, #ea8a1f, #fbbf24);
}

.avatar-tone-3 {
  background: linear-gradient(135deg, #e05276, #fb7185);
}

.avatar-tone-4 {
  background: linear-gradient(135deg, #7c5cf0, #a78bfa);
}

.avatar-tone-5 {
  background: linear-gradient(135deg, #52627a, #8494ab);
}
</style>