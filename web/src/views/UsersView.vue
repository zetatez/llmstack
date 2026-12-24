<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { invitesApi, usersApi, type AdminInvite, type AdminUser } from '../api'
import { fmtDateTime } from '../utils/format'
import { Plus, Refresh, CopyDocument } from '@element-plus/icons-vue'

const list = ref<AdminUser[]>([])
const loading = ref(false)
const busyId = ref<number | null>(null)

const invites = ref<AdminInvite[]>([])
const invitesLoading = ref(false)
const creatingInvite = ref(false)
const inviteBusyId = ref<number | null>(null)
const createdInvite = ref<{ code: string; link: string } | null>(null)
const inviteForm = reactive({ note: '', max_uses: 1, expires_days: 7 })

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
    invites.value = await invitesApi.list()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to load invites')
  } finally {
    invitesLoading.value = false
  }
}

function inviteStatus(v: AdminInvite): 'revoked' | 'exhausted' | 'expired' | 'active' {
  if (v.revoked) return 'revoked'
  if (v.used_count >= v.max_uses) return 'exhausted'
  if (v.expires_at > 0 && v.expires_at <= Math.floor(Date.now() / 1000)) return 'expired'
  return 'active'
}

function inviteStatusLabel(v: AdminInvite): string {
  switch (inviteStatus(v)) {
    case 'revoked': return 'Revoked'
    case 'exhausted': return 'Used up'
    case 'expired': return 'Expired'
    default: return 'Active'
  }
}

function inviteStatusType(v: AdminInvite): 'success' | 'info' | 'warning' | 'danger' {
  switch (inviteStatus(v)) {
    case 'revoked': return 'danger'
    case 'exhausted': return 'info'
    case 'expired': return 'warning'
    default: return 'success'
  }
}

async function createInvite() {
  if (creatingInvite.value) return
  const maxUses = Number(inviteForm.max_uses)
  if (!Number.isInteger(maxUses) || maxUses < 1 || maxUses > 1000) {
    ElMessage.error('Max uses must be an integer between 1 and 1000')
    return
  }
  const days = Number(inviteForm.expires_days)
  if (!Number.isFinite(days) || days < 0 || days > 3650) {
    ElMessage.error('Expiry must be between 0 and 3650 days (0 = never)')
    return
  }
  creatingInvite.value = true
  try {
    const res = await invitesApi.create({
      note: inviteForm.note.trim(),
      max_uses: maxUses,
      expires_in_hours: Math.round(days * 24),
    })
    createdInvite.value = {
      code: res.code,
      link: `${window.location.origin}/register?invite=${encodeURIComponent(res.code)}`,
    }
    inviteForm.note = ''
    ElMessage.success('Invite code created')
    await loadInvites()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to create invite')
  } finally {
    creatingInvite.value = false
  }
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success(`${label} copied`)
  } catch {
    ElMessage.error('Copy failed; please select and copy manually')
  }
}

async function revokeInvite(v: AdminInvite) {
  try {
    await ElMessageBox.confirm('Revoke this invite code? It can no longer be used to register.', 'Revoke invite', { type: 'warning' })
  } catch { return }
  inviteBusyId.value = v.id
  try {
    await invitesApi.revoke(v.id)
    ElMessage.success('Invite revoked')
    await loadInvites()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to revoke invite')
  } finally {
    inviteBusyId.value = null
  }
}

async function toggleStatus(u: AdminUser) {
  const next = u.status === 1 ? 0 : 1
  if (next === 0) {
    try {
      await ElMessageBox.confirm(`Disable "${u.email}"? Existing sessions and API calls will stop immediately.`, 'Disable user', { type: 'warning' })
    } catch { return }
  }
  busyId.value = u.id
  try {
    await usersApi.setStatus(u.id, next)
    ElMessage.success(next === 1 ? 'User enabled' : 'User disabled')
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
          <el-table-column prop="id" label="ID" width="56" />
          <el-table-column label="Email" min-width="200" show-overflow-tooltip>
            <template #default="{ row }">
              <div class="user-cell">
                <span class="user-avatar">{{ (row.email || 'U').charAt(0).toUpperCase() }}</span>
                <span class="user-email">{{ row.email }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="Role" width="86">
            <template #default="{ row }">
              <el-tag size="small" :type="row.role === 'admin' ? 'warning' : 'info'" effect="plain">{{ row.role }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="Status" width="90">
            <template #default="{ row }">
              <el-tag size="small" :type="row.status === 1 ? 'success' : 'danger'">
                {{ row.status === 1 ? 'Enabled' : 'Disabled' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="Resources (Ch / Keys / Routes / API)" min-width="220">
            <template #default="{ row }">
              <span class="resource-counts">
                <span>{{ row.channel_count }}</span>
                <span>{{ row.key_count }}</span>
                <span>{{ row.route_count }}</span>
                <span>{{ row.token_count }}</span>
              </span>
            </template>
          </el-table-column>
          <el-table-column prop="request_count" label="Requests" width="86" align="right" />
          <el-table-column label="Created" width="130">
            <template #default="{ row }">{{ fmtDateTime(row.created_at) }}</template>
          </el-table-column>
          <el-table-column label="Last login" width="130">
            <template #default="{ row }">{{ fmtDateTime(row.last_login_at) }}</template>
          </el-table-column>
          <el-table-column label="Actions" width="224" fixed="right">
            <template #default="{ row }">
              <el-button link :type="row.status === 1 ? 'warning' : 'success'" size="small" :loading="busyId === row.id" @click="toggleStatus(row)">
                {{ row.status === 1 ? 'Disable' : 'Enable' }}
              </el-button>
              <el-button link type="primary" size="small" :disabled="busyId === row.id" @click="resetPassword(row)">Reset password</el-button>
              <el-button link type="danger" size="small" :disabled="busyId === row.id || row.role === 'admin'" @click="removeUser(row)">Delete</el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </el-card>

    <el-card shadow="never" class="panel-card invites-card">
      <div class="panel-head">
        <div class="panel-title-wrap">
          <span class="section-title">Invite codes</span>
          <span class="section-sub">Only people with a valid invite code can sign up while invite-only registration is enabled.</span>
        </div>
        <el-tag size="small" effect="plain" round>{{ invites.length }} code(s)</el-tag>
      </div>

      <div class="panel-body">
        <div class="soft-panel invite-panel">
          <el-form class="invite-form" inline @submit.prevent="createInvite">
            <el-form-item label="Note">
              <el-input v-model="inviteForm.note" placeholder="Who is this for?" maxlength="200" clearable style="width: 190px" />
            </el-form-item>
            <el-form-item label="Max uses">
              <el-input-number v-model="inviteForm.max_uses" :min="1" :max="1000" :step="1" style="width: 110px" />
            </el-form-item>
            <el-form-item label="Expires (days, 0 = never)">
              <el-input-number v-model="inviteForm.expires_days" :min="0" :max="3650" :step="1" style="width: 110px" />
            </el-form-item>
            <el-form-item class="invite-submit">
              <el-button type="primary" :loading="creatingInvite" native-type="submit">
                <el-icon :size="14"><Plus /></el-icon>
                <span>Create invite</span>
              </el-button>
            </el-form-item>
          </el-form>

          <el-alert v-if="createdInvite" class="created" type="success" :closable="false" show-icon>
            <template #title>New invite code (shown once; copy it now)</template>
            <div class="created-row">
              <code class="code">{{ createdInvite.code }}</code>
              <el-button size="small" @click="copyText(createdInvite.code, 'Invite code')">
                <el-icon :size="13"><CopyDocument /></el-icon>&nbsp;Copy code
              </el-button>
            </div>
            <div class="created-row">
              <code class="link">{{ createdInvite.link }}</code>
              <el-button size="small" @click="copyText(createdInvite.link, 'Invite link')">
                <el-icon :size="13"><CopyDocument /></el-icon>&nbsp;Copy link
              </el-button>
            </div>
          </el-alert>
        </div>

        <div class="invite-table-wrap">
          <el-table
            v-loading="invitesLoading"
            :data="invites"
            size="small"
            row-key="id"
            max-height="360"
            class="dense-table"
            empty-text="No invite codes yet"
          >
            <el-table-column prop="id" label="ID" width="56" />
            <el-table-column prop="note" label="Note" min-width="160" show-overflow-tooltip>
              <template #default="{ row }">
                <span :class="{ dim: !row.note }">{{ row.note || '—' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="Status" width="96">
              <template #default="{ row }">
                <el-tag size="small" :type="inviteStatusType(row)">{{ inviteStatusLabel(row) }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="Uses" width="82">
              <template #default="{ row }">{{ row.used_count }} / {{ row.max_uses }}</template>
            </el-table-column>
            <el-table-column label="Expires" width="136">
              <template #default="{ row }">{{ row.expires_at ? fmtDateTime(row.expires_at) : 'Never' }}</template>
            </el-table-column>
            <el-table-column label="Created" width="136">
              <template #default="{ row }">{{ fmtDateTime(row.created_at) }}</template>
            </el-table-column>
            <el-table-column label="Last used" width="136">
              <template #default="{ row }">
                <span :class="{ dim: !row.last_used_at }">{{ fmtDateTime(row.last_used_at, 'Never') }}</span>
              </template>
            </el-table-column>
            <el-table-column label="Actions" width="88" fixed="right">
              <template #default="{ row }">
                <el-button
                  link
                  type="danger"
                  size="small"
                  :disabled="row.revoked === 1"
                  :loading="inviteBusyId === row.id"
                  @click="revokeInvite(row)"
                >Revoke</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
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
.members-card .table-wrap,
.invite-table-wrap {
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
.invite-panel {
  padding: 8px 10px 10px;
}
.invite-form {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 10px;
  margin-bottom: 0;
}
.invite-form :deep(.el-form-item) {
  margin-bottom: 4px;
  margin-right: 0;
}
.invite-form :deep(.el-form-item__label) {
  font-size: 11px;
  color: var(--ll-muted);
}
.invite-submit {
  margin-left: auto;
}
.created {
  margin-top: 6px;
}
.created-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 6px;
  flex-wrap: wrap;
}
.created-row .code,
.created-row .link {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  word-break: break-all;
  background: rgba(0, 0, 0, .05);
  border-radius: 6px;
  padding: 3px 7px;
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
@media (max-width: 900px) {
  .invite-submit {
    margin-left: 0;
  }
}
</style>
