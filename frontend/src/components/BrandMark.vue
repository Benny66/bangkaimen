<script lang="ts" setup>
// 帮开门品牌标识：仅引用由 assets/brand/logo.svg 派生的唯一 SVG 资产。
import logoUrl from '../assets/logo.svg'

const props = withDefaults(
  defineProps<{
    size?: number
    alt?: string
  }>(),
  {
    size: 24,
    alt: '帮开门',
  },
)
</script>

<template>
  <img
    class="brand-mark"
    :src="logoUrl"
    :width="props.size"
    :height="props.size"
    :alt="props.alt"
    draggable="false"
  />
</template>

<style scoped>
.brand-mark {
  display: block;
  flex: none;
  border-radius: 24%;
  object-fit: contain;
  user-select: none;
}
</style>
