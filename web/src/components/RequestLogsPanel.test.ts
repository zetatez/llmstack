import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import RequestLogsPanel from './RequestLogsPanel.vue'
import panelSource from './RequestLogsPanel.vue?raw'
import { useAuthStore } from '../stores/auth'

const apiMocks = vi.hoisted(() => ({
  logsApi: { list: vi.fn(), count: vi.fn(), dashboard: vi.fn() },
  channelsApi: { listAll: vi.fn() },
  usersApi: { list: vi.fn() },
}))
const copyMocks = vi.hoisted(() => ({ copyText: vi.fn() }))

vi.mock('../api', () => apiMocks)
vi.mock('../utils/copy', () => copyMocks)
vi.mock('element-plus', async (importOriginal) => {
  const actual = await importOriginal<typeof import('element-plus')>()
  return { ...actual, ElMessage: { success: vi.fn(), error: vi.fn(), warning: vi.fn() } }
})

const logs = [
  {
    id: 1,
    user_id: 2,
    user_email: 'alice@example.com',
    display_model: 'm1',
    channel_id: 1,
    key_id: 1,
    channel_name: 'chan',
    upstream_model: 'up1',
    prompt_tokens: 1,
    completion_tokens: 1,
    total_tokens: 2,
    latency_ms: 10,
    status: 'success',
    error_code: '',
    stream: 1,
    created_at: 1700000000,
  },
  {
    id: 2,
    user_id: 0,
    user_email: '',
    display_model: 'm2',
    channel_id: 1,
    key_id: 1,
    channel_name: '',
    upstream_model: 'up2',
    prompt_tokens: 0,
    completion_tokens: 0,
    total_tokens: 0,
    latency_ms: 5,
    status: 'error',
    error_code: 'E1',
    error_detail: 'channel=chan upstream_model=up2\n{"error":{"message":"upstream exploded detail"}}\nsecond line',
    upstream_status: 502,
    stream: 0,
    created_at: 1700000001,
  },
]

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
  apiMocks.logsApi.list.mockResolvedValue(logs)
  apiMocks.logsApi.count.mockResolvedValue(logs.length)
  apiMocks.channelsApi.listAll.mockResolvedValue([{ id: 1, name: 'chan' }])
  copyMocks.copyText.mockResolvedValue(true)
  apiMocks.usersApi.list.mockResolvedValue([
    { id: 2, email: 'alice@example.com' },
    { id: 3, email: 'bob@example.com' },
  ])
})

afterEach(() => {
  document.body.innerHTML = ''
})

describe('RequestLogsPanel', () => {
  it('admin sees all users logs, the user column and the user filter', async () => {
    const auth = useAuthStore()
    auth.user = { id: 1, email: 'admin@example.com', role: 'admin' }
    const wrapper = mount(RequestLogsPanel, { props: { fill: true } })
    await flushPromises()

    expect(apiMocks.logsApi.list).toHaveBeenCalled()
    expect(apiMocks.usersApi.list).toHaveBeenCalled()
    expect(wrapper.text()).toContain('User')
    expect(wrapper.text()).toContain('alice@example.com')
    expect(wrapper.text()).toContain('Unattributed')

    // 选择用户筛选后，查询与计数都带上 user_id。
    const userSelect = wrapper
      .findAllComponents({ name: 'ElSelect' })
      .find((c) => c.props('placeholder') === 'User')
    expect(userSelect).toBeTruthy()
    userSelect!.vm.$emit('update:modelValue', 3)
    const searchButton = wrapper.findAll('button').find((b) => b.text().includes('Search'))
    expect(searchButton).toBeTruthy()
    await searchButton!.trigger('click')
    await flushPromises()
    const lastListParams = apiMocks.logsApi.list.mock.calls.at(-1)?.[0]
    expect(lastListParams.user_id).toBe(3)
    const lastCountParams = apiMocks.logsApi.count.mock.calls.at(-1)?.[0]
    expect(lastCountParams.user_id).toBe(3)
  })

  it('normal user has no user column or user filter and keeps own view', async () => {
    const auth = useAuthStore()
    auth.user = { id: 2, email: 'alice@example.com', role: 'user' }
    const wrapper = mount(RequestLogsPanel, { props: { fill: true } })
    await flushPromises()

    expect(apiMocks.usersApi.list).not.toHaveBeenCalled()
    expect(wrapper.text()).not.toContain('Unattributed')
    const listCall = apiMocks.logsApi.list.mock.calls[0][0]
    expect(listCall.user_id).toBeUndefined()
  })

  it('keeps desktop filters on one non-wrapping row and lets controls shrink', async () => {
    const auth = useAuthStore()
    auth.user = { id: 1, email: 'admin@example.com', role: 'admin' }
    const wrapper = mount(RequestLogsPanel, { props: { fill: true } })
    await flushPromises()

    // 筛选区分成主控件区与操作区，桌面单行不换行，窄屏断点再换行。
    expect(wrapper.find('.filters').exists()).toBe(true)
    expect(wrapper.find('.filter-main').exists()).toBe(true)
    expect(wrapper.find('.filter-actions').exists()).toBe(true)
    const filterBlock = panelSource.slice(panelSource.indexOf('.filters {'), panelSource.indexOf('.pager {'))
    expect(filterBlock).toMatch(/\.filters\s*\{[^}]*flex-wrap:\s*nowrap/)
    expect(filterBlock).toMatch(/\.filter-main\s*\{[^}]*flex-wrap:\s*wrap/)
    expect(filterBlock).toMatch(/@media \(max-width: 1240px\)/)
    // 页大小选择器在操作区内，且不参与主控件区挤压。
    expect(wrapper.find('.filter-actions .f-size').exists()).toBe(true)
    wrapper.unmount()
  })

  it('shows concise error summary in the row and full error detail with copy in a dialog', async () => {
    const auth = useAuthStore()
    auth.user = { id: 1, email: 'alice@example.com', role: 'user' }
    const wrapper = mount(RequestLogsPanel, { props: { fill: true }, attachTo: document.body })
    await flushPromises()

    // 列表摘要：优先显示 error_code，不把整段错误体铺在表格里。
    expect(wrapper.find('.error-cell').text()).toBe('E1')
    expect(wrapper.find('.detail-pre').exists()).toBe(false)

    const detailsBtn = wrapper.findAll('button').find((b) => b.text() === 'Details')
    expect(detailsBtn).toBeTruthy()
    await detailsBtn!.trigger('click')
    await flushPromises()

    // 弹窗 append-to-body，内容渲染在 document.body 下。
    const detail = document.body.querySelector('.detail-pre')
    expect(detail).toBeTruthy()
    expect(detail?.textContent).toContain('channel=chan upstream_model=up2')
    expect(detail?.textContent).toContain('upstream exploded detail')
    expect(detail?.textContent).toContain('second line')
    expect(detail?.textContent).toContain('http_status: 502')
    expect(document.body.querySelector('.detail-meta')?.textContent).toContain('HTTP 502')

    const copyBtn = Array.from(document.body.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'Copy')
    expect(copyBtn).toBeTruthy()
    copyBtn!.click()
    await flushPromises()
    expect(copyMocks.copyText).toHaveBeenCalledTimes(1)
    const copied = copyMocks.copyText.mock.calls[0][0]
    expect(copied).toContain('error_code: E1')
    expect(copied).toContain('upstream exploded detail')
    wrapper.unmount()
  })
})
