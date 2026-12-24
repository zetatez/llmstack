import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { routes, createAuthGuard } from './index'

const authMocks = vi.hoisted(() => ({
  login: vi.fn(),
  register: vi.fn(),
  sendRegisterCode: vi.fn(),
  logout: vi.fn(),
  fetchMe: vi.fn(),
}))

vi.mock('../api/auth', () => authMocks)

function makeRouter() {
  const router = createRouter({ history: createMemoryHistory(), routes })
  router.beforeEach(createAuthGuard())
  return router
}

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
})

describe('auth route guard', () => {
  it('redirects unauthenticated protected routes to /login with redirect query', async () => {
    authMocks.fetchMe.mockResolvedValue(null)
    const router = makeRouter()

    await router.push('/logs?page=2')
    expect(router.currentRoute.value.name).toBe('login')
    expect(router.currentRoute.value.query.redirect).toBe('/logs?page=2')
  })

  it('allows authenticated users to access protected routes', async () => {
    authMocks.fetchMe.mockResolvedValue({ id: 1, email: 'u@example.com' })
    const router = makeRouter()

    await router.push('/dashboard')
    expect(router.currentRoute.value.name).toBe('dashboard')
  })

  it('redirects authenticated users away from /login and /register to home', async () => {
    authMocks.fetchMe.mockResolvedValue({ id: 1, email: 'u@example.com' })

    const r1 = makeRouter()
    await r1.push('/login')
    expect(r1.currentRoute.value.name).toBe('dashboard')

    setActivePinia(createPinia())
    const r2 = makeRouter()
    await r2.push('/register')
    expect(r2.currentRoute.value.name).toBe('dashboard')
  })

  it('only calls /me once across multiple navigations', async () => {
    authMocks.fetchMe.mockResolvedValue({ id: 1, email: 'u@example.com' })
    const router = makeRouter()

    await router.push('/dashboard')
    await router.push('/channels')
    await router.push('/logs')

    expect(authMocks.fetchMe).toHaveBeenCalledTimes(1)
    expect(router.currentRoute.value.name).toBe('logs')
  })
})

describe('admin-only routes', () => {
  it('redirects normal users from /settings to dashboard', async () => {
    authMocks.fetchMe.mockResolvedValue({ id: 1, email: 'u@example.com', role: 'user' })
    const router = makeRouter()
    await router.push('/settings')
    expect(router.currentRoute.value.name).toBe('dashboard')
  })

  it('allows admin account to access /settings', async () => {
    authMocks.fetchMe.mockResolvedValue({ id: 1, email: 'admin', role: 'admin' })
    const router = makeRouter()
    await router.push('/settings')
    expect(router.currentRoute.value.name).toBe('settings')
  })
})
