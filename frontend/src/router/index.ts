import { createRouter, createWebHashHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'

// 路由骨架：首页为帮开门主界面，设置页承载主题/数据与帮开门账号设置。
const routes: RouteRecordRaw[] = [
  {
    path: '/',
    name: 'home',
    component: () => import('../views/DoorDashboard.vue'),
    meta: { title: '帮开门' },
  },
  {
    path: '/settings',
    name: 'settings',
    component: () => import('../views/Settings.vue'),
    meta: { title: '设置' },
  },
// gen:route
]

const router = createRouter({
  // Wails 打包后是 file:// 协议，用 hash 历史避免路由刷新 404。
  history: createWebHashHistory(),
  routes,
})

export default router
