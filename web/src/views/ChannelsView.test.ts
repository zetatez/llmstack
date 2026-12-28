import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ChannelsView from './ChannelsView.vue'
import channelsSource from './ChannelsView.vue?raw'
import { useAuthStore } from '../stores/auth'

const apiMocks = vi.hoisted(() => ({
  channelsApi: {
    listPage: vi.fn(),
    keysPage: vi.fn(),
    resetPenalties: vi.fn(),
  },
  syncApi: { now: vi.fn() },
}))
const messageMocks = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  confirm: vi.fn(),
}))

vi.mock('../api', () => apiMocks)
vi.mock('element-plus', async (importOriginal) => {
  const actual = await importOriginal<typeof import('element-plus')>()
  return {
    ...actual,
    ElMessage: {
      success: messageMocks.success,
      error: messageMocks.error,
      warning: messageMocks.warning,
    },
    ElMessageBox: { confirm: messageMocks.confirm },
  }
})

const channel = {
  id: 1,
  user_id: 2,
  name: 'openrouter',
  base_url: 'https://openrouter.ai/api',
  adapter: 'openai',
  priority: 0,
  weight: 1,
  timeout_ms: 60000,
  enabled: 1,
  health_state: 'cooldown',
  extra_headers: '',
  note: '',
  created_at: 1700000000,
  updated_at: 1700000000,
  key_count: 1,
  route_count: 2,
}

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
  apiMocks.channelsApi.listPage.mockResolvedValue({ items: [channel], total: 1 })
  apiMocks.channelsApi.keysPage.mockResolvedValue({
    items: [],
    total: 0,
    stats: { total: 0, enabled: 0, quota_exhausted: 0 },
  })
  apiMocks.channelsApi.resetPenalties.mockResolvedValue('ok')
})

afterEach(() => {
  document.body.innerHTML = ''
})

async function mountAs(role: 'user' | 'admin') {
  const auth = useAuthStore()
  auth.user = { id: 2, email: 'member@example.com', name: 'Member', role, status: 1 }
  const wrapper = mount(ChannelsView, { attachTo: document.body })
  await flushPromises()
  return wrapper
}

describe('ChannelsView', () => {
  it('shows Clear cooldowns to a normal logged-in user and clears with feedback + refresh', async () => {
    const wrapper = await mountAs('user')
    const btn = wrapper.findAll('button').find((b) => b.text().includes('Clear cooldowns'))
    expect(btn).toBeTruthy()
    expect(btn!.attributes('disabled')).toBeUndefined()

    const listCallsBefore = apiMocks.channelsApi.listPage.mock.calls.length
    await btn!.trigger('click')
    await flushPromises()

    expect(apiMocks.channelsApi.resetPenalties).toHaveBeenCalledTimes(1)
    expect(messageMocks.success).toHaveBeenCalledWith('Cooldowns cleared')
    // 成功后刷新渠道列表与当前 Key 池。
    expect(apiMocks.channelsApi.listPage.mock.calls.length).toBeGreaterThan(listCallsBefore)
    expect(apiMocks.channelsApi.keysPage).toHaveBeenCalled()
    wrapper.unmount()
  })

  it('reports failure when resetting cooldowns fails', async () => {
    apiMocks.channelsApi.resetPenalties.mockRejectedValueOnce({ response: { data: { error: 'forbidden' } } })
    const wrapper = await mountAs('user')
    const btn = wrapper.findAll('button').find((b) => b.text().includes('Clear cooldowns'))
    await btn!.trigger('click')
    await flushPromises()
    expect(messageMocks.error).toHaveBeenCalledWith('forbidden')
    wrapper.unmount()
  })

  it('keeps the key toolbar single-row on desktop and wraps at the narrow breakpoint', async () => {
    const block = channelsSource.slice(channelsSource.indexOf('.keys-toolbar {'), channelsSource.indexOf('.table-wrap {'))
    expect(block).toMatch(/\.keys-toolbar\s*\{[^}]*flex-wrap:\s*nowrap/)
    expect(channelsSource).toMatch(/@media \(max-width: 900px\)[\s\S]*\.keys-toolbar\s*\{[^}]*flex-wrap:\s*wrap/)
  })
})
