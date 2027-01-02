<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { channelsApi, logsApi, usersApi } from '../api'
import type { RequestLog } from '../api'
import { useAuthStore } from '../stores/auth'
import { copyText } from '../utils/copy'

const props = defineProps<{
  compact?: boolean
  dense?: boolean
  fill?: boolean
  bare?: boolean
}>()
const compact = computed(() => !!props.compact)
const dense = computed(() => !!props.dense)
const fill = computed(() => !!props.fill)
const bare = computed(() => !!props.bare)
const auth = useAuthStore()
// 管理员查看全部用户的日志，并可显示所属用户与按用户筛选；普通用户界面不变。
const isAdmin = computed(() => auth.isAdmin)

const list = ref<RequestLog[]>([])
const loading = ref(false)
const status = ref('')
const displayModel = ref('')
const range = ref<[Date, Date] | null>(null)
const channelFilter = ref<number | ''>('')
const channels = ref<Array<{ id: number; name: string }>>([])
const userFilter = ref<number | ''>('')
const users = ref<Array<{ id: number; email: string }>>([])
const page = ref(1)
const size = ref(50)
const total = ref(0)
const clearing = ref(false)
const detailVisible = ref(false)
const detailRow = ref<RequestLog | null>(null)

function fmtTime(ts: number) {
  if (!ts) return '-'
  const d = new Date(ts * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

function baseParams(): Record<string, string | number> {
  const params: Record<string, string | number> = {}
  if (status.value) params.status = status.value
  if (displayModel.value) params.display_model = displayModel.value
  if (channelFilter.value) params.channel_id = channelFilter.value
  if (isAdmin.value && userFilter.value !== '' && userFilter.value > 0) params.user_id = userFilter.value
  if (range.value && range.value.length === 2) {
    params.from = Math.floor(range.value[0].getTime() / 1000)
    // 结束时间包含当前分钟
    params.to = Math.floor(range.value[1].getTime() / 1000) + 1
  }
  return params
}

async function search() {
  page.value = 1
  await load()
}

function resetFilters() {
  status.value = ''
  displayModel.value = ''
  range.value = null
  channelFilter.value = ''
  userFilter.value = ''
  page.value = 1
  load()
}

function userLabel(row: RequestLog) {
  if (row.user_email) return row.user_email
  return row.user_id ? `#${row.user_id}` : 'Unattributed'
}

function errorSummary(row: RequestLog): string {
  if (row.error_code) return row.error_code
  const detail = (row.error_detail || '').trim().split('\n')[0]
  if (!detail) return ''
  return detail.length > 120 ? detail.slice(0, 120) + '…' : detail
}

function detailText(row: RequestLog | null): string {
  if (!row) return ''
  const parts: string[] = []
  if (row.error_code) parts.push(`error_code: ${row.error_code}`)
  if (row.upstream_status) parts.push(`http_status: ${row.upstream_status}`)
  const body = (row.error_detail || '').trim()
  if (body) parts.push(body)
  return parts.join('\n')
}

function openDetail(row: RequestLog) {
  detailRow.value = row
  detailVisible.value = true
}

async function copyDetail() {
  const text = detailText(detailRow.value)
  if (!text) return
  if (await copyText(text)) {
    ElMessage.success('Error details copied')
  } else {
    ElMessage.error('Copy failed; please select and copy manually')
  }
}

// 窄栏模式：固定最近 100 条（跨渠道），不传筛选参数、不查总数。
// 列与 Logs 页完全一致，便于对照排查。
async function loadLatest() {
  loading.value = true
  try {
    const params: Record<string, string | number> = { limit: 100, offset: 0 }
    list.value = await logsApi.list(params)
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to load logs')
  } finally {
    loading.value = false
  }
}

// 整页模式：筛选 + 分页
async function loadPage() {
  loading.value = true
  try {
    const params = { ...baseParams(), limit: size.value, offset: (page.value - 1) * size.value }
    list.value = await logsApi.list(params)
    total.value = await logsApi.count(baseParams())
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to load logs')
  } finally {
    loading.value = false
  }
}

async function load() {
  await (compact.value ? loadLatest() : loadPage())
}

async function loadFilters() {
  try {
    channels.value = await channelsApi.listAll()
  } catch {
    /* filters are optional */
  }
  if (isAdmin.value) {
    try {
      const all = await usersApi.list()
      users.value = all.map((u) => ({ id: u.id, email: u.email }))
    } catch {
      /* filters are optional */
    }
  }
}

function onSizeChange() {
  page.value = 1
  load()
}

// 与 ChannelsView 相同的清理动作：重置冷却/熔断，所有已登录用户均可调用。
async function clearCooldowns() {
  clearing.value = true
  try {
    await channelsApi.resetPenalties()
    ElMessage.success('Cooldowns cleared')
    await load()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to clear cooldowns')
  } finally {
    clearing.value = false
  }
}

onMounted(async () => {
  // 窄栏模式没有筛选控件，无需额外加载渠道/用户列表
  if (compact.value) {
    await load()
    return
  }
  await Promise.all([load(), loadFilters()])
})
</script>

<template>
  <el-card shadow="never" class="logs-panel" :class="{ compact, dense, fill, bare }">
    <template v-if="!bare" #header>
      <div v-if="compact" class="panel-head">
        <div class="panel-title">
          Recent requests<span v-if="list.length" class="panel-count"> · latest {{ list.length }}</span>
        </div>
        <el-button
          link
          type="primary"
          size="small"
          class="panel-action"
          :loading="clearing"
          :disabled="clearing"
          @click="clearCooldowns"
        >
          {{ clearing ? 'Clearing…' : 'Clear cooldowns' }}
        </el-button>
      </div>
      <div v-else class="filters">
        <div class="filter-main">
          <el-input
            v-model="displayModel"
            placeholder="Model"
            clearable
            class="f-model"
            @keyup.enter="search"
          />
          <el-select v-model="status" placeholder="Status" clearable class="f-status">
            <el-option label="Success" value="success" />
            <el-option label="Failed" value="error" />
          </el-select>
          <el-select v-model="channelFilter" placeholder="Channel" clearable filterable class="f-channel">
            <el-option v-for="c in channels" :key="c.id" :label="c.name" :value="c.id" />
          </el-select>
          <el-select
            v-if="isAdmin"
            v-model="userFilter"
            placeholder="User"
            clearable
            filterable
            class="f-user"
          >
            <el-option v-for="u in users" :key="u.id" :label="u.email" :value="u.id" />
          </el-select>
          <el-date-picker
            v-model="range"
            type="datetimerange"
            start-placeholder="From"
            end-placeholder="To"
            range-separator="–"
            class="f-range"
          />
        </div>
        <div class="filter-actions">
          <el-button type="primary" @click="search">Search</el-button>
          <el-button @click="resetFilters">Reset</el-button>
          <el-button size="small" :loading="clearing" :disabled="clearing" @click="clearCooldowns">
            {{ clearing ? 'Clearing…' : 'Clear cooldowns' }}
          </el-button>
          <el-select v-model="size" class="f-size" @change="onSizeChange">
            <el-option label="50 / page" :value="50" />
            <el-option label="100 / page" :value="100" />
            <el-option label="200 / page" :value="200" />
          </el-select>
        </div>
      </div>
    </template>
    <el-table
      v-loading="loading"
      :data="list"
      size="small"
      :height="fill ? '100%' : undefined"
      :max-height="fill ? undefined : (compact ? '66vh' : '70vh')"
      :empty-text="compact ? 'No requests yet' : 'No logs found'"
      class="log-table"
    >
      <el-table-column label="Time" width="140" class-name="nowrap">
        <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
      </el-table-column>
      <el-table-column v-if="isAdmin" label="User" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">{{ userLabel(row) }}</template>
      </el-table-column>
      <el-table-column prop="display_model" label="Model" min-width="140" show-overflow-tooltip />
      <el-table-column label="Channel" width="100" show-overflow-tooltip>
        <template #default="{ row }">{{ row.channel_name || `#${row.channel_id}` }}</template>
      </el-table-column>
      <el-table-column label="Upstream" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">
          {{ row.channel_name ? `${row.channel_name}/${row.upstream_model}` : row.upstream_model || '—' }}
        </template>
      </el-table-column>
      <el-table-column label="Tokens" width="70" class-name="nowrap" show-overflow-tooltip>
        <template #default="{ row }">{{ row.total_tokens }}</template>
      </el-table-column>
      <el-table-column prop="latency_ms" label="Latency (ms)" width="88" class-name="nowrap" />
      <el-table-column label="Status" width="74">
        <template #default="{ row }">
          <el-tag :type="row.status === 'success' ? 'success' : 'danger'" size="small">{{ row.status }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="error_code" label="Error" min-width="180" show-overflow-tooltip>
        <template #default="{ row }">
          <div class="error-col">
            <span v-if="errorSummary(row)" class="error-cell">{{ errorSummary(row) }}</span>
            <span v-else class="dim">—</span>
            <el-button
              v-if="row.status !== 'success' && (row.error_detail || row.error_code)"
              link
              type="primary"
              size="small"
              class="detail-link"
              @click="openDetail(row)"
            >
              Details
            </el-button>
          </div>
        </template>
      </el-table-column>
    </el-table>

    <div v-if="!compact" class="pager">
      <el-pagination
        v-model:current-page="page"
        :page-size="size"
        :total="total"
        layout="total, prev, pager, next"
        :disabled="loading"
        @current-change="load"
      />
    </div>

    <el-dialog v-model="detailVisible" title="Request error details" width="min(760px, 92vw)" append-to-body>
      <div v-if="detailRow" class="detail-meta">
        <div><span class="detail-label">Time</span><span>{{ fmtTime(detailRow.created_at) }}</span></div>
        <div v-if="isAdmin"><span class="detail-label">User</span><span>{{ userLabel(detailRow) }}</span></div>
        <div><span class="detail-label">Model</span><span>{{ detailRow.display_model }}</span></div>
        <div><span class="detail-label">Channel</span><span>{{ detailRow.channel_name || `#${detailRow.channel_id}` }}</span></div>
        <div>
          <span class="detail-label">Upstream</span>
          <span>{{ detailRow.channel_name ? `${detailRow.channel_name}/${detailRow.upstream_model}` : detailRow.upstream_model || '—' }}</span>
        </div>
        <div>
          <span class="detail-label">Status</span>
          <span>{{ detailRow.status }}<template v-if="detailRow.upstream_status"> · HTTP {{ detailRow.upstream_status }}</template></span>
        </div>
        <div><span class="detail-label">Error code</span><span class="detail-code">{{ detailRow.error_code || '—' }}</span></div>
      </div>
      <div class="detail-head">
        <span class="detail-label">Error detail</span>
        <el-button size="small" :disabled="!detailText(detailRow)" @click="copyDetail">Copy</el-button>
      </div>
      <pre class="detail-pre">{{ detailText(detailRow) || 'No error detail recorded.' }}</pre>
      <template #footer>
        <el-button @click="detailVisible = false">Close</el-button>
      </template>
    </el-dialog>

  </el-card>
</template>

<style scoped>
.panel-title {
  font-weight: 600;
  color: var(--ll-ink);
  margin-bottom: 6px;
}
/* 窄栏标题行：标题 + 行内动作，高度不随按钮变化 */
.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.panel-head .panel-title {
  margin-bottom: 0;
}
.panel-action {
  flex-shrink: 0;
}
.panel-count {
  font-weight: 400;
  color: var(--ll-muted);
}
.filters {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: nowrap;
  gap: 6px;
  min-width: 0;
}
.filter-main {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.filter-actions {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 6px;
  margin-left: auto;
}
.filter-actions :deep(.el-button) {
  margin-left: 0;
}
/* 宽度按比例伸缩，桌面单行展示，窄屏自动收缩/换行而不溢出。 */
.filter-main :deep(.f-model) { flex: 1 1 100px; min-width: 80px; max-width: 180px; }
.filter-main :deep(.f-status) { flex: 0 1 100px; min-width: 86px; }
.filter-main :deep(.f-channel) { flex: 0 1 120px; min-width: 96px; }
.filter-main :deep(.f-user) { flex: 0 1 150px; min-width: 110px; }
.filter-main :deep(.f-range) { flex: 1 1 220px; min-width: 200px; max-width: 320px; width: auto !important; }
.filter-actions :deep(.f-size) { flex: 0 0 auto; width: 112px; }
@media (max-width: 1240px) {
  .filters { flex-wrap: wrap; align-items: center; }
  .filter-actions { margin-left: 0; }
}
.pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 8px;
}
.log-table :deep(.el-table .cell) {
  padding: 0 6px;
  line-height: 1.2;
  white-space: nowrap;
}
.log-table :deep(.el-tag) {
  white-space: nowrap;
}
/* 每条日志只占一行：超长错误信息截断，完整内容由 tooltip 展示 */
.error-cell {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  word-break: normal;
  font-size: 11.5px;
  line-height: 1.25;
}
.error-col {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  min-width: 0;
  white-space: nowrap;
}
.error-col .error-cell {
  flex: 1 1 auto;
  min-width: 0;
}
.detail-link {
  flex-shrink: 0;
  padding: 0;
  height: auto;
}
.detail-meta {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 6px 16px;
  margin-bottom: 10px;
  font-size: 12px;
}
.detail-meta > div {
  display: flex;
  gap: 8px;
  min-width: 0;
}
.detail-meta > div > span:last-child {
  overflow-wrap: anywhere;
  min-width: 0;
}
.detail-label {
  color: var(--ll-muted);
  flex-shrink: 0;
}
.detail-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
}
.detail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 6px;
  font-size: 12px;
}
.detail-pre {
  margin: 0;
  padding: 10px 12px;
  max-height: min(52vh, 420px);
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
  background: var(--ll-soft);
  border: 1px solid var(--ll-border);
  border-radius: 10px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--ll-ink);
}
.dim {
  color: var(--ll-muted);
}
/* 密集模式（Channels 页底部）：紧凑但保持可读性 */
.logs-panel.dense :deep(.el-card__header) {
  padding: 8px 12px;
}
.logs-panel.dense .panel-title {
  font-size: 12px;
  margin-bottom: 0;
}
.logs-panel.dense :deep(.el-table) {
  font-size: 11.5px;
}
.logs-panel.dense :deep(.el-table .cell) {
  line-height: 1.35;
  padding: 0 6px;
}
.logs-panel.dense :deep(.el-table .el-table__cell) {
  padding: 5px 6px;
}
.logs-panel.dense :deep(.el-table__header .el-table__cell) {
  padding: 8px 6px;
  height: 38px;
}
.logs-panel.dense :deep(.el-tag) {
  font-size: 10px;
  height: 19px;
  padding: 0 6px;
}
.logs-panel.dense .error-cell {
  font-size: 11px;
  line-height: 1.35;
}
/* 填充模式：卡片占满外部固定高度，表格撑满剩余空间并内部滚动 */
.logs-panel.fill {
  height: 100%;
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}
.logs-panel.bare {
  border: none;
  border-radius: 0;
  box-shadow: none;
}
.logs-panel.fill :deep(.el-card__body) {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 0;
}
.logs-panel.fill :deep(.el-table) {
  flex: 1 1 auto;
  min-height: 0;
}
</style>
