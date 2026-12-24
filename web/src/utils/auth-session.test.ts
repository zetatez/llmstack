import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { adminApi, setUnauthorizedHandler } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { createUnauthorizedHandler, installUnauthorizedHandler } from './auth-session'

describe('installUnauthorizedHandler', () => {
  let replace: ReturnType<typeof vi.fn>

  beforeEach(() => {
    setActivePinia(createPinia())
    replace = vi.fn(() => Promise.resolve())
    setUnauthorizedHandler(null)
  })

  it('clears auth and redirects once on 401, preserving current path', () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const auth = useAuthStore()
    auth.user = { id: 1, email: 'u@example.com' }
    const router = { currentRoute: { value: { name: 'logs', fullPath: '/logs?page=2' } }, replace } as any

    const handler = createUnauthorizedHandler(router, pinia)
    handler()
    handler()

    expect(auth.isAuthenticated).toBe(false)
    expect(replace).toHaveBeenCalledTimes(1)
    expect(replace).toHaveBeenCalledWith({ name: 'login', query: { redirect: '/logs?page=2' } })
  })

  it('handles 401 through the admin API interceptor', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const auth = useAuthStore()
    auth.user = { id: 1, email: 'u@example.com' }
    const router = { currentRoute: { value: { name: 'tokens', fullPath: '/tokens' } }, replace } as any

    const dispose = installUnauthorizedHandler(router, pinia)
    await expect(
      adminApi.get('/tokens', {
        adapter: () => Promise.reject({ response: { status: 401 } }),
      }),
    ).rejects.toMatchObject({ response: { status: 401 } })

    expect(auth.isAuthenticated).toBe(false)
    expect(replace).toHaveBeenCalledWith({ name: 'login', query: { redirect: '/tokens' } })
    dispose()
    setUnauthorizedHandler(null)
  })
})
