<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { settingsApi, type SettingItem } from '../api'
import { Setting, Monitor, WarningFilled, Timer, Refresh, User, Document, Search } from '@element-plus/icons-vue'

const form = reactive<Record<string, string>>({})
const rows = ref<SettingItem[]>([])
const original = ref<Record<string, string>>({})
const loading = ref(false)
const saving = ref(false)
const active = ref('')
const query = ref('')

interface SettingMeta {
  type: 'number' | 'boolean' | 'text'
  min?: number
  max?: number
  step?: number
}
const meta: Record<string, SettingMeta> = {
  default_timeout_ms: { type: 'number', min: 1000, step: 5000 },
  log_retain_days: { type: 'number', min: 1, max: 3650, step: 1 },
  pull_interval_min: { type: 'number', min: 0, step: 10 },
  pull_default_priority: { type: 'number', min: -10, max: 10, step: 1 },
  pull_default_weight: { type: 'number', min: 1, step: 1 },
  rate_limit_qps: { type: 'number', min: 0, step: 1 },
  rate_limit_concurrency: { type: 'number', min: 0, step: 1 },
  circuit_fail_threshold: { type: 'number', min: 1, step: 1 },
  circuit_fail_window_s: { type: 'number', min: 1, step: 5 },
  circuit_quota_cooldown_s: { type: 'number', min: 1, step: 5 },
  circuit_probe_backoff_s: { type: 'number', min: 1, step: 5 },
  public_url: { type: 'text' },
  registration_enabled: { type: 'boolean' },
  registration_email_domains: { type: 'text' },
  registration_invite_required: { type: 'boolean' },
}

// key -> 友好标题
const titles: Record<string, string> = {
  default_timeout_ms: 'Default timeout',
  log_retain_days: 'Log retention',
  pull_interval_min: 'Pull interval',
  pull_default_priority: 'New route priority',
  pull_default_weight: 'New route weight',
  gateway_prefix: 'Gateway prefix',
  public_url: 'Public URL',
  circuit_fail_threshold: 'Failure threshold',
  circuit_fail_window_s: 'Failure window',
  circuit_quota_cooldown_s: 'Quota cooldown',
  circuit_probe_backoff_s: 'Probe backoff',
  rate_limit_qps: 'Requests per second',
  rate_limit_concurrency: 'Concurrent requests',
  registration_enabled: 'Public registration',
  registration_email_domains: 'Allowed email domains',
  registration_invite_required: 'Require invite code',
}
function title(key: string): string {
  return titles[key] || key
}

// 分类 -> 图标 / 副标题
const sectionIcon: Record<string, any> = {
  Basic: Setting,
  Runtime: Monitor,
  Failover: WarningFilled,
  'Rate limit': Timer,
  'Auto-pull': Refresh,
  Registration: User,
  Logging: Document,
}
const sectionDesc: Record<string, string> = {
  Basic: 'General platform defaults applied when a channel has no override.',
  Runtime: 'Read-only runtime configuration (set via environment).',
  Failover: 'Circuit-breaker thresholds, cooldowns and recovery probing.',
  'Rate limit': "Per-user throttling applied at the gateway (shared across all of a user's tokens). 0 disables a limit.",
  'Auto-pull': 'Automatic discovery and sync of upstream models.',
  Registration: 'Control public email signup, invite codes and allowed email domains.',
  Logging: 'Request log retention performed on startup.',
}

const groups = computed(() => {
  const out: { classification: string; items: SettingItem[] }[] = []
  for (const it of rows.value) {
    let g = out.find((x) => x.classification === it.classification)
    if (!g) {
      g = { classification: it.classification, items: [] }
      out.push(g)
    }
    g.items.push(it)
  }
  return out
})

const current = computed(() => groups.value.find((g) => g.classification === active.value) || groups.value[0])

const searching = computed(() => !!query.value.trim())

function matchRow(row: SettingItem, q: string): boolean {
  if (!q) return true
  return [row.key, title(row.key), row.description || '', row.classification]
    .some((v) => v.toLowerCase().includes(q))
}

const searchResults = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return []
  return rows.value.filter((row) => matchRow(row, q))
})

// 搜索时侧边栏只列出包含匹配项的配置分类，并显示匹配数量
const navGroups = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return groups.value
  return groups.value
    .map((g) => ({ classification: g.classification, items: g.items.filter((it) => matchRow(it, q)) }))
    .filter((g) => g.items.length > 0)
})

const displayItems = computed(() => (searching.value ? searchResults.value : current.value?.items ?? []))

function selectCategory(classification: string) {
  query.value = ''
  active.value = classification
}

function isEditable(row: SettingItem): boolean {
  return !!meta[row.key]
}

async function load() {
  loading.value = true
  try {
    rows.value = await settingsApi.get()
    for (const it of rows.value) form[it.key] = it.val
    original.value = Object.fromEntries(rows.value.map((it) => [it.key, String(it.val)]))
    if (!active.value && groups.value.length) active.value = groups.value[0].classification
  } finally { loading.value = false }
}

const dirty = computed(() =>
  rows.value.some((r) => meta[r.key] && String(form[r.key]) !== (original.value[r.key] ?? String(r.val))),
)

function resetChanges() {
  for (const it of rows.value) form[it.key] = original.value[it.key] ?? String(it.val)
}

async function save() {
  saving.value = true
  try {
    const payload = rows.value
      .filter((r) => meta[r.key])
      .map((r) => ({ key: r.key, val: String(form[r.key]) }))
    await settingsApi.update(payload)
    ElMessage.success('Saved')
    await load()
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to save') } finally { saving.value = false }
}

onMounted(load)
</script>

<template>
  <div class="settings-view" v-loading="loading">
    <div class="view-head">
      <div class="view-head-main">
        <div class="view-eyebrow">Administration</div>
        <h1 class="view-title">Settings</h1>
        <p class="view-sub">Platform-level configuration for gateways, failover, registration and logging.</p>
      </div>
      <div class="view-actions">
        <el-input
          v-model="query"
          placeholder="Search settings..."
          clearable
          :prefix-icon="Search"
          class="search-input"
        />
        <span v-if="dirty" class="dirty">Unsaved changes</span>
        <el-button v-if="dirty" :disabled="saving" @click="resetChanges">Discard</el-button>
        <el-button type="primary" :loading="saving" :disabled="!dirty || saving" @click="save">Save changes</el-button>
      </div>
    </div>

    <div class="settings-body">
      <el-card shadow="never" class="nav-card">
        <div class="nav-label">Categories</div>
        <nav class="settings-nav">
          <button
            v-for="g in navGroups"
            :key="g.classification"
            type="button"
            class="nav-item"
            :class="{ active: !searching && g.classification === current?.classification }"
            @click="selectCategory(g.classification)"
          >
            <el-icon :size="14"><component :is="sectionIcon[g.classification] || Setting" /></el-icon>
            <span class="nav-text">{{ g.classification }}</span>
            <span class="nav-count">{{ g.items.length }}</span>
          </button>
        </nav>
      </el-card>

      <el-card shadow="never" class="content-card" v-if="searching || current">
        <div class="content-head">
          <div class="content-head-text">
            <div class="content-title">{{ searching ? 'Search results' : current?.classification }}</div>
            <div class="content-sub">
              <template v-if="searching">Matching settings across all categories for “{{ query.trim() }}”.</template>
              <template v-else>{{ sectionDesc[current?.classification || ''] || 'Platform-level configuration.' }}</template>
            </div>
          </div>
          <el-tag size="small" effect="plain" round>
            {{ searching ? `${searchResults.length} match${searchResults.length === 1 ? '' : 'es'}` : `${current?.items.length ?? 0} items` }}
          </el-tag>
        </div>

        <div v-if="displayItems.length" class="settings-list">
          <div
            v-for="row in displayItems"
            :key="row.key"
            class="setting-row"
            :class="{ 'is-readonly': !isEditable(row) }"
          >
            <div class="row-info">
              <div class="row-title">
                <span>{{ title(row.key) }}</span>
                <el-tag v-if="searching" size="small" type="info" effect="plain" round>{{ row.classification }}</el-tag>
                <el-tag v-if="!isEditable(row)" size="small" type="info" effect="plain" round>read-only</el-tag>
              </div>
              <div class="row-desc">{{ row.description || '—' }}</div>
            </div>
            <div class="row-control">
              <el-switch
                v-if="meta[row.key]?.type === 'boolean'"
                :model-value="form[row.key] === '1'"
                :disabled="!isEditable(row)"
                @update:model-value="(v: string | number | boolean) => (form[row.key] = v ? '1' : '0')"
              />
              <el-input
                v-else-if="meta[row.key]?.type === 'text'"
                v-model="form[row.key]"
                placeholder="e.g. example.com, partner.org"
                class="text-control"
                :disabled="!isEditable(row)"
              />
              <el-input-number
                v-else-if="meta[row.key]?.type === 'number'"
                :model-value="Number(form[row.key])"
                :min="meta[row.key].min" :max="meta[row.key].max" :step="meta[row.key].step ?? 1"
                :disabled="!isEditable(row)"
                class="number-control"
                controls-position="right"
              />
              <code v-else class="val">{{ form[row.key] || '—' }}</code>
            </div>
          </div>
        </div>
        <div v-else class="search-empty">
          <el-empty :description="`No settings match “${query.trim()}”`" :image-size="52" />
        </div>
      </el-card>
    </div>
  </div>
</template>

<style scoped>
.settings-view {
  display: flex;
  flex-direction: column;
  min-height: 0;
}
.settings-body {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}
.search-input {
  width: 240px;
}
.search-empty {
  padding: 8px 0 14px;
}
.nav-card {
  width: 204px;
  flex: 0 0 204px;
  position: sticky;
  top: 16px;
}
.nav-card :deep(.el-card__body) {
  padding: 10px 8px;
}
.nav-label {
  padding: 2px 8px 7px;
  font-size: 9.5px;
  font-weight: 650;
  letter-spacing: 0.1em;
  text-transform: uppercase;
  color: var(--ll-subtle);
}
.settings-nav {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.nav-item {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 7px 8px;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: var(--ll-muted);
  font: inherit;
  font-size: 12px;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}
.nav-item:hover {
  background: var(--ll-hover);
  color: var(--ll-ink);
}
.nav-item.active {
  background: var(--ll-primary-soft);
  color: var(--ll-primary);
  font-weight: 650;
}
.nav-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.nav-count {
  font-size: 10px;
  color: var(--ll-subtle);
  background: var(--ll-soft);
  border-radius: 999px;
  padding: 1px 6px;
  line-height: 1.4;
  font-variant-numeric: tabular-nums;
}
.nav-item.active .nav-count {
  background: #fff;
  color: var(--ll-primary);
}
.content-card {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
}
.content-card :deep(.el-card__body) {
  padding: 0;
}
.content-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  padding: 12px 14px;
  border-bottom: 1px solid var(--ll-border);
  background: #fbfcfe;
}
.content-head-text {
  min-width: 0;
}
.content-title {
  font-size: 13.5px;
  font-weight: 650;
  color: var(--ll-ink);
  line-height: 1.3;
}
.content-sub {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ll-muted);
  line-height: 1.4;
}
.settings-list {
  padding: 0 14px;
}
.setting-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  padding: 9px 0;
  border-top: 1px solid var(--ll-border);
}
.setting-row:first-child {
  border-top: none;
}
.setting-row:hover .row-title {
  color: var(--ll-primary);
}
.setting-row.is-readonly {
  background: transparent;
}
.row-info {
  min-width: 0;
  flex: 1;
}
.row-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ll-ink);
  transition: color 0.15s ease;
}
.row-desc {
  font-size: 11.5px;
  color: var(--ll-muted);
  margin-top: 1px;
  line-height: 1.35;
  overflow-wrap: anywhere;
}
.row-control {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  min-width: 190px;
}
.text-control {
  width: 260px;
}
.number-control {
  width: 130px;
}
.val {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  color: var(--ll-muted);
  background: var(--ll-soft);
  border-radius: 6px;
  padding: 2px 7px;
  word-break: break-all;
  max-width: 320px;
}
.save-area { display: flex; align-items: center; gap: 8px; }
.dirty {
  font-size: 11px;
  font-weight: 600;
  color: #b54708;
  background: #fffaeb;
  border: 1px solid #fde6c4;
  border-radius: 999px;
  padding: 2px 8px;
  white-space: nowrap;
}
.mt { margin-top: 8px; }
.tip { font-size: 11.5px; color: var(--ll-muted); line-height: 1.4; }
.code :deep(textarea) {
  font-family: ui-monospace, SFMono-Regular, Consolas, monospace;
  font-size: 12px;
  line-height: 1.4;
  tab-size: 2;
  white-space: pre;
}
@media (max-width: 900px) {
  .settings-body {
    flex-direction: column;
  }
  .nav-card {
    width: 100%;
    flex: none;
    position: static;
  }
  .settings-nav {
    flex-direction: row;
    flex-wrap: wrap;
  }
  .nav-item {
    width: auto;
    flex: 0 0 auto;
  }
  .nav-label {
    display: none;
  }
  .content-card {
    width: 100%;
  }
  .setting-row {
    align-items: flex-start;
    flex-direction: column;
    gap: 8px;
  }
  .row-control {
    width: 100%;
    justify-content: flex-start;
    min-width: 0;
  }
  .text-control {
    width: 100%;
  }
  .val {
    max-width: 100%;
  }
}
</style>
