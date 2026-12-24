import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from './auth'

const authMocks = vi.hoisted(() => ({
  login: vi.fn(),
  register: vi.fn(),
  sendRegisterCode: vi.fn(),
  logout: vi.fn(),
  fetchMe: vi.fn(),
}))

vi.mock('../api/auth', () => authMocks)

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
})

describe('useAuthStore', () => {
  it('restores the session once and deduplicates concurrent restores', async () => {
    authMocks.fetchMe.mockResolvedValue({ id: 1, email: 'saved@example.com' })
    const auth = useAuthStore()

    await Promise.all([auth.restore(), auth.restore()])

    expect(authMocks.fetchMe).toHaveBeenCalledTimes(1)
    expect(auth.isAuthenticated).toBe(true)
    expect(auth.user).toEqual({ id: 1, email: 'saved@example.com' })
    expect(auth.initialized).toBe(true)
  })

  it('becomes unauthenticated when /me returns 401 or network fails', async () => {
    authMocks.fetchMe.mockRejectedValueOnce({ response: { status: 401 } })
    const auth = useAuthStore()
    await auth.restore()
    expect(auth.isAuthenticated).toBe(false)
    expect(auth.initialized).toBe(true)

    setActivePinia(createPinia())
    authMocks.fetchMe.mockRejectedValueOnce(new Error('offline'))
    const second = useAuthStore()
    await second.restore()
    expect(second.isAuthenticated).toBe(false)
    expect(second.initialized).toBe(true)
  })

  it('logs out via API and clears state even if logout request fails', async () => {
    authMocks.logout.mockRejectedValue(new Error('network'))
    const auth = useAuthStore()
    auth.user = { id: 1, email: 'u@example.com' }

    await auth.signOut()

    expect(authMocks.logout).toHaveBeenCalledTimes(1)
    expect(auth.isAuthenticated).toBe(false)
    expect(auth.user).toBeNull()
  })

  it('marks session initialized after sign in', async () => {
    authMocks.login.mockResolvedValue({ id: 3, email: 'login@example.com' })
    const auth = useAuthStore()
    await auth.signIn({ email: 'login@example.com', password: 'password123' })
    expect(auth.isAuthenticated).toBe(true)
    expect(auth.initialized).toBe(true)
  })
})
