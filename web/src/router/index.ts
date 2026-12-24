import { createRouter, createWebHistory } from 'vue-router'
import type { NavigationGuard, RouteRecordRaw, Router } from 'vue-router'
import { useAuthStore } from '../stores/auth'

export const routes: RouteRecordRaw[] = [
    {
      path: '/login',
      name: 'login',
      component: () => import('../views/LoginView.vue'),
      meta: { guestOnly: true },
    },
    {
      path: '/register',
      name: 'register',
      component: () => import('../views/RegisterView.vue'),
      meta: { guestOnly: true },
    },
    {
      path: '/pending',
      name: 'pending',
      component: () => import('../views/PendingView.vue'),
      meta: { requiresAuth: true, pendingAllowed: true },
    },
    {
      path: '/',
      component: () => import('../layouts/AdminLayout.vue'),
      redirect: '/dashboard',
      meta: { requiresAuth: true },
      children: [
        { path: 'dashboard', name: 'dashboard', component: () => import('../views/DashboardView.vue'), meta: { title: 'Overview', requiresAuth: true } },
        { path: 'channels', name: 'channels', component: () => import('../views/ChannelsView.vue'), meta: { title: 'Channels', requiresAuth: true } },
        { path: 'model-routes', name: 'model-routes', component: () => import('../views/ModelRoutesView.vue'), meta: { title: 'Routes', requiresAuth: true } },
        { path: 'tokens', name: 'tokens', component: () => import('../views/TokensView.vue'), meta: { title: 'API Key', requiresAuth: true } },
        { path: 'logs', name: 'logs', component: () => import('../views/LogsView.vue'), meta: { title: 'Logs', requiresAuth: true } },
        { path: 'users', name: 'users', component: () => import('../views/UsersView.vue'), meta: { title: 'Users', requiresAuth: true, adminOnly: true } },
        { path: 'settings', name: 'settings', component: () => import('../views/SettingsView.vue'), meta: { title: 'Settings', requiresAuth: true, adminOnly: true } },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/dashboard' },
]

// 会话为 httpOnly Cookie，应用启动时通过 /api/auth/me 恢复一次身份。
export function createAuthGuard(): NavigationGuard {
  return async (to) => {
    const auth = useAuthStore()
    if (!auth.initialized) await auth.restore()

    const requiresAuth = to.matched.some((r) => r.meta.requiresAuth)
    const guestOnly = to.matched.some((r) => r.meta.guestOnly)

    const pendingAllowed = to.matched.some((r) => r.meta.pendingAllowed)

    if (guestOnly && auth.isAuthenticated) {
      return { name: auth.isApproved ? 'dashboard' : 'pending' }
    }
    if (requiresAuth && !auth.isAuthenticated) {
      return { name: 'login', query: { redirect: to.fullPath } }
    }
    // 新注册用户需等待管理员审批后才能进入工作区。
    if (auth.isAuthenticated && !auth.isApproved && !pendingAllowed) {
      return { name: 'pending' }
    }
    if (auth.isAuthenticated && auth.isApproved && to.name === 'pending') {
      return { name: 'dashboard' }
    }
    const adminOnly = to.matched.some((r) => r.meta.adminOnly)
    if (adminOnly && !auth.isAdmin) {
      return { name: 'dashboard' }
    }
    return true
  }
}

// 部署后旧的懒加载 chunk 会随镜像更新而消失；已打开的页面再点导航会 import 失败。
// 这里自动整页重载一次以拿到新版入口，避免“点击没反应，手动刷新才正常”。
export function installChunkReload(router: Router): void {
  router.onError((error, to) => {
    const msg = String((error as any)?.message || error || '')
    if (!/dynamically imported module|Importing a module script failed|Failed to fetch/i.test(msg)) return
    const key = 'llmstack_reload_at'
    const last = Number(sessionStorage.getItem(key) || 0)
    if (Date.now() - last < 10_000) return
    sessionStorage.setItem(key, String(Date.now()))
    window.location.assign(to?.fullPath || window.location.href)
  })
}

const router = createRouter({
  history: createWebHistory(),
  routes,
})
router.beforeEach(createAuthGuard())
installChunkReload(router)

export default router