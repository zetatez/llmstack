import type { Router } from 'vue-router'
import type { Pinia } from 'pinia'
import { setUnauthorizedHandler } from '../api/client'
import { useAuthStore } from '../stores/auth'

/**
 * 统一处理业务 API 的 401：清空认证状态并跳转登录页，保留安全的当前路径。
 * 并发请求收到多个 401 时只触发一次跳转，避免请求风暴/重复导航。
 */
export function createUnauthorizedHandler(router: Router, pinia: Pinia): () => void {
  const auth = useAuthStore(pinia)
  let redirecting = false

  return () => {
    if (!auth.isAuthenticated || redirecting) return
    const current = router.currentRoute.value
    const redirect = current.fullPath
    auth.reset()
    if (current.name === 'login' || current.name === 'register') return
    redirecting = true
    const query = redirect && redirect !== '/' ? { redirect } : undefined
    void router.replace({ name: 'login', query }).finally(() => {
      redirecting = false
    })
  }
}

export function installUnauthorizedHandler(router: Router, pinia: Pinia): () => void {
  const handler = createUnauthorizedHandler(router, pinia)
  setUnauthorizedHandler(handler)
  return () => setUnauthorizedHandler(null)
}
