<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Refresh, Search, RefreshRight } from '@element-plus/icons-vue'
import { channelsApi, syncApi } from '../api'
import type { Channel, ChannelKeyItem, KeyEntry } from '../api'
import { fmtDateTime } from '../utils/format'
import { useCopy } from '../utils/copy'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()

// 渠道全局共享，所有登录用户均可管理；Key 由录入者管理，管理员可代为管理任意 Key。
function canManageChannel(ch: Channel | null | undefined): boolean {
  return !!ch
}

function canManageKey(k: ChannelKeyItem): boolean {
  return k.user_id === auth.user?.id || auth.isAdmin
}

// ---------- Channel picker (dropdown) ----------
const options = ref<Channel[]>([])
const loading = ref(false)
const selected = ref<Channel | null>(null)
const channelTotal = ref(0)
const channelSearch = ref('')
let searchTimer: ReturnType<typeof setTimeout> | null = null
let loadSeq = 0

const selectOptions = computed<Channel[]>(() => {
  if (selected.value && !options.value.some((c) => c.id === selected.value!.id)) {
    return [selected.value, ...options.value]
  }
  return options.value
})

async function load(selectFirst = false, q = '') {
  const seq = ++loadSeq
  loading.value = true
  try {
    const res = await channelsApi.listPage({ page: 1, page_size: 100, q })
    if (seq !== loadSeq) return
    options.value = res.items
    channelTotal.value = res.total
    if (selected.value) {
      const fresh = res.items.find((c) => c.id === selected.value!.id)
      if (fresh) selected.value = fresh
    }
    if (selectFirst && !selected.value && options.value.length) {
      selectChannel(options.value[0])
    }
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function onChannelSearch(q: string) {
  channelSearch.value = q
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => { load(false, q.trim()) }, 250)
}

function onSelectId(id: number) {
  const ch = selectOptions.value.find((c) => c.id === id)
  if (ch) selectChannel(ch)
}

// ---------- All channels table (bottom) ----------
const allRows = ref<Channel[]>([])
const allLoading = ref(false)
const allPage = ref(1)
const allPageSize = ref(20)
const allTotal = ref(0)
const allQuery = ref('')
let allTimer: ReturnType<typeof setTimeout> | null = null
let allSeq = 0

async function loadAll() {
  const seq = ++allSeq
  allLoading.value = true
  try {
    const res = await channelsApi.listPage({
      page: allPage.value,
      page_size: allPageSize.value,
      q: allQuery.value.trim(),
    })
    if (seq !== allSeq) return
    allRows.value = res.items
    allTotal.value = res.total
  } finally {
    if (seq === allSeq) allLoading.value = false
  }
}

function onAllSearchInput() {
  if (allTimer) clearTimeout(allTimer)
  allTimer = setTimeout(() => { allPage.value = 1; loadAll() }, 250)
}

function onAllPageChange(p: number) {
  allPage.value = p
  loadAll()
}

function onAllSizeChange(s: number) {
  allPageSize.value = s
  allPage.value = 1
  loadAll()
}

function focusChannel(ch: Channel) {
  selectChannel(ch)
  window.scrollTo({ top: 0, behavior: 'smooth' })
}

const channelDialog = reactive({ visible: false, editing: false, id: 0, name: '', base_url: '', adapter: 'openai', priority: 0, weight: 1, timeout_ms: 60000, enabled: 1, keys: '', headers: '', note: '', mode: 'create' as 'reuse' | 'create', reuseId: 0 })

function selectChannel(ch: Channel) {
  selected.value = ch
  keyPage.value = 1
  keyFilter.value = ''
  statusFilter.value = 'all'
  loadKeys()
}

function openCreate() {
  Object.assign(channelDialog, {
    visible: true, editing: false, id: 0, name: '', base_url: '', adapter: 'openai', priority: 0, weight: 1,
    timeout_ms: 60000, enabled: 1, keys: '', headers: '', note: '',
  })
}

function openEdit(ch: Channel) {
  if (!canManageChannel(ch)) return
  selectChannel(ch) // 让下方 Keys 面板与编辑对象保持一致
  let headers = ''
  try { headers = JSON.stringify(JSON.parse(ch.extra_headers || '{}'), null, 2) } catch { headers = ch.extra_headers || '' }
  Object.assign(channelDialog, { visible: true, editing: true, id: ch.id, name: ch.name, base_url: ch.base_url, adapter: ch.adapter, priority: ch.priority, weight: ch.weight, timeout_ms: ch.timeout_ms, enabled: ch.enabled, keys: '', headers, note: ch.note })
}

// 批量导入每行 name=key。
function parseKeyLines(text: string): Array<{ name: string; key: string }> {
  return text.split('\n').map((l) => l.trim()).filter(Boolean).map((line) => {
    const m = line.match(/^(.+?)\s*=\s*(.+)$/)
    if (m) return { name: m[1].trim(), key: m[2].trim() }
    return { name: '', key: line }
  })
}

async function submitChannel() {
  if (!channelDialog.name.trim() || !channelDialog.base_url.trim()) { ElMessage.warning('Name and Base URL are required'); return }
  const d: any = {
    name: channelDialog.name, base_url: channelDialog.base_url, adapter: channelDialog.adapter,
    priority: +channelDialog.priority || 0, weight: +channelDialog.weight || 1, timeout_ms: +channelDialog.timeout_ms || 60000,
    enabled: channelDialog.enabled, note: channelDialog.note,
  }
  // Extra Headers：必须为 JSON 对象（允许空对象 {}）；留空视为清空
  const headersText = channelDialog.headers.trim()
  if (headersText) {
    let parsed: unknown
    try {
      parsed = JSON.parse(headersText)
    } catch {
      ElMessage.warning('Extra Headers is not valid JSON')
      return
    }
    if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
      ElMessage.warning('Extra Headers must be a JSON object')
      return
    }
    d.extra_headers = parsed
  } else {
    d.extra_headers = {}
  }
  const extraKeys = parseKeyLines(channelDialog.keys)
  if (extraKeys.length) d.keys = extraKeys
  try {
    if (channelDialog.editing) {
      await channelsApi.update(channelDialog.id, d)
      ElMessage.success('Saved')
      channelDialog.visible = false
      await Promise.all([load(), loadAll()])
    } else {
      const r = await channelsApi.create(d)
      ElMessage.success('Saved')
      channelDialog.visible = false
      channelSearch.value = ''
      await load()
      let created = options.value.find((c) => c.id === r.id) ?? null
      if (!created) {
        const res = await channelsApi.listPage({ page: 1, page_size: 20, q: channelDialog.name })
        created = res.items.find((c) => c.id === r.id) ?? null
      }
      if (created) selectChannel(created)
      allPage.value = 1
      await loadAll()
    }
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to save') }
}

async function removeChannel(ch: Channel) {
  if (!canManageChannel(ch)) return
  await ElMessageBox.confirm(`Delete channel "${ch.name}"? Its keys and routes will also be deleted.`, 'Delete Channel', { type: 'warning' })
  try {
    await channelsApi.remove(ch.id)
    if (selected.value?.id === ch.id) {
      selected.value = null
      keys.value = []
      keyTotal.value = 0
      keyStats.value = { total: 0, enabled: 0, quota_exhausted: 0 }
    }
    ElMessage.success('Deleted')
    await Promise.all([load(true), loadAll()])
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to delete') }
}

// 快捷启用/停用渠道
async function toggleChannel(ch: Channel) {
  if (!canManageChannel(ch)) return
  const d: any = { enabled: ch.enabled ? 0 : 1 }
  if (!d.enabled) {
    try {
      await ElMessageBox.confirm(`Disable channel "${ch.name}"? Its requests will stop immediately.`, 'Disable channel', { type: 'warning' })
    } catch { return }
  }
  try {
    await channelsApi.update(ch.id, d)
    ch.enabled = d.enabled
    if (selected.value?.id === ch.id) selected.value = { ...selected.value, enabled: d.enabled }
    const opt = options.value.find((c) => c.id === ch.id)
    if (opt && opt !== ch) opt.enabled = d.enabled
    const row = allRows.value.find((c) => c.id === ch.id)
    if (row && row !== ch) row.enabled = d.enabled
    ElMessage.success(d.enabled ? 'Channel enabled' : 'Channel disabled')
  } catch (e: any) { ElMessage.error('Operation failed: ' + (e?.response?.data?.error || e)) }
}

async function testChannel(ch: Channel) {
  if (!canManageChannel(ch)) return
  try {
    const r = await channelsApi.test(ch.id)
    if (r.ok) ElMessage.success(`Connection OK (${r.latency_ms}ms)`)
    else ElMessage.error(`Connection failed: ${r.error || `status ${r.status}`}`)
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Test failed') }
}

// 立即全局同步一次模型路由（等效定时任务立即执行）
const syncing = ref(false)
async function syncNow() {
  if (syncing.value) return
  syncing.value = true
  try {
    const r = await syncApi.now()
    ElMessage.success(`Synced: +${r.created} new, -${r.removed} stale, ${r.skipped} kept${r.errored ? `, ${r.errored} channel(s) failed` : ''} (${r.cost_ms}ms)`)
    if (r.errored > 0) ElMessage.warning(`${r.errored} channel(s) failed to sync — check channel keys/connectivity`)
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Sync failed') } finally { syncing.value = false }
}

// 清空冷却/熔断：所有已登录用户均可调用，成功后刷新当前渠道与列表状态。
const clearing = ref(false)
async function clearCooldowns() {
  if (clearing.value) return
  clearing.value = true
  try {
    await channelsApi.resetPenalties()
    ElMessage.success('Cooldowns cleared')
    await Promise.all([load(), loadAll()])
    if (selected.value) await loadKeys()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to clear cooldowns')
  } finally {
    clearing.value = false
  }
}

// ---------- Key pool (master-detail, server-side pagination) ----------
const keys = ref<ChannelKeyItem[]>([])
const keyFilter = ref('')
const statusFilter = ref<'all' | 'enabled' | 'disabled'>('all')
const keysLoading = ref(false)
const keyPage = ref(1)
const keyPageSize = ref(50)
const keyTotal = ref(0)
const keyStats = ref({ total: 0, enabled: 0, quota_exhausted: 0 })
let keySearchTimer: ReturnType<typeof setTimeout> | null = null
let keyLoadSeq = 0
// 明文只在复制时取一次，按 key id 缓存；列表里的 API Key 展示直接用后端返回的掩码
const keySecrets = ref<Record<number, { key: string; ak: string; sk: string }>>({})

// 渠道表与 Keys 表不再固定行数：由 flex 布局平分「日志区之外」的垂直空间，
// 表格高度 100% 由卡片 body 撑开，行数随窗口高度自动变化。

async function loadKeys() {
  if (!selected.value) return
  const channelID = selected.value.id
  const seq = ++keyLoadSeq
  keySecrets.value = {}
  keysLoading.value = true
  try {
    const res = await channelsApi.keysPage(channelID, {
      page: keyPage.value,
      page_size: keyPageSize.value,
      q: keyFilter.value.trim(),
      status: statusFilter.value,
    })
    if (seq !== keyLoadSeq || selected.value?.id !== channelID) return
    keys.value = res.items
    keyTotal.value = res.total
    keyStats.value = res.stats
  } catch (e: any) {
    if (seq === keyLoadSeq) ElMessage.error(e?.response?.data?.error || 'Failed to load keys')
  } finally {
    if (seq === keyLoadSeq) keysLoading.value = false
  }
}

function onKeyFilterInput() {
  if (keySearchTimer) clearTimeout(keySearchTimer)
  keySearchTimer = setTimeout(() => { keyPage.value = 1; loadKeys() }, 250)
}
function onKeyFilterClear() {
  if (keySearchTimer) clearTimeout(keySearchTimer)
  keyPage.value = 1
  loadKeys()
}
function onKeyStatusChange() {
  keyPage.value = 1
  loadKeys()
}
function onKeyPageChange(p: number) {
  keyPage.value = p
  loadKeys()
}
function onKeySizeChange(s: number) {
  keyPageSize.value = s
  keyPage.value = 1
  loadKeys()
}

async function toggleKey(k: ChannelKeyItem) {
  if (!canManageKey(k)) return
  const next = k.enabled ? 0 : 1
  if (!next) {
    try {
      await ElMessageBox.confirm(`Disable key "${k.name || k.key_tail}"? It will stop serving requests.`, 'Disable key', { type: 'warning' })
    } catch { return }
  }
  try {
    await channelsApi.updateKey(k.id, { enabled: next })
    k.enabled = next
    k.effective_enabled = next && selected.value?.enabled ? 1 : 0
    keyStats.value = { total: keyStats.value.total, enabled: Math.max(0, keyStats.value.enabled + (next ? 1 : -1)), quota_exhausted: keyStats.value.quota_exhausted }
    if (selected.value) selected.value.key_count = keyStats.value.total
  } catch (e: any) { ElMessage.error('Operation failed: ' + (e?.response?.data?.error || e)) }
}

const { copied, copy } = useCopy()

// 掩码展示：列表接口已返回 API Key 的掩码，展示不再依赖按需拉取明文
function displaySecret(s: string | undefined): string {
  return s && s.trim() ? s : '—'
}

// 每行只取一次明文，供复制 API Key 使用
async function loadKeySecret(k: ChannelKeyItem): Promise<{ key: string; ak: string; sk: string } | null> {
  const cached = keySecrets.value[k.id]
  if (cached) return cached
  try {
    const s = await channelsApi.keySecret(k.id)
    keySecrets.value = { ...keySecrets.value, [k.id]: s }
    return s
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to read key')
    return null
  }
}

// 直接复制 API Key，无需菜单
async function copyApiKey(k: ChannelKeyItem) {
  if (!canManageKey(k)) return
  const s = await loadKeySecret(k)
  if (!s) return
  const text = s.sk
  if (!text) { ElMessage.warning('This key has no API Key'); return }
  if (await copy(text, `${k.id}:sk`)) ElMessage.success('Copied API Key')
  else ElMessage.error('Copy failed')
}

async function testKeyAction(k: ChannelKeyItem) {
  if (!canManageKey(k)) return
  try {
    const r = await channelsApi.testKey(k.id)
    if (r.ok) ElMessage.success(`Key OK (${r.latency_ms}ms)`)
    else ElMessage.error(`Key failed: ${r.error || `status ${r.status}`}`)
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Key test failed')
  }
  await loadKeys()
}

function keyRowClass({ row }: { row: ChannelKeyItem }) {
  return row.quota_exhausted ? 'quota-row' : ''
}

async function updateKeyWeight(k: ChannelKeyItem, weight: number) {
  if (!canManageKey(k)) return
  try {
    await channelsApi.updateKey(k.id, { weight: +weight || 1 })
    k.weight = +weight || 1
  } catch (e: any) { ElMessage.error('Failed to save weight') }
}

async function removeKey(k: ChannelKeyItem) {
  if (!canManageKey(k)) return
  await ElMessageBox.confirm(`Delete key "${k.name || k.masked}"?`, 'Delete Key', { type: 'warning' })
  try {
    await channelsApi.removeKey(k.id)
    if (keys.value.length === 1 && keyPage.value > 1) keyPage.value -= 1
    if (selected.value) selected.value.key_count = Math.max(0, (selected.value.key_count ?? 1) - 1)
    ElMessage.success('Deleted')
    await Promise.all([loadKeys(), loadAll()])
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to delete') }
}

// Edit account (name/remark, replace secret, enable, weight, owner)
const editKeyDialog = reactive({ visible: false, id: 0, name: '', remark: '', apiKey: '', enabled: 1, weight: 1, busy: false })

function openEditKey(k: ChannelKeyItem) {
  if (!canManageKey(k)) return
  Object.assign(editKeyDialog, {
    visible: true, id: k.id, name: k.name, remark: k.remark, apiKey: '', enabled: k.enabled, weight: k.weight, busy: false,
  })
}

async function submitEditKey() {
  const apiKey = editKeyDialog.apiKey.trim()
  editKeyDialog.busy = true
  try {
    const d: any = { name: editKeyDialog.name, remark: editKeyDialog.remark, enabled: editKeyDialog.enabled, weight: +editKeyDialog.weight || 1 }
    // 留空表示保留原值。
    if (apiKey) d.sk = apiKey
    await channelsApi.updateKey(editKeyDialog.id, d)
    ElMessage.success(apiKey ? 'Saved (API Key updated)' : 'Saved')
    editKeyDialog.visible = false
    await loadKeys()
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to save') } finally { editKeyDialog.busy = false }
}

// Add key
const addDialog = reactive({ visible: false, mode: 'single' as 'single' | 'batch', name: '', remark: '', apiKey: '', batchText: '', busy: false })

function openAdd(mode: 'single' | 'batch' = 'single') {
  Object.assign(addDialog, { visible: true, mode, name: '', remark: '', apiKey: '', batchText: '', busy: false })
}

function resetAddForm() {
  addDialog.name = ''; addDialog.remark = ''; addDialog.apiKey = ''
}

async function submitAdd() {
  if (!selected.value) return
  addDialog.busy = true
  try {
    const entries: KeyEntry[] = []
    if (addDialog.mode === 'single') {
      if (!addDialog.apiKey.trim()) { ElMessage.warning('Please enter the API Key'); return }
      entries.push({ name: addDialog.name, remark: addDialog.remark, sk: addDialog.apiKey.trim() })
    } else {
      const lines = parseKeyLines(addDialog.batchText)
      if (!lines.length) { ElMessage.warning('Nothing to add'); return }
      entries.push(...lines.map((l) => ({ name: l.name, key: l.key })))
    }
    const r = await channelsApi.addKeys(selected.value.id, entries)
    ElMessage.success(`Added ${r.added} key(s)`)
    if (addDialog.mode === 'single') resetAddForm()
    else addDialog.batchText = ''
    await loadKeys()
    if (r.added > 0) {
      const lastPage = Math.max(1, Math.ceil(keyStats.value.total / keyPageSize.value))
      if (keyPage.value !== lastPage) {
        keyPage.value = lastPage
        await loadKeys()
      }
    }
    await loadAll()
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to add') } finally { addDialog.busy = false }
}

function adapterTag(adapter: string): string {
  if (adapter === 'deepgram') return 'DG'
  return 'OA'
}

function adapterShort(adapter: string): string {
  return adapter === 'deepgram' ? 'Deepgram' : 'OpenAI'
}

function adapterLabel(adapter: string): string {
  return adapter === 'deepgram' ? 'Deepgram' : 'OpenAI compatible'
}

onMounted(async () => {
  try {
    // 首次加载后默认选中第一个渠道，同时加载底部全部渠道列表
    await Promise.all([load(true), loadAll()])
  } catch {
    return // 列表加载失败时保持未选中，显示占位卡片
  }
})
</script>

<template>
  <div class="channels-view">
    <!-- 页头 -->
    <div class="page-head">
      <div>
        <div class="eyebrow">Infrastructure</div>
        <h1 class="page-title">Channels</h1>
        <p class="page-sub">Select a channel, then manage its upstream keys and health.</p>
      </div>
      <div class="head-actions">
        <el-button :loading="clearing" :disabled="clearing" @click="clearCooldowns">
          <el-icon :size="14"><RefreshRight /></el-icon>
          <span>{{ clearing ? 'Clearing…' : 'Clear cooldowns' }}</span>
        </el-button>
        <el-button :loading="syncing" :disabled="syncing" @click="syncNow">
          <el-icon :size="14"><Refresh /></el-icon>
          <span>{{ syncing ? 'Syncing…' : 'Sync routes' }}</span>
        </el-button>
        <el-button type="primary" @click="openCreate">
          <el-icon :size="14"><Plus /></el-icon>
          <span>Add channel</span>
        </el-button>
      </div>
    </div>

    <div class="channels-page">
      <!-- 渠道选择 + 当前渠道概览 -->
      <el-card shadow="never" class="picker-card">
        <div class="picker-bar">
          <div class="picker-label-wrap">
            <span class="picker-label">Channel</span>
            <span class="picker-hint">{{ channelTotal }} configured</span>
          </div>
          <el-select
            :model-value="selected?.id ?? null"
            filterable
            remote
            remote-show-suffix
            :remote-method="onChannelSearch"
            :loading="loading"
            placeholder="Search and select a channel"
            class="channel-select"
            @change="onSelectId"
          >
            <el-option v-for="ch in selectOptions" :key="ch.id" :label="ch.name" :value="ch.id">
              <div class="opt-row">
                <span class="adapter-badge tiny" :class="ch.adapter">{{ adapterTag(ch.adapter) }}</span>
                <span class="opt-name">{{ ch.name }}</span>
                <span class="opt-url">{{ ch.base_url }}</span>
                <el-tag :type="ch.health_state === 'cooldown' ? 'danger' : 'success'" size="small">
                  {{ ch.health_state === 'cooldown' ? 'Cooling' : 'Healthy' }}
                </el-tag>
              </div>
            </el-option>
          </el-select>
        </div>

        <template v-if="selected">
          <div class="detail-head">
            <div class="detail-identity">
              <span class="adapter-badge large" :class="selected.adapter">{{ adapterTag(selected.adapter) }}</span>
              <div class="detail-text">
                <div class="detail-title-line">
                  <h2 class="detail-name">{{ selected.name }}</h2>
                  <el-tag :type="selected.health_state === 'cooldown' ? 'danger' : 'success'" size="small">
                    {{ selected.health_state === 'cooldown' ? 'Cooling' : 'Healthy' }}
                  </el-tag>
                  <el-tag :type="selected.enabled === 1 ? 'success' : 'info'" size="small" effect="plain">
                    {{ selected.enabled === 1 ? 'Enabled' : 'Disabled' }}
                  </el-tag>
                </div>
                <div class="detail-url" :title="selected.base_url">{{ selected.base_url }}</div>
              </div>
            </div>
            <div class="detail-actions">
              <template v-if="canManageChannel(selected)">
                <el-tooltip :content="selected.enabled === 1 ? 'Channel is enabled' : 'Channel is disabled'">
                  <el-switch class="detail-switch" :model-value="selected.enabled === 1" @change="toggleChannel(selected)" />
                </el-tooltip>
                <el-button v-if="selected.adapter !== 'deepgram'" size="small" @click="testChannel(selected)">Test</el-button>
                <el-button size="small" @click="openEdit(selected)">Edit</el-button>
                <el-button size="small" type="danger" plain @click="removeChannel(selected)">Delete</el-button>
              </template>
              <el-tag v-else type="info" size="small" effect="plain">Read-only</el-tag>
            </div>
          </div>

          <div class="detail-facts">
            <div class="fact">
              <span class="fact-label">Protocol</span>
              <span class="fact-value">{{ adapterLabel(selected.adapter) }}</span>
            </div>
            <div class="fact">
              <span class="fact-label">Priority</span>
              <span class="fact-value">{{ selected.priority }}</span>
            </div>
            <div class="fact">
              <span class="fact-label">Weight</span>
              <span class="fact-value">{{ selected.weight }}</span>
            </div>
            <div class="fact">
              <span class="fact-label">Timeout</span>
              <span class="fact-value">{{ selected.timeout_ms }} ms</span>
            </div>
            <div class="fact">
              <span class="fact-label">Key pool</span>
              <span class="fact-value">{{ keyStats.enabled }} / {{ keyStats.total }} active</span>
            </div>
            <div class="fact">
              <span class="fact-label">Routes</span>
              <span class="fact-value">{{ selected.route_count ?? 0 }}</span>
            </div>
          </div>
        </template>
      </el-card>

      <!-- 下方：当前渠道的 Key 池 -->
      <el-card shadow="never" class="keys-card">
        <div class="keys-head">
          <div class="keys-title-wrap">
            <span class="section-title">Key pool</span>
            <span class="section-sub">
              <template v-if="selected">
                {{ selected.name }} · {{ keyStats.enabled }} active of {{ keyStats.total }}
                <template v-if="keyTotal > 0"> · showing {{ keys.length }}/{{ keyTotal }}</template>
              </template>
              <template v-else>Select a channel above to view its keys</template>
            </span>
          </div>
          <div v-if="selected" class="keys-toolbar">
            <el-input
              v-model="keyFilter"
              placeholder="Search keys"
              clearable
              :prefix-icon="Search"
              style="width: 190px"
              @input="onKeyFilterInput"
              @clear="onKeyFilterClear"
            />
            <el-select v-model="statusFilter" style="width: 108px" @change="onKeyStatusChange">
              <el-option label="All status" value="all" />
              <el-option label="Enabled" value="enabled" />
              <el-option label="Disabled" value="disabled" />
            </el-select>
            <template v-if="canManageChannel(selected)">
              <el-button @click="openAdd('batch')">Bulk import</el-button>
              <el-button type="primary" @click="openAdd('single')">
                <el-icon :size="14"><Plus /></el-icon>
                <span>Add key</span>
              </el-button>
            </template>
          </div>
        </div>
        <div v-if="selected && keyStats.quota_exhausted > 0" class="quota-banner">
          <span class="quota-banner-title">Quota exhausted</span>
          <span>{{ keyStats.quota_exhausted }} key{{ keyStats.quota_exhausted === 1 ? '' : 's' }} hit an upstream quota/balance error. Top up the provider account or replace the highlighted key{{ keyStats.quota_exhausted === 1 ? '' : 's' }}.</span>
        </div>

        <div v-if="selected" class="table-wrap">
          <el-table
            v-loading="keysLoading"
            :data="keys"
            size="small"
            height="100%"
            row-key="id"
            class="keys-table"
            :row-class-name="keyRowClass"
            empty-text="No keys yet — add one or bulk import"
          >
            <el-table-column label="Name" min-width="110" show-overflow-tooltip>
              <template #default="{ row }">
                <span class="key-name" :class="{ dim: !row.name }">{{ row.name || 'Unnamed key' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="User" min-width="130" show-overflow-tooltip>
              <template #default="{ row }">
                <span class="user-email">{{ row.user_email || '—' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="Remark" min-width="110" show-overflow-tooltip>
              <template #default="{ row }">
                <span class="remark-text" :class="{ dim: !row.remark }">{{ row.remark || '—' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="API Key" min-width="156" show-overflow-tooltip>
              <template #default="{ row }">
                <div class="token-cell">
                  <code :class="{ dim: !canManageKey(row) || !row.key_tail }" :title="canManageKey(row) ? undefined : 'Only the owner can view or copy this key'">
                    {{ canManageKey(row) ? displaySecret(row.sk_masked) : '••••••••' }}
                  </code>
                  <el-button v-if="canManageKey(row) && row.key_tail" link type="primary" size="small" @click="copyApiKey(row)">
                    {{ copied === row.id + ':sk' ? 'Copied' : 'Copy' }}
                  </el-button>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="Weight" width="78">
              <template #default="{ row }">
                <el-input-number
                  v-if="canManageKey(row)"
                  :model-value="row.weight"
                  :min="1"
                  size="small"
                  controls-position="right"
                  style="width: 64px"
                  @change="(v: any) => updateKeyWeight(row, v)"
                />
                <span v-else>{{ row.weight }}</span>
              </template>
            </el-table-column>
            <el-table-column prop="last_used_at" label="Last used" width="124" sortable>
              <template #default="{ row }">{{ fmtDateTime(row.last_used_at, 'Never') }}</template>
            </el-table-column>
            <el-table-column label="Status" width="132" fixed="right">
              <template #default="{ row }">
                <div class="status-cell">
                  <el-switch v-if="canManageKey(row)" :model-value="row.enabled === 1" @change="toggleKey(row)" />
                  <el-tooltip v-if="row.quota_exhausted" :content="`Upstream reported exhausted quota/balance${row.quota_exhausted_at ? ' at ' + fmtDateTime(row.quota_exhausted_at) : ''}. Top up the account or replace this key.`">
                    <el-tag type="danger" size="small">Quota out</el-tag>
                  </el-tooltip>
                  <el-tooltip v-else :content="row.effective_enabled ? 'Key and channel enabled: participates in routing' : (selected?.enabled ? 'Key is individually disabled' : 'Channel is disabled: key is stored but not used')">
                    <el-tag v-if="row.enabled && !row.effective_enabled" type="info" size="small">Channel off</el-tag>
                    <el-tag v-else :type="row.effective_enabled ? 'success' : 'info'" size="small">
                      {{ row.effective_enabled ? 'Active' : 'Off' }}
                    </el-tag>
                  </el-tooltip>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="Actions" width="124" fixed="right" class-name="actions-col">
              <template #default="{ row }">
                <template v-if="canManageKey(row)">
                  <el-button v-if="selected?.adapter !== 'deepgram'" link type="primary" size="small" @click="testKeyAction(row)">Test</el-button>
                  <el-button link type="primary" size="small" @click="openEditKey(row)">Edit</el-button>
                  <el-button link type="danger" size="small" @click="removeKey(row)">Delete</el-button>
                </template>
                <span v-else class="readonly-text">Read-only</span>
              </template>
            </el-table-column>
          </el-table>
        </div>
        <div v-else class="keys-empty">
          <el-empty description="No channel selected" :image-size="56" />
        </div>

        <div v-if="selected && keyTotal > 0" class="keys-pager">
          <el-pagination
            v-model:current-page="keyPage"
            v-model:page-size="keyPageSize"
            :page-sizes="[50, 100, 200, 500]"
            :total="keyTotal"
            layout="total, sizes, prev, pager, next"
            size="small"
            background
            @current-change="onKeyPageChange"
            @size-change="onKeySizeChange"
          />
        </div>
      </el-card>

      <!-- 底部：全部渠道列表 -->
      <el-card shadow="never" class="all-card">
        <div class="all-head">
          <div class="keys-title-wrap">
            <span class="section-title">All channels</span>
            <span class="section-sub">{{ allTotal }} total</span>
          </div>
          <el-input
            v-model="allQuery"
            placeholder="Search channels or URLs"
            clearable
            :prefix-icon="Search"
            style="width: 220px"
            @input="onAllSearchInput"
            @clear="onAllSearchInput"
          />
        </div>
        <div class="table-wrap all-table-wrap">
          <el-table
            v-loading="allLoading"
            :data="allRows"
            size="small"
            height="100%"
            row-key="id"
            class="keys-table channels-table"
            :row-class-name="({ row }: { row: Channel }) => (row.id === selected?.id ? 'active-row' : '')"
            empty-text="No channels found"
            @row-click="focusChannel"
          >
            <el-table-column label="Channel" min-width="140" show-overflow-tooltip>
              <template #default="{ row }">
                <div class="channel-cell">
                  <span class="adapter-badge tiny" :class="row.adapter">{{ adapterTag(row.adapter) }}</span>
                  <span class="key-name">{{ row.name }}</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column prop="base_url" label="Base URL" min-width="200" show-overflow-tooltip>
              <template #default="{ row }">
                <code class="url-code">{{ row.base_url }}</code>
              </template>
            </el-table-column>
            <el-table-column label="Protocol" width="72">
              <template #default="{ row }">{{ adapterShort(row.adapter) }}</template>
            </el-table-column>
            <el-table-column prop="priority" label="Priority" width="58" />
            <el-table-column prop="weight" label="Weight" width="56" />
            <el-table-column prop="key_count" label="Keys" width="48">
              <template #default="{ row }">{{ row.key_count ?? 0 }}</template>
            </el-table-column>
            <el-table-column prop="route_count" label="Routes" width="54">
              <template #default="{ row }">{{ row.route_count ?? 0 }}</template>
            </el-table-column>
            <el-table-column label="Health" width="74">
              <template #default="{ row }">
                <el-tag :type="row.health_state === 'cooldown' ? 'danger' : 'success'" size="small">
                  {{ row.health_state === 'cooldown' ? 'Cooling' : 'Healthy' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="Enabled" width="64">
              <template #default="{ row }">
                <el-switch size="small" :disabled="!canManageChannel(row)" :model-value="row.enabled === 1" @click.stop @change="toggleChannel(row)" />
              </template>
            </el-table-column>
            <el-table-column label="Actions" width="156" fixed="right" class-name="actions-col">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click.stop="focusChannel(row)">View</el-button>
                <template v-if="canManageChannel(row)">
                  <el-button v-if="row.adapter !== 'deepgram'" link type="primary" size="small" @click.stop="testChannel(row)">Test</el-button>
                  <el-button link type="primary" size="small" @click.stop="openEdit(row)">Edit</el-button>
                  <el-button link type="danger" size="small" @click.stop="removeChannel(row)">Delete</el-button>
                </template>
              </template>
            </el-table-column>
          </el-table>
        </div>
        <div v-if="allTotal > 0" class="keys-pager">
          <el-pagination
            v-model:current-page="allPage"
            v-model:page-size="allPageSize"
            :page-sizes="[20, 50, 100, 200]"
            :total="allTotal"
            layout="total, sizes, prev, pager, next"
            size="small"
            background
            @current-change="onAllPageChange"
            @size-change="onAllSizeChange"
          />
        </div>
      </el-card>
    </div>

    <!-- Channel edit / create -->
    <el-dialog v-model="channelDialog.visible" :title="channelDialog.editing ? 'Edit Channel' : 'Add Channel'" width="560px">
      <el-form label-width="110px">
        <el-form-item label="Name" required><el-input v-model="channelDialog.name" /></el-form-item>
        <el-form-item label="Base URL" required><el-input v-model="channelDialog.base_url" placeholder="https://api.deepseek.com or .../v1" /></el-form-item>
        <el-form-item label="Protocol"><el-select v-model="channelDialog.adapter" style="width: 100%"><el-option label="OpenAI compatible" value="openai" />
              <el-option label="Deepgram" value="deepgram" /></el-select></el-form-item>
        <el-form-item label="Priority"><el-input-number v-model="channelDialog.priority" :min="-10" :max="10" /><span class="tip">lower = preferred</span></el-form-item>
        <el-form-item label="Weight"><el-input-number v-model="channelDialog.weight" :min="1" /><span class="tip">higher = more traffic</span></el-form-item>
        <el-form-item label="Timeout (ms)"><el-input-number v-model="channelDialog.timeout_ms" :min="1000" :step="5000" /><span class="tip">upstream request timeout</span></el-form-item>
        <el-form-item label="Enabled"><el-switch v-model="channelDialog.enabled" :active-value="1" :inactive-value="0" /></el-form-item>
        <el-form-item v-if="!channelDialog.editing" label="API Keys">
          <el-input v-model="channelDialog.keys" type="textarea" :rows="3" placeholder="name=api-key, one per line" />
        </el-form-item>
        <el-form-item v-else label="API Keys">
          <div class="tip">Keys are managed in the <b>Keys</b> tab above: select the channel, then use <b>Edit</b> on a key to replace its secret.</div>
        </el-form-item>
        <el-form-item label="Note"><el-input v-model="channelDialog.note" /></el-form-item>
        <el-form-item label="Extra Headers">
          <el-input v-model="channelDialog.headers" type="textarea" :rows="3" class="code" placeholder='{"x-opencode-session":"your session"}' />
          <div class="tip">JSON headers sent upstream; optional.</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="channelDialog.visible = false">Cancel</el-button>
        <el-button type="primary" @click="submitChannel">Save</el-button>
      </template>
    </el-dialog>

    <!-- Add key -->
    <el-dialog v-model="addDialog.visible" :title="`Add Key · ${selected?.name ?? ''}`" width="560px">
      <el-tabs v-model="addDialog.mode">
        <el-tab-pane label="Single" name="single">
          <el-form label-width="80px">
            <el-form-item label="Name"><el-input v-model="addDialog.name" placeholder="e.g. main / backup" /></el-form-item>
            <el-form-item label="Remark"><el-input v-model="addDialog.remark" placeholder="e.g. expires end of year" /></el-form-item>
            <el-form-item label="API Key" required><el-input v-model="addDialog.apiKey" autocomplete="off" placeholder="sk-..." /></el-form-item>
          </el-form>
          <el-button type="primary" :loading="addDialog.busy" @click="submitAdd">Add</el-button>
        </el-tab-pane>
        <el-tab-pane label="Bulk" name="batch">
          <el-input v-model="addDialog.batchText" type="textarea" :rows="6" placeholder="name=api-key, one per line" />
          <el-button type="primary" :loading="addDialog.busy" class="mt" @click="submitAdd">Add All</el-button>
        </el-tab-pane>
      </el-tabs>
    </el-dialog>

    <!-- Edit key -->
    <el-dialog v-model="editKeyDialog.visible" :title="`Edit Key · ${selected?.name ?? ''}`" width="480px">
      <el-form label-width="90px">
        <el-form-item label="Name"><el-input v-model="editKeyDialog.name" placeholder="e.g. main / backup" /></el-form-item>
        <el-form-item label="Remark"><el-input v-model="editKeyDialog.remark" placeholder="e.g. expires end of year" /></el-form-item>
        <el-form-item label="API Key">
          <el-input v-model="editKeyDialog.apiKey" type="password" show-password autocomplete="new-password" name="llmstack-key-secret" placeholder="leave empty to keep current" />
        </el-form-item>
        <el-form-item label="Enabled">
          <el-switch v-model="editKeyDialog.enabled" :active-value="1" :inactive-value="0" />
        </el-form-item>
        <el-form-item label="Weight"><el-input-number v-model="editKeyDialog.weight" :min="1" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editKeyDialog.visible = false">Cancel</el-button>
        <el-button type="primary" :loading="editKeyDialog.busy" @click="submitEditKey">Save</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.channels-view {
  display: flex;
  flex-direction: column;
  gap: 10px;
  height: calc(100vh - 70px);
  min-height: 540px;
}

/* ---------- Page header ---------- */
.page-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  flex: 0 0 auto;
}
.page-head > div:first-child {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 8px;
}
.eyebrow {
  order: 3;
  font-size: 10px;
  font-weight: 650;
  letter-spacing: 0.1em;
  text-transform: uppercase;
  color: var(--ll-primary);
}
.page-title {
  margin: 0;
  font-size: 19px;
  font-weight: 720;
  letter-spacing: -0.02em;
  color: var(--ll-ink);
  line-height: 1.2;
}
.page-sub {
  margin: 0;
  flex-basis: 100%;
  font-size: 11.5px;
  color: var(--ll-muted);
  line-height: 1.3;
}
.head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

/* ---------- Layout ---------- */
.channels-page {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

/* ---------- Channel picker ---------- */
.picker-card {
  flex: 0 0 auto;
  overflow: visible;
}
.picker-card :deep(.el-card__body) {
  padding: 0;
}
.picker-bar {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 8px 12px;
}
.picker-label-wrap {
  display: flex;
  align-items: baseline;
  gap: 8px;
  flex-shrink: 0;
}
.picker-label {
  font-size: 12px;
  font-weight: 650;
  color: var(--ll-ink);
  letter-spacing: 0.01em;
}
.picker-hint {
  font-size: 11px;
  color: var(--ll-subtle);
  white-space: nowrap;
}
.channel-select {
  width: 440px;
  max-width: 100%;
}
.channel-select :deep(.el-select__wrapper) {
  min-height: 32px;
  font-size: 12px;
  font-weight: 550;
}
.opt-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
}
.adapter-badge {
  flex-shrink: 0;
  width: 24px;
  height: 24px;
  border-radius: 7px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 9.5px;
  font-weight: 750;
  letter-spacing: 0.03em;
  color: #4f5bd5;
  background: #eef0ff;
}
.adapter-badge.deepgram {
  color: #0f766e;
  background: #e2f5f1;
}
.adapter-badge.large {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  font-size: 10px;
}
.adapter-badge.tiny {
  width: 20px;
  height: 20px;
  border-radius: 6px;
  font-size: 8.5px;
}
.opt-name {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ll-ink);
  white-space: nowrap;
}
.opt-url {
  flex: 1;
  min-width: 0;
  font-size: 11px;
  color: var(--ll-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.opt-row :deep(.el-tag) {
  flex-shrink: 0;
  font-size: 10px;
  height: 18px;
  padding: 0 6px;
}

.detail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 9px 12px 8px;
  border-top: 1px solid var(--ll-border);
}
.detail-identity {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex: 1 1 260px;
}
.detail-text {
  min-width: 0;
  flex: 1;
}
.detail-title-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.detail-name {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  letter-spacing: -0.015em;
  color: var(--ll-ink);
  line-height: 1.25;
  overflow-wrap: anywhere;
}
.detail-url {
  margin-top: 1px;
  font-size: 11px;
  color: var(--ll-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 100%;
}
.detail-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}
.detail-actions :deep(.el-button) {
  margin-left: 0;
}
.detail-switch {
  --el-switch-on-color: var(--ll-primary);
  margin-right: 4px;
}
.detail-facts {
  display: grid;
  grid-template-columns: repeat(6, minmax(88px, 1fr));
  gap: 1px;
  margin: 0 12px 9px;
  border: 1px solid var(--ll-border);
  border-radius: 10px;
  background: var(--ll-border);
  overflow: hidden;
}
.fact {
  display: flex;
  flex-direction: column;
  gap: 1px;
  padding: 6px 9px;
  background: #fbfcfe;
  min-width: 0;
}
.fact-label {
  font-size: 9.5px;
  font-weight: 600;
  letter-spacing: 0.05em;
  text-transform: uppercase;
  color: var(--ll-subtle);
  white-space: nowrap;
}
.fact-value {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ll-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-variant-numeric: tabular-nums;
}

/* ---------- Key pool ---------- */
.keys-card {
  flex: 1 1 auto;
  min-height: 200px;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.keys-card :deep(.el-card__body) {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 0;
}
.keys-head {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 8px 12px;
}
.keys-title-wrap {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}
.section-title {
  font-size: 12.5px;
  font-weight: 650;
  color: var(--ll-ink);
  line-height: 1.3;
}
.section-sub {
  font-size: 11px;
  color: var(--ll-muted);
}
.keys-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  min-width: 0;
  flex: 0 1 auto;
}
.keys-toolbar :deep(.el-button) {
  margin-left: 0;
  flex-shrink: 0;
}
/* 桌面单行，窄屏再由 ≤900px 断点换行；控件可收缩避免溢出。 */
.keys-toolbar :deep(.el-input) {
  flex: 1 1 180px;
  min-width: 120px;
  max-width: 220px;
  width: auto !important;
}
.keys-toolbar :deep(.el-select) {
  flex: 0 1 108px;
  min-width: 92px;
  width: auto !important;
}
.table-wrap {
  flex: 1 1 auto;
  min-height: 0;
  margin: 0 12px;
  border: 1px solid var(--ll-border);
  border-radius: 10px;
  overflow: hidden;
  background: #fff;
}
.keys-empty {
  flex: 1 1 auto;
  min-height: 180px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.keys-table {
  height: 100%;
  --el-table-header-bg-color: #f8f9fc;
  --el-table-row-hover-bg-color: #f7f8fd;
  --el-table-border-color: #eef0f6;
}
.keys-table :deep(.el-table__inner-wrapper) {
  height: 100%;
}
.keys-table :deep(.el-table) {
  font-size: 12px;
}
.keys-table :deep(.el-table .cell) {
  padding: 0 6px;
  line-height: 1.3;
  white-space: nowrap;
}
.keys-table :deep(.el-table__header .el-table__cell) {
  height: 30px;
  padding: 4px 0;
  font-size: 10px;
}
.keys-table :deep(.el-table__body .el-table__cell) {
  height: 32px;
  padding: 3px 0;
}
.keys-table :deep(.el-table__body tr:last-child td.el-table__cell) {
  border-bottom: none;
}
.keys-table :deep(.quota-row),
.keys-table :deep(.quota-row > td.el-table__cell) {
  background-color: #fff2f2 !important;
}
.keys-table :deep(.quota-row:hover > td.el-table__cell) {
  background-color: #ffe6e6 !important;
}
.quota-banner {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 7px;
  margin: 0 12px 6px;
  padding: 6px 9px;
  font-size: 11.5px;
  line-height: 1.35;
  color: #b42318;
  background: #fff6f5;
  border: 1px solid #fecaca;
  border-radius: 6px;
}
.quota-banner-title {
  flex-shrink: 0;
  font-weight: 650;
}
.keys-table :deep(.el-tag) {
  font-size: 10px;
  height: 19px;
  padding: 0 6px;
  white-space: nowrap;
  flex-shrink: 0;
}
.key-name {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
  color: var(--ll-ink);
}
.owner-email {
  font-size: 11px;
  color: var(--ll-muted);
  white-space: nowrap;
}
.user-email {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11.5px;
  color: var(--ll-muted);
}
.remark-text {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.readonly-text {
  font-size: 11px;
  color: var(--ll-subtle);
  white-space: nowrap;
}
.token-cell {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 5px;
  min-width: 0;
  white-space: nowrap;
}
.token-cell code {
  flex: 0 1 auto;
  min-width: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  color: var(--ll-ink);
  background: var(--ll-soft);
  border-radius: 5px;
  padding: 2px 5px;
  max-width: 96px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.token-cell code.dim {
  color: var(--ll-subtle);
  background: transparent;
}
.token-cell :deep(.el-button) {
  flex-shrink: 0;
  padding: 2px 4px;
  height: auto;
  font-size: 11px;
}
.status-cell {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 7px;
  min-width: 0;
  white-space: nowrap;
}
.status-cell :deep(.el-switch) {
  --el-switch-on-color: var(--ll-primary);
  flex-shrink: 0;
}
.keys-pager {
  flex-shrink: 0;
  display: flex;
  justify-content: flex-end;
  padding: 6px 12px 8px;
}
.keys-table :deep(.actions-col .cell) {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  white-space: nowrap;
}
.keys-table :deep(.actions-col .cell .el-button) {
  margin-left: 0;
  flex-shrink: 0;
  height: auto;
  padding: 1px 3px;
  font-size: 11px;
}

/* ---------- All channels ---------- */
.all-card {
  flex: 0 0 38%;
  min-height: 220px;
  max-height: 420px;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.all-card :deep(.el-card__body) {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 0;
}
.all-head {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 8px 12px;
}
.all-table-wrap {
  margin: 0 12px;
}
.all-card .keys-pager {
  padding: 6px 12px 8px;
}
/* 全部渠道列表采用更紧凑的行高，尽量多展示信息 */
.channels-table :deep(.el-table .cell) {
  padding: 0 6px;
  font-size: 11.5px;
  line-height: 1.3;
  white-space: nowrap;
}
.channels-table :deep(.el-table__header .el-table__cell) {
  height: 30px;
  padding: 4px 0;
  font-size: 10px;
}
.channels-table :deep(.el-table__body .el-table__cell) {
  height: 30px;
  padding: 3px 0;
}
.channels-table :deep(.el-tag) {
  height: 18px;
  padding: 0 5px;
  font-size: 9.5px;
  line-height: 16px;
}
.channels-table :deep(.el-table__body .el-button) {
  height: auto;
  padding: 1px 4px;
  font-size: 11px;
}
.channels-table :deep(.el-table__body .el-button + .el-button) {
  margin-left: 0;
}
.channels-table :deep(.actions-col .cell) {
  display: inline-flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 5px;
  white-space: nowrap;
}
.channels-table .adapter-badge.tiny {
  width: 18px;
  height: 18px;
  border-radius: 5px;
  font-size: 8px;
}
.channels-table :deep(.el-switch) {
  transform: scale(0.86);
  transform-origin: left center;
}
.channel-cell {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}
.url-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  color: var(--ll-muted);
  white-space: nowrap;
}
.channels-table :deep(.el-table__body tr) {
  cursor: pointer;
}
.channels-table :deep(.active-row) {
  background: #f4f5ff;
}
.channels-table :deep(.active-row td.el-table__cell) {
  background: #f4f5ff;
}

/* ---------- Shared bits ---------- */
.tip {
  font-size: 11.5px;
  color: var(--ll-muted);
  line-height: 1.45;
}
.el-form-item .tip {
  margin-left: 8px;
}
.el-form-item .el-form-item__content > .tip:first-child {
  margin-left: 0;
  width: 100%;
}
.dim { color: var(--ll-subtle); font-weight: normal; }
.mt { margin-top: 12px; }

/* ---------- Responsive ---------- */
@media (max-width: 1100px) {
  .detail-facts {
    grid-template-columns: repeat(3, minmax(96px, 1fr));
  }
}

@media (max-width: 900px) {
  .channels-view {
    height: auto;
    min-height: 0;
  }
  .picker-bar {
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
  }
  .channel-select {
    width: 100%;
  }
  .keys-card {
    min-height: 0;
  }
  .table-wrap {
    height: 340px;
    flex: 0 0 auto;
  }
  .all-card {
    flex: 0 0 auto;
    height: 360px;
    max-height: none;
  }
  .all-table-wrap {
    flex: 1 1 auto;
    height: auto;
  }
}

@media (max-width: 640px) {
  .channels-view {
    gap: 10px;
  }
  .page-title {
    font-size: 19px;
  }
  .detail-head {
    padding: 12px;
  }
  .detail-facts {
    margin: 0 12px 12px;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .keys-head,
  .all-head {
    padding: 10px 12px;
  }
  .all-head :deep(.el-input) {
    width: 100% !important;
  }
  .keys-toolbar {
    width: 100%;
    flex-wrap: wrap;
  }
  .keys-toolbar :deep(.el-input),
  .keys-toolbar :deep(.el-select) {
    flex: 1 1 140px;
    width: auto !important;
  }
  .table-wrap {
    margin: 0 12px;
    height: 300px;
  }
  .all-card {
    height: 340px;
  }
  .all-table-wrap {
    height: auto;
  }
  .keys-pager {
    padding: 8px 12px 10px;
  }
}
</style>