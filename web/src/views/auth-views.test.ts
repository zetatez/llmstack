import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import LoginView from './LoginView.vue'
import RegisterView from './RegisterView.vue'
import { useAuthStore } from '../stores/auth'

const authMocks = vi.hoisted(() => ({
  login: vi.fn(),
  register: vi.fn(),
  sendRegisterCode: vi.fn(),
  logout: vi.fn(),
  fetchMe: vi.fn(),
}))

vi.mock('../api/auth', () => authMocks)
vi.mock('element-plus', async (importOriginal) => {
  const actual = await importOriginal<typeof import('element-plus')>()
  return { ...actual, ElMessage: { success: vi.fn(), error: vi.fn(), warning: vi.fn() } }
})

const Stub = { template: '<div />' }

async function makeRouter(initial: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/login', name: 'login', component: LoginView },
      { path: '/register', name: 'register', component: RegisterView },
      { path: '/dashboard', name: 'dashboard', component: Stub },
      { path: '/logs', name: 'logs', component: Stub },
    ],
  })
  await router.push(initial)
  await router.isReady()
  return router
}

async function setInput(wrapper: ReturnType<typeof mount>, index: number, value: string) {
  const input = wrapper.findAll('input')[index]
  await input.setValue(value)
}

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
})

describe('LoginView', () => {
  it('renders password input as type=password and validates short passwords', async () => {
    const router = await makeRouter('/login')
    const wrapper = mount(LoginView, { global: { plugins: [router] } })

    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
    await setInput(wrapper, 0, 'user@example.com')
    await setInput(wrapper, 1, '1234567')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(authMocks.login).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('at least 8')
  })

  it('allows signing in with the default admin identifier', async () => {
    authMocks.login.mockResolvedValue({ id: 1, email: 'admin' })
    const router = await makeRouter('/login')
    const wrapper = mount(LoginView, { global: { plugins: [router] } })

    await setInput(wrapper, 0, 'admin')
    await setInput(wrapper, 1, 'AAaa00__')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(authMocks.login).toHaveBeenCalledWith({ email: 'admin', password: 'AAaa00__' })
    expect(router.currentRoute.value.path).toBe('/dashboard')
  })

  it('shows credential error on 401 and does not navigate', async () => {
    authMocks.login.mockRejectedValue({ response: { status: 401 } })
    const router = await makeRouter('/login')
    const wrapper = mount(LoginView, { global: { plugins: [router] } })

    await setInput(wrapper, 0, 'user@example.com')
    await setInput(wrapper, 1, 'password123')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(authMocks.login).toHaveBeenCalledWith({ email: 'user@example.com', password: 'password123' })
    expect(wrapper.text()).toContain('Incorrect email or password')
    expect(router.currentRoute.value.path).toBe('/login')
  })

  it('disables submit while pending and redirects safely after login', async () => {
    let resolveLogin!: (user: { id: number; email: string }) => void
    authMocks.login.mockReturnValue(new Promise((resolve) => { resolveLogin = resolve }))
    const router = await makeRouter('/login?redirect=/logs?page=2')
    const wrapper = mount(LoginView, { global: { plugins: [router] } })

    await setInput(wrapper, 0, 'user@example.com')
    await setInput(wrapper, 1, 'password123')
    await wrapper.find('form').trigger('submit')

    expect(wrapper.find('button[type="submit"]').attributes('disabled')).toBeDefined()
    resolveLogin({ id: 1, email: 'user@example.com' })
    await flushPromises()

    expect(useAuthStore().user).toEqual({ id: 1, email: 'user@example.com' })
    expect(router.currentRoute.value.fullPath).toBe('/logs?page=2')
  })

  it('ignores unsafe redirect values after login', async () => {
    authMocks.login.mockResolvedValue({ id: 1, email: 'user@example.com' })
    const router = await makeRouter('/login?redirect=//evil.com')
    const wrapper = mount(LoginView, { global: { plugins: [router] } })

    await setInput(wrapper, 0, 'user@example.com')
    await setInput(wrapper, 1, 'password123')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(router.currentRoute.value.fullPath).toBe('/dashboard')
  })
})

describe('RegisterView', () => {
  it('sends a verification code and registers a new user with an invite code', async () => {
    authMocks.sendRegisterCode.mockResolvedValue(undefined)
    authMocks.register.mockResolvedValue({ id: 2, email: 'new@example.com' })
    const router = await makeRouter('/register?invite=INVITE-1')
    const wrapper = mount(RegisterView, { global: { plugins: [router] } })

    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
    expect((wrapper.findAll('input')[2].element as HTMLInputElement).value).toBe('INVITE-1')
    await setInput(wrapper, 0, ' New User ')
    await setInput(wrapper, 1, ' new@example.com ')
    await wrapper.findAll('button')[0].trigger('click')
    await flushPromises()
    expect(authMocks.sendRegisterCode).toHaveBeenCalledWith('new@example.com', 'INVITE-1')

    await setInput(wrapper, 3, '123456')
    await setInput(wrapper, 4, 'password123')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(authMocks.register).toHaveBeenCalledWith({
      name: 'New User',
      email: 'new@example.com',
      password: 'password123',
      code: '123456',
      invite_code: 'INVITE-1',
    })
    expect(useAuthStore().isAuthenticated).toBe(true)
    expect(router.currentRoute.value.path).toBe('/dashboard')
  })

  it('shows friendly message when email already exists', async () => {
    authMocks.register.mockRejectedValue({ response: { status: 409 } })
    const router = await makeRouter('/register')
    const wrapper = mount(RegisterView, { global: { plugins: [router] } })

    await setInput(wrapper, 0, 'Dup User')
    await setInput(wrapper, 1, 'dup@example.com')
    await setInput(wrapper, 2, 'INVITE-2')
    await setInput(wrapper, 3, '123456')
    await setInput(wrapper, 4, 'password123')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('already registered')
    expect(router.currentRoute.value.path).toBe('/register')
  })

  it('shows network error distinctly', async () => {
    authMocks.register.mockRejectedValue(new Error('offline'))
    const router = await makeRouter('/register')
    const wrapper = mount(RegisterView, { global: { plugins: [router] } })

    await setInput(wrapper, 0, 'New User')
    await setInput(wrapper, 1, 'new@example.com')
    await setInput(wrapper, 2, 'INVITE-3')
    await setInput(wrapper, 3, '123456')
    await setInput(wrapper, 4, 'password123')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('network')
  })

  it('links back to login while preserving redirect query', async () => {
    const router = await makeRouter('/register?redirect=/tokens')
    const wrapper = mount(RegisterView, { global: { plugins: [router] } })
    expect(wrapper.find('a').attributes('href')).toContain('redirect=/tokens')
  })
})
