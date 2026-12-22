<script lang="ts" setup>
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import TitleBar from '../components/TitleBar.vue'
import DoorAlertBanner from '../components/DoorAlertBanner.vue'
import BrandMark from '../components/BrandMark.vue'
import { useAppStore } from '../stores/app'
import { useDoorStore } from '../stores/door'

const store = useAppStore()
const door = useDoorStore()
const route = useRoute()

// 帮开门状态在应用壳初始化一次：全局提醒横幅与各页面共用同一份 Pinia 状态。
door.init()

// 侧栏菜单项
const menuItems = [
  { path: '/', label: '帮开门', icon: '🚪' },
  { path: '/settings', label: '设置', icon: '⚙' },
  // gen:menu
]

const collapsed = computed(() => store.sidebarCollapsed)
</script>

<template>
  <div class="shell" :class="{ 'shell--collapsed': collapsed }">
    <TitleBar />

    <div class="shell__body">
      <aside class="sidebar">
        <nav class="sidebar__nav">
          <router-link
            v-for="item in menuItems"
            :key="item.path"
            :to="item.path"
            class="sidebar__item"
            :class="{ 'sidebar__item--active': route.path === item.path }"
            :title="item.label"
          >
            <span class="sidebar__icon">
              <BrandMark v-if="item.path === '/'" :size="20" alt="" />
              <template v-else>{{ item.icon }}</template>
            </span>
            <span v-if="!collapsed" class="sidebar__label">{{ item.label }}</span>
          </router-link>
        </nav>

        <button class="sidebar__toggle" @click="store.toggleSidebar()">
          {{ collapsed ? '»' : '«' }}
        </button>
      </aside>

      <main class="content">
        <DoorAlertBanner />
        <transition name="fade" mode="out-in">
          <router-view :key="route.path" />
        </transition>
      </main>
    </div>
  </div>
</template>

<style scoped>
.shell {
  display: flex;
  flex-direction: column;
  height: 100vh;
  background: var(--bg-base);
  color: var(--text-1);
}

.shell__body {
  flex: 1;
  display: flex;
  min-height: 0;
}

/* 侧栏 */
.sidebar {
  display: flex;
  flex-direction: column;
  width: 200px;
  flex: none;
  background: var(--bg-raised);
  border-right: 1px solid var(--border-subtle);
  transition: width var(--motion-normal) var(--ease-standard);
}

.shell--collapsed .sidebar {
  width: 56px;
}

.sidebar__nav {
  flex: 1;
  padding: var(--space-2);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.sidebar__item {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  color: var(--text-2);
  white-space: nowrap;
  overflow: hidden;
  transition: background-color var(--motion-fast) var(--ease-standard),
    color var(--motion-fast) var(--ease-standard);
}

.sidebar__item:hover {
  background: var(--bg-hover);
  color: var(--text-1);
}

.sidebar__item--active {
  background: var(--color-primary-soft);
  color: var(--color-primary);
}

.sidebar__icon {
  flex: none;
  width: 20px;
  height: 20px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  text-align: center;
}

.sidebar__toggle {
  border: none;
  background: transparent;
  color: var(--text-3);
  padding: var(--space-3);
  cursor: pointer;
  border-top: 1px solid var(--border-subtle);
  transition: color var(--motion-fast) var(--ease-standard);
}

.sidebar__toggle:hover {
  color: var(--text-1);
}

/* 内容区 */
.content {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  padding: var(--space-6);
}

/* 路由切换过渡 */
.fade-enter-active,
.fade-leave-active {
  transition: opacity var(--motion-fast) var(--ease-standard),
    transform var(--motion-fast) var(--ease-standard);
}
.fade-enter-from {
  opacity: 0;
  transform: translateY(4px);
}
.fade-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}
</style>
