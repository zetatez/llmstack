<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { CircleCheck, CircleClose, CopyDocument, Key, Plus, Refresh, Search } from '@element-plus/icons-vue'
import { tokensApi } from '../api'
import type { GatewayToken } from '../api'
import { fmtDateTime } from '../utils/format'
import { useCopy } from '../utils/copy'
import { useGatewayEndpoint } from '../utils/gateway'

const list = ref<GatewayToken[]>([])
const loading = ref(false)
const { endpoint: gatewayBase, endpoints: gatewayEndpoints, loadGatewayEndpoint, selectEndpoint } = useGatewayEndpoint()
function onEndpointChange(url: string) { selectEndpoint(url) }
const query = ref('')
const page = ref(1)
const pageSize = ref(50)
const { copied, copy } = useCopy()

// 明文仅在创建/重置时通过弹窗展示，列表只保留末四位。
const plainToken = ref('')
const plainVisible = ref(false)

const { copied: plainCopied, copy: copyPlain } = useCopy()
const createDialog = reactive({ visible: false, name: '', expiresInDays: 0, busy: false })

const nowSec = () => Math.floor(Date.now() / 1000)

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return list.value
  return list.value.filter((t) =>
    (t.name || 'default').toLowerCase().includes(q) ||
    (t.token_tail || '').toLowerCase().includes(q),
  )
})

const paged = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return filtered.value.slice(start, start + pageSize.value)
})

const stats = computed(() => {
  const total = list.value.length
  const active = list.value.filter((t) => t.enabled === 1 && !isExpired(t)).length
  const disabled = total - active
  return { total, active, disabled }
})

watch(query, () => { page.value = 1 })

function isExpired(t: GatewayToken): boolean {
  return !!t.expires_at && t.expires_at <= nowSec()
}

async function load() {
  loading.value = true
  try {
    list.value = await tokensApi.list()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to load tokens')
  } finally {
    loading.value = false
  }
}

function openCreate() {
  Object.assign(createDialog, { visible: true, name: '', expiresInDays: 0, busy: false })
}

async function submitCreate() {
  createDialog.busy = true
  try {
    const t = await tokensApi.create({
      name: createDialog.name.trim() || 'default',
      expires_in_days: +createDialog.expiresInDays || 0,
    })
    createDialog.visible = false
    showPlain(t.token || '')
    await load()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to create token')
  } finally {
    createDialog.busy = false
  }
}

function showPlain(token: string) {
  plainToken.value = token
  plainVisible.value = !!token
}

async function copyToken(t: GatewayToken) {
  try {
    const r = await tokensApi.reveal(t.id)
    const plain = r.token || ''
    if (!plain) {
      ElMessage.error('Token cannot be recovered')
      return
    }
    if (await copy(plain, `token:${t.id}`)) ElMessage.success('Copied')
    else ElMessage.error('Copy failed')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to copy token')
  }
}

async function toggle(t: GatewayToken) {
  const next = t.enabled ? 0 : 1
  try {
    await tokensApi.update(t.id, { enabled: next })
    t.enabled = next
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Operation failed')
  }
}

async function resetKey(t: GatewayToken) {
  try {
    await ElMessageBox.confirm(`Reset API key "${t.name}"? The old key stops working immediately.`, 'Reset API Key', { type: 'warning' })
  } catch { return }
  try {
    const r = await tokensApi.rotate(t.id)
    showPlain(r.token || '')
    ElMessage.success('API key reset')
    await load()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to reset API key')
  }
}

async function copyGatewayBase() {
  if (await copy(gatewayBase.value, 'gw')) ElMessage.success('Copied')
}

async function remove(t: GatewayToken) {
  try {
    await ElMessageBox.confirm(`Delete token "${t.name}"? Clients using it will lose access.`, 'Delete token', { type: 'warning' })
  } catch { return }
  try {
    await tokensApi.remove(t.id)
    list.value = list.value.filter((x) => x.id !== t.id)
    if (paged.value.length === 0 && page.value > 1) page.value -= 1
    ElMessage.success('Deleted')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to delete')
  }
}

onMounted(async () => {
  await Promise.all([load(), loadGatewayEndpoint()])
})
</script>

<template>
  <div class="tokens-view">
    <div class="view-head">
      <div class="view-head-main">
        <div class="view-eyebrow">Workspace</div>
        <h1 class="view-title">API Keys</h1>
        <p class="view-sub">Create and manage gateway keys for accessing your models.</p>
      </div>
      <div class="view-actions">
        <el-button :loading="loading" @click="load">
          <el-icon :size="14"><Refresh /></el-icon>
          <span>Refresh</span>
        </el-button>
        <el-button type="primary" @click="openCreate">
          <el-icon :size="14"><Plus /></el-icon>
          <span>New API Key</span>
        </el-button>
      </div>
    </div>

    <div class="gateway-bar">
      <span class="gl">Gateway endpoint</span>
      <el-select
        :model-value="gatewayBase"
        class="endpoint-select"
        size="small"
        placeholder="Gateway endpoint"
        @change="onEndpointChange"
      >
        <el-option v-for="ep in gatewayEndpoints" :key="ep" :label="ep" :value="ep" />
      </el-select>
      <el-button link type="primary" size="small" @click="copyGatewayBase">
        <el-icon :size="14"><CopyDocument /></el-icon>&nbsp;{{ copied === 'gw' ? 'Copied' : 'Copy' }}
      </el-button>
    </div>

    <div class="stat-strip">
      <div class="mini-stat">
        <div class="mini-icon primary"><el-icon :size="16"><Key /></el-icon></div>
        <div class="mini-meta">
          <span class="mini-label">Total keys</span>
          <span class="mini-value">{{ stats.total }}</span>
        </div>
      </div>
      <div class="mini-stat">
        <div class="mini-icon success"><el-icon :size="16"><CircleCheck /></el-icon></div>
        <div class="mini-meta">
          <span class="mini-label">Active</span>
          <span class="mini-value">{{ stats.active }}</span>
        </div>
      </div>
      <div class="mini-stat">
        <div class="mini-icon muted"><el-icon :size="16"><CircleClose /></el-icon></div>
        <div class="mini-meta">
          <span class="mini-label">Disabled / expired</span>
          <span class="mini-value">{{ stats.disabled }}</span>
        </div>
      </div>
    </div>

    <el-card shadow="never" class="tokens-card">
      <div class="panel-head">
        <div class="panel-title-wrap">
          <span class="section-title">Keys</span>
          <span class="section-sub">{{ filtered.length }} of {{ list.length }} shown</span>
        </div>
        <el-tooltip content="Search by key name or suffix" placement="top">
          <el-input
            v-model="query"
            placeholder="Search keys"
            clearable
            :prefix-icon="Search"
            style="width: 200px"
          />
        </el-tooltip>
      </div>

      <div class="table-wrap">
        <el-table
          v-loading="loading"
          :data="paged"
          size="small"
          height="100%"
          row-key="id"
          class="dense-table tokens-table"
          empty-text="No API keys yet — create one to get started"
        >
          <el-table-column label="Name" min-width="150" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="key-name">{{ row.name || 'default' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="API Key" width="140">
            <template #default="{ row }">
              <code class="token-code">sk-...{{ row.token_tail || '****' }}</code>
            </template>
          </el-table-column>
          <el-table-column label="Status" width="124">
            <template #default="{ row }">
              <div class="status-cell">
                <el-switch :model-value="row.enabled === 1" size="small" @change="toggle(row)" />
                <el-tag v-if="isExpired(row)" type="danger" size="small">Expired</el-tag>
                <el-tag v-else :type="row.enabled === 1 ? 'success' : 'info'" size="small">
                  {{ row.enabled === 1 ? 'Active' : 'Off' }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="Expires" width="132">
            <template #default="{ row }">
              <span :class="{ dim: !row.expires_at }">{{ row.expires_at ? fmtDateTime(row.expires_at) : 'Never' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="Last used" width="132">
            <template #default="{ row }">
              <span :class="{ dim: !row.last_used_at }">{{ fmtDateTime(row.last_used_at, 'Never') }}</span>
            </template>
          </el-table-column>
          <el-table-column label="Created" width="132">
            <template #default="{ row }">{{ fmtDateTime(row.created_at) }}</template>
          </el-table-column>
          <el-table-column label="Actions" width="240" fixed="right" class-name="actions-col">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="copyToken(row)">
                {{ copied === `token:${row.id}` ? 'Copied' : 'Copy' }}
              </el-button>
              <el-button link type="primary" size="small" @click="resetKey(row)">Reset API Key</el-button>
              <el-button link type="danger" size="small" @click="remove(row)">Delete</el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <div v-if="filtered.length > pageSize" class="panel-pager">
        <el-pagination
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :page-sizes="[50, 100, 200]"
          :total="filtered.length"
          layout="total, sizes, prev, pager, next"
          size="small"
          background
        />
      </div>
    </el-card>

    <el-dialog v-model="createDialog.visible" title="New API Key" width="480px">
      <el-form label-width="120px">
        <el-form-item label="Name">
          <el-input v-model="createDialog.name" placeholder="e.g. claude-code / laptop" />
        </el-form-item>
        <el-form-item label="Expires in (days)">
          <el-input-number v-model="createDialog.expiresInDays" :min="0" :max="3650" />
          <span class="tip">0 = never expires</span>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="createDialog.visible = false">Cancel</el-button>
        <el-button type="primary" :loading="createDialog.busy" @click="submitCreate">Create</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="plainVisible" title="Your API Key" width="560px">
      <el-alert type="warning" :closable="false" class="mb" title="Copy it now. It will not be shown in the token list." />
      <div class="token-row">
        <code class="token-plain">{{ plainToken }}</code>
        <el-button type="primary" size="small" @click="copyPlain(plainToken, 'plain')">
          {{ plainCopied === 'plain' ? 'Copied' : 'Copy' }}
        </el-button>
      </div>
    </el-dialog>
  </div>
</template>

<style scoped>
.tokens-table :deep(.actions-col .cell) {
  white-space: nowrap;
}
.tokens-view {
  display: flex;
  flex-direction: column;
  gap: 10px;
  height: calc(100vh - 60px);
  min-height: 540px;
}
.gateway-bar {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding: 8px 12px;
  border: 1px solid var(--ll-border);
  border-radius: 12px;
  background: #ffffff;
  box-shadow: var(--ll-shadow-sm);
}
.gateway-bar .gl {
  font-size: 10px;
  font-weight: 650;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--ll-subtle);
}
.endpoint-select {
  width: 420px;
  max-width: 100%;
}
.endpoint-select :deep(.el-select__wrapper) {
  min-height: 28px;
  padding: 0 8px;
  background: var(--ll-soft);
  box-shadow: none;
  border-radius: 6px;
}
.endpoint-select :deep(.el-select__selected-item) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
  color: var(--ll-primary);
}
.endpoint-select :deep(.el-select__caret) {
  color: var(--ll-muted);
}
.stat-strip {
  flex-shrink: 0;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}
.mini-stat {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid var(--ll-border);
  border-radius: 12px;
  background: #ffffff;
  box-shadow: var(--ll-shadow-sm);
}
.mini-icon {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.mini-icon.primary {
  color: var(--ll-primary);
  background: var(--ll-primary-soft);
}
.mini-icon.success {
  color: #15803d;
  background: #ecfdf3;
}
.mini-icon.muted {
  color: #667085;
  background: var(--ll-soft);
}
.mini-meta {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.mini-label {
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: var(--ll-subtle);
}
.mini-value {
  font-size: 16px;
  font-weight: 700;
  color: var(--ll-ink);
  line-height: 1.25;
  font-variant-numeric: tabular-nums;
}
.tokens-card {
  flex: 1 1 auto;
  min-height: 200px;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.tokens-card :deep(.el-card__body) {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 0;
}
.table-wrap {
  flex: 1 1 auto;
  min-height: 0;
  margin: 0 12px;
}
.panel-pager {
  flex-shrink: 0;
  display: flex;
  justify-content: flex-end;
  padding: 6px 12px 8px;
}
.key-name {
  font-weight: 600;
  color: var(--ll-ink);
}
.token-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  color: var(--ll-muted);
  background: var(--ll-soft);
  border-radius: 5px;
  padding: 1px 6px;
  white-space: nowrap;
}
.status-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}
.dim {
  color: var(--ll-subtle);
}
.mb {
  margin-bottom: 8px;
}
.tip {
  font-size: 11.5px;
  color: var(--ll-muted);
  margin-left: 8px;
}
.token-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.token-plain {
  flex: 1;
  word-break: break-all;
  background: var(--ll-soft);
  padding: 8px 10px;
  border-radius: 6px;
}
@media (max-width: 900px) {
  .tokens-view {
    height: auto;
    min-height: 0;
  }
  .stat-strip {
    grid-template-columns: 1fr;
  }
  .tokens-card {
    min-height: 0;
  }
  .table-wrap {
    height: 52vh;
    flex: 0 0 auto;
  }
}
</style>
