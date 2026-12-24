import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import AdminLayout from './AdminLayout.vue'
import { useAuthStore } from '../stores/auth'

const authMocks = vi.hoisted(() => ({
  login: vi.fn(),
  register: vi.fn(),
  logout: vi.fn(),
  fetchMe: vi.fn(),
}))

vi.mock('../api/auth', () => authMocks)
vi.mock('element-plus', async (importOriginal) => {
  const actual = await importOriginal<typeof import('element-plus')>()
  return { ...actual, ElMessage: { success: vi.fn(), error: vi.fn(), warning: vi.fn() } }
})

const Stub = { template: '<div>stub</div>' }

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
})

describe('AdminLayout', () => {
  it('shows current user email and logs out to /login', async () => {
    authMocks.logout.mockResolvedValue(undefined)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/dashboard', name: 'dashboard', component: Stub },
        { path: '/login', name: 'login', component: Stub },
      ],
    })
    await router.push('/dashboard')
    await router.isReady()

    const auth = useAuthStore()
    auth.user = { id: 1, email: 'owner@example.com', role: 'user' }

    const wrapper = mount(AdminLayout, { global: { plugins: [router] } })
    expect(wrapper.text()).toContain('owner@example.com')
    expect(wrapper.text()).not.toContain('Settings')

    const logoutButton = wrapper.findAll('button').find((b) => b.text().includes('Logout'))
    expect(logoutButton).toBeTruthy()
    await logoutButton!.trigger('click')
    await flushPromises()

    expect(authMocks.logout).toHaveBeenCalledTimes(1)
    expect(auth.isAuthenticated).toBe(false)
    expect(router.currentRoute.value.path).toBe('/login')
  })
})

describe('admin menu', () => {
  it('shows Settings for the admin account', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/dashboard', name: 'dashboard', component: Stub }],
    })
    await router.push('/dashboard')
    await router.isReady()
    const auth = useAuthStore()
    auth.user = { id: 1, email: 'admin', role: 'admin' }
    const wrapper = mount(AdminLayout, { global: { plugins: [router] } })
    expect(wrapper.text()).toContain('Settings')
  })
})
