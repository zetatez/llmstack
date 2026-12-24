<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { gatewayApi, invitesApi, usersApi, type AdminUser, type RegistrationInvite } from '../api'
import { publicOrigin } from '../utils/gateway'
import { copyText } from '../utils/copy'
import { fmtDateTime } from '../utils/format'
import { Refresh, RefreshRight, CopyDocument } from '@element-plus/icons-vue'

const list = ref<AdminUser[]>([])
const loading = ref(false)
const busyId = ref<number | null>(null)

const invite = ref<RegistrationInvite | null>(null)
const invitesLoading = ref(false)
const refreshingInvite = ref(false)
const inviteOrigin = ref(window.location.origin)

const inviteLink = computed(() =>
  invite.value ? `${inviteOrigin.value}/register?invite=${encodeURIComponent(invite.value.code)}` : ''
)

async function load() {
  loading.value = true
  try {
    list.value = await usersApi.list()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to load users')
  } finally {
    loading.value = false
  }
}

async function loadInvites() {
  invitesLoading.value = true
  try {
    const [current, endpoints] = await Promise.all([
      invitesApi.current(),
      gatewayApi.endpoints().catch(() => [] as string[]),
    ])
    invite.value = current
    inviteOrigin.value = publicOrigin(endpoints || [])
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to load invite code')
  } finally {
    invitesLoading.value = false
  }
}

async function copyInvite() {
  if (!invite.value) return
  if (await copyText(inviteLink.value)) {
    ElMessage.success('Invite link copied')
  } else {
    ElMessage.error('Copy failed; please select and copy manually')
  }
}

async function refreshInvite() {
  if (refreshingInvite.value) return
  try {
    await ElMessageBox.confirm(
      'Refresh the invite code? The current code will stop working immediately.',
      'Refresh invite code',
      { type: 'warning' },
    )
  } catch { return }
  refreshingInvite.value = true
  try {
    invite.value = await invitesApi.refresh()
    ElMessage.success('Invite code refreshed')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to refresh invite code')
  } finally {
    refreshingInvite.value = false
  }
}

function userStatusLabel(status: number): string {
  if (status === 2) return 'Pending'
  if (status === 1) return 'Enabled'
  return 'Disabled'
}

function userStatusType(status: number): 'success' | 'warning' | 'danger' {
  if (status === 2) return 'warning'
  if (status === 1) return 'success'
  return 'danger'
}

async function toggleStatus(u: AdminUser) {
  const approving = u.status === 2
  const next = u.status === 1 ? 0 : 1
  if (next === 0) {
    try {
      await ElMessageBox.confirm(`Disable "${u.email}"? Existing sessions and API calls will stop immediately.`, 'Disable user', { type: 'warning' })
    } catch { return }
  }
  busyId.value = u.id
  try {
    await usersApi.setStatus(u.id, next)
    ElMessage.success(approving ? 'User approved' : next === 1 ? 'User enabled' : 'User disabled')
    await load()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Operation failed')
  } finally {
    busyId.value = null
  }
}

async function resetPassword(u: AdminUser) {
  let password = ''
  try {
    const res = await ElMessageBox.prompt(`Set a new password for ${u.email}. Existing sessions will be revoked.`, 'Reset password', {
      inputType: 'password',
      inputPlaceholder: 'At least 8 characters',
      inputValidator: (v) => (v || '').length >= 8 || 'Password must be at least 8 characters',
      confirmButtonText: 'Update password',
      cancelButtonText: 'Cancel',
    })
    password = res.value
  } catch { return }
  busyId.value = u.id
  try {
    await usersApi.resetPassword(u.id, password)
    ElMessage.success('Password updated; existing sessions revoked')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to reset password')
  } finally {
    busyId.value = null
  }
}

async function removeUser(u: AdminUser) {
  try {
    await ElMessageBox.confirm(
      `Delete "${u.email}" and all of its channels, keys, routes, API keys and logs? This cannot be undone.`,
      'Delete user',
      { type: 'warning', confirmButtonText: 'Delete', confirmButtonClass: 'el-button--danger' },
    )
  } catch { return }
  busyId.value = u.id
  try {
    await usersApi.remove(u.id)
    ElMessage.success('User deleted')
    await load()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to delete user')
  } finally {
    busyId.value = null
  }
}

function refreshAll() {
  void load()
  void loadInvites()
}

onMounted(refreshAll)
</script>

<template>
  <div class="users-view">
    <div class="view-head">
      <div class="view-head-main">
        <div class="view-eyebrow">Administration</div>
        <h1 class="view-title">Users</h1>
        <p class="view-sub">Each user has isolated channels, keys, routes, API keys and logs.</p>
      </div>
      <div class="view-actions">
        <el-button :loading="loading || invitesLoading" @click="refreshAll">
          <el-icon :size="14"><Refresh /></el-icon>
          <span>Refresh</span>
        </el-button>
      </div>
    </div>

    <el-card shadow="never" class="panel-card invites-card compact-invite-card">
      <div v-loading="invitesLoading" class="invite-bar">
        <template v-if="invite">
          <span class="invite-title">Invite code</span>
          <code class="invite-value">{{ invite.code }}</code>
          <code class="invite-value link" :title="inviteLink">{{ inviteLink }}</code>
          <span class="invite-meta">Expires {{ fmtDateTime(invite.expires_at) }}</span>
          <span class="invite-actions">
            <el-button size="small" @click="copyInvite">
              <el-icon :size="13"><CopyDocument /></el-icon>&nbsp;Copy link
            </el-button>
            <el-button
              size="small"
              type="warning"
              plain
              :loading="refreshingInvite"
              @click="refreshInvite"
            >
              <el-icon :size="13"><RefreshRight /></el-icon>&nbsp;Refresh
            </el-button>
          </span>
        </template>
        <span v-else class="dim">No invite code available.</span>
      </div>
    </el-card>

    <el-card shadow="never" class="panel-card members-card">
      <div class="panel-head">
        <div class="panel-title-wrap">
          <span class="section-title">Members</span>
          <span class="section-sub">{{ list.length }} user(s)</span>
        </div>
        <el-tag size="small" effect="plain" round>Isolated workspaces</el-tag>
      </div>
      <div class="table-wrap">
        <el-table
          v-loading="loading"
          :data="list"
          size="small"
          row-key="id"
          max-height="380"
          class="dense-table"
          empty-text="No users yet"
        >
          <el-table-column prop="id" label="ID" width="48" />
          <el-table-column label="Name" min-width="130" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="user-name">{{ row.name || '—' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="Email" min-width="190" show-overflow-tooltip>
            <template #default="{ row }">
              <div class="user-cell">
                <span class="user-avatar">{{ (row.name || row.email || 'U').charAt(0).toUpperCase() }}</span>
                <span class="user-email">{{ row.email }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="Role" width="76">
            <template #default="{ row }">
              <el-tag size="small" :type="row.role === 'admin' ? 'warning' : 'info'" effect="plain">{{ row.role }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="Status" width="88">
            <template #default="{ row }">
              <el-tag size="small" :type="userStatusType(row.status)">
                {{ userStatusLabel(row.status) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="Resources (Ch / Keys / Routes / API)" min-width="200">
            <template #default="{ row }">
              <span class="resource-counts">
                <span>{{ row.channel_count }}</span>
                <span>{{ row.key_count }}</span>
                <span>{{ row.route_count }}</span>
                <span>{{ row.token_count }}</span>
              </span>
            </template>
          </el-table-column>
          <el-table-column prop="request_count" label="Requests" width="80" align="right" />
          <el-table-column label="Created" width="130">
            <template #default="{ row }">{{ fmtDateTime(row.created_at) }}</template>
          </el-table-column>
          <el-table-column label="Last login" width="130">
            <template #default="{ row }">{{ fmtDateTime(row.last_login_at) }}</template>
          </el-table-column>
          <el-table-column label="Actions" width="290" fixed="right" class-name="actions-col">
            <template #default="{ row }">
              <el-button link :type="row.status === 1 ? 'warning' : 'success'" size="small" :loading="busyId === row.id" @click="toggleStatus(row)">
                {{ row.status === 2 ? 'Approve' : row.status === 1 ? 'Disable' : 'Enable' }}
              </el-button>
              <el-button link type="primary" size="small" :disabled="busyId === row.id" @click="resetPassword(row)">Reset password</el-button>
              <el-button link type="danger" size="small" :disabled="busyId === row.id || row.role === 'admin'" @click="removeUser(row)">Delete</el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </el-card>

  </div>
</template>

<style scoped>
.users-view {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.panel-card {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.panel-card :deep(.el-card__body) {
  padding: 0;
}
:deep(.actions-col .cell) {
  white-space: nowrap;
}
.members-card .table-wrap {
  margin: 0 12px 10px;
  border: 1px solid var(--ll-border);
  border-radius: 10px;
  overflow: hidden;
}
.panel-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 0 12px 12px;
}
.compact-invite-card :deep(.el-card__body) {
  padding: 0;
}
.invite-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  padding: 6px 12px;
  flex-wrap: wrap;
}
.invite-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--ll-ink);
  white-space: nowrap;
}
.invite-value {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
  white-space: nowrap;
  background: rgba(0, 0, 0, .05);
  border-radius: 6px;
  padding: 3px 7px;
}
.invite-value.link {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 11px;
  color: var(--ll-muted);
}
.invite-meta {
  font-size: 10.5px;
  color: var(--ll-muted);
  white-space: nowrap;
}
.invite-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-left: auto;
  flex-shrink: 0;
}
.user-cell {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}
.user-avatar {
  width: 22px;
  height: 22px;
  border-radius: 6px;
  background: var(--ll-primary-soft);
  color: var(--ll-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 10px;
  font-weight: 700;
  flex-shrink: 0;
}
.user-name {
  font-size: 12px;
  font-weight: 600;
  color: var(--ll-ink);
}
.user-email {
  font-weight: 600;
  color: var(--ll-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.resource-counts {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-variant-numeric: tabular-nums;
  color: var(--ll-muted);
  font-size: 11.5px;
}
.resource-counts span {
  background: var(--ll-soft);
  border-radius: 6px;
  padding: 1px 7px;
  min-width: 26px;
  text-align: center;
}
.dim {
  color: var(--ll-subtle);
}
</style>
