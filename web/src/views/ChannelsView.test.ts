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
    removeKey: vi.fn(),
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
  apiMocks.channelsApi.removeKey.mockResolvedValue(undefined)
  messageMocks.confirm.mockResolvedValue('confirm')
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

  it('labels the key pool row delete action as Delete and keeps danger styling', async () => {
    apiMocks.channelsApi.keysPage.mockResolvedValue({
      items: [{
        id: 11, channel_id: 1, name: 'main', source: '', remark: '', masked: 'sk-***abcd',
        key_tail: 'abcd', has_ak: false, ak_masked: '', sk_masked: '', enabled: 1,
        effective_enabled: 1, weight: 1, last_used_at: 0, quota_exhausted: 0,
        quota_exhausted_at: 0, user_id: 2, user_email: 'member@example.com',
      }],
      total: 1,
      stats: { total: 1, enabled: 1, quota_exhausted: 0 },
    })
    const wrapper = await mountAs('user')

    const keyActionButtons = wrapper.findAll('.actions-col button')
    expect(keyActionButtons.some((b) => b.text().trim() === 'Remove')).toBe(false)
    const deleteBtn = keyActionButtons.find((b) => b.text().trim() === 'Delete')
    expect(deleteBtn).toBeTruthy()
    expect(deleteBtn!.classes()).toContain('el-button--danger')

    await deleteBtn!.trigger('click')
    await flushPromises()
    expect(messageMocks.confirm).toHaveBeenCalledWith('Delete key "main"?', 'Delete Key', { type: 'warning' })
    expect(apiMocks.channelsApi.removeKey).toHaveBeenCalledWith(11)
    expect(messageMocks.success).toHaveBeenCalledWith('Deleted')
    wrapper.unmount()
  })

  it('keeps table cells single-line and columns compact in both key pool and channels tables', async () => {
    // 单元格与关键内联元素统一不换行、超长文本用省略号截断。
    expect(channelsSource).toMatch(/\.keys-table :deep\(\.el-table \.cell\)\s*\{[^}]*white-space:\s*nowrap/)
    expect(channelsSource).toMatch(/\.channels-table :deep\(\.el-table \.cell\)\s*\{[^}]*white-space:\s*nowrap/)
    for (const cls of ['key-name', 'user-email', 'remark-text']) {
      expect(channelsSource).toMatch(new RegExp(`\\.${cls}\\s*\\{[^}]*text-overflow:\\s*ellipsis[^}]*white-space:\\s*nowrap`))
    }
    expect(channelsSource).toMatch(/\.token-cell\s*\{[^}]*flex-wrap:\s*nowrap/)
    expect(channelsSource).toMatch(/\.status-cell\s*\{[^}]*flex-wrap:\s*nowrap/)
    expect(channelsSource).toMatch(/\.keys-table :deep\(\.actions-col \.cell\)\s*\{[^}]*flex-wrap:\s*nowrap/)
    expect(channelsSource).toMatch(/\.keys-table :deep\(\.actions-col \.cell \.el-button\)\s*\{[^}]*flex-shrink:\s*0/)

    // 列宽收紧：Key pool 的 Status/Actions 不再过宽，渠道列表紧凑列宽。
    expect(channelsSource).toMatch(/label="Status" width="132" fixed="right"/)
    expect(channelsSource).toMatch(/label="Actions" width="124" fixed="right" class-name="actions-col"/)
    expect(channelsSource).toMatch(/label="Actions" width="156" fixed="right" class-name="actions-col"/)
    expect(channelsSource).toMatch(/label="API Key" min-width="156"/)
    expect(channelsSource).toMatch(/label="Weight" width="78"/)
    expect(channelsSource).toMatch(/style="width: 64px"/)

    // 操作按钮在渲染后保持单行，状态开关与标签同处一行。
    apiMocks.channelsApi.keysPage.mockResolvedValue({
      items: [{
        id: 12, channel_id: 1, name: 'main', source: '', remark: '', masked: 'sk-***abcd',
        key_tail: 'abcd', has_ak: false, ak_masked: '', sk_masked: '', enabled: 1,
        effective_enabled: 0, weight: 1, last_used_at: 0, quota_exhausted: 0,
        quota_exhausted_at: 0, user_id: 2, user_email: 'member@example.com',
      }],
      total: 1,
      stats: { total: 1, enabled: 1, quota_exhausted: 0 },
    })
    const wrapper = await mountAs('user')
    // 表头单元格也带 actions-col，取包含操作按钮的行内单元格。
    const actionCell = wrapper.findAll('.actions-col .cell').find((c) => c.find('button').exists())
    expect(actionCell).toBeTruthy()
    expect(actionCell!.text()).toContain('Test')
    expect(actionCell!.text()).toContain('Edit')
    expect(actionCell!.text()).toContain('Delete')
    const statusCell = wrapper.find('.status-cell')
    expect(statusCell.exists()).toBe(true)
    expect(statusCell.find('.el-switch').exists()).toBe(true)
    expect(statusCell.text()).toContain('Channel off')
    wrapper.unmount()
  })
})
