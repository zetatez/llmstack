import { adminApi } from './client'
import type {
  Channel, ChannelDayStat, ChannelKeyItem, DashboardPayload, GatewayToken, ModelRoute,
  ModelUsage, RequestLog, SettingItem, SettingValue, UsageModelPoint, UsagePoint, UsageSummary,
} from './types'

interface DataEnvelope<T> { data: T }
interface PageEnvelope<T> { data: T[]; total?: number; stats?: { total: number; enabled: number } }

const unwrap = <T>(res: { data: DataEnvelope<T> }): T => res.data.data

export interface PageResult<T> { items: T[]; total: number }
export interface ChannelKeyPageResult extends PageResult<ChannelKeyItem> {
  stats: { total: number; enabled: number }
}
export interface PageParams { page?: number; page_size?: number; q?: string }
export interface ChannelKeyQueryParams extends PageParams { status?: 'all' | 'enabled' | 'disabled' | string }

// KeyEntry 是新增 Key 的提交形态：显式 ak/sk 优先，key 为旧版合并写法（"AK:SK" 或纯 SK）。
export interface KeyEntry {
  name?: string
  source?: string
  remark?: string
  key?: string
  ak?: string
  sk?: string
}

export const channelsApi = {
  listPage: async (params: PageParams = {}): Promise<PageResult<Channel>> => {
    const res = await adminApi.get<PageEnvelope<Channel>>('/channels', {
      params: { page: 1, page_size: 100, ...params },
    })
    const items = res.data.data ?? []
    return { items, total: res.data.total ?? items.length }
  },
  // 需要完整渠道下拉/映射时逐页拉取，避免单次响应过大或只拿到第一页。
  listAll: async (): Promise<Channel[]> => {
    const out: Channel[] = []
    for (let page = 1; page <= 1000; page++) {
      const res = await channelsApi.listPage({ page, page_size: 500 })
      out.push(...res.items)
      if (res.items.length === 0 || out.length >= res.total) break
    }
    return out
  },
  create: (d: Partial<Channel> & { keys?: string[] }) => adminApi.post<DataEnvelope<{ id: number }>>('/channels', d).then(unwrap),
  update: (id: number, d: Partial<Channel>) => adminApi.put<DataEnvelope<Channel>>(`/channels/${id}`, d).then(unwrap),
  remove: (id: number) => adminApi.delete(`/channels/${id}`),
  test: (id: number) => adminApi.post<DataEnvelope<{ ok: boolean; error?: string; latency_ms?: number; status?: number }>>(`/channels/${id}/test`).then(unwrap),
  resetPenalties: () => adminApi.post<DataEnvelope<string>>('/penalties/reset', {}).then(unwrap),
  testKey: (keyId: number) =>
    adminApi.post<DataEnvelope<{ ok: boolean; status?: number; error?: string; latency_ms?: number }>>(`/channels/keys/${keyId}/test`, {}).then(unwrap),
  keySecret: (keyId: number) =>
    adminApi.get<DataEnvelope<{ key: string; ak: string; sk: string }>>(`/channels/keys/${keyId}/secret`).then(unwrap),

  keysPage: async (id: number, params: ChannelKeyQueryParams = {}): Promise<ChannelKeyPageResult> => {
    const res = await adminApi.get<PageEnvelope<ChannelKeyItem>>(`/channels/${id}/keys`, {
      params: { page: 1, page_size: 50, ...params },
    })
    const items = res.data.data ?? []
    const stats = res.data.stats ?? {
      total: items.length,
      enabled: items.filter((k) => k.enabled === 1).length,
    }
    return { items, total: res.data.total ?? items.length, stats }
  },
  addKeys: (id: number, keys: KeyEntry[]) =>
    adminApi.post<DataEnvelope<{ added: number }>>(`/channels/${id}/keys`, { keys }).then(unwrap),
  updateKey: (keyId: number, d: { name?: string; source?: string; remark?: string; key?: string; ak?: string; sk?: string; enabled?: number; weight?: number }) =>
    adminApi.put<DataEnvelope<ChannelKeyItem>>(`/channels/keys/${keyId}`, d).then(unwrap),
  removeKey: (keyId: number) => adminApi.delete(`/channels/keys/${keyId}`),
}

export const modelRoutesApi = {
  list: () => adminApi.get<DataEnvelope<ModelRoute[]>>('/model-routes').then(unwrap),
  create: (d: Partial<ModelRoute>) => adminApi.post<DataEnvelope<{ id: number }>>('/model-routes', d).then(unwrap),
  update: (id: number, d: Partial<ModelRoute>) => adminApi.put<DataEnvelope<ModelRoute>>(`/model-routes/${id}`, d).then(unwrap),
  remove: (id: number) => adminApi.delete(`/model-routes/${id}`),
}

export const tokensApi = {
  list: () => adminApi.get<DataEnvelope<GatewayToken[]>>('/tokens').then(unwrap),
  create: (d: { name?: string; expires_in_days?: number }) =>
    adminApi.post<DataEnvelope<GatewayToken>>('/tokens', d).then(unwrap),
  reveal: (id: number) => adminApi.get<DataEnvelope<GatewayToken>>(`/tokens/${id}/secret`).then(unwrap),
  update: (id: number, d: { name?: string; enabled?: number; expires_in_days?: number }) =>
    adminApi.put<DataEnvelope<GatewayToken>>(`/tokens/${id}`, d).then(unwrap),
  rotate: (id: number) => adminApi.post<DataEnvelope<GatewayToken>>(`/tokens/${id}/rotate`, {}).then(unwrap),
  remove: (id: number) => adminApi.delete(`/tokens/${id}`),
}

export const logsApi = {
  list: (params: Record<string, string | number>) =>
    adminApi.get<DataEnvelope<RequestLog[]>>('/logs', { params }).then(unwrap),
  count: (params: Record<string, string | number>) =>
    adminApi.get<DataEnvelope<number>>('/logs/count', { params }).then(unwrap),
  dashboard: (days = 7) =>
    adminApi.get<DataEnvelope<DashboardPayload>>('/logs/usage/dashboard', { params: { days } }).then(unwrap),
}

export const gatewayApi = {
  endpoints: () => adminApi.get<DataEnvelope<string[]>>('/gateway-endpoints').then(unwrap),
}

export const settingsApi = {
  get: () => adminApi.get<DataEnvelope<SettingItem[]>>('/settings').then(unwrap),
  update: (items: SettingValue[]) => adminApi.put<DataEnvelope<string>>('/settings', { data: items }).then(unwrap),
}

export interface SyncResult { at: number; created: number; skipped: number; removed: number; errored: number; cost_ms: number }

export const syncApi = {
  now: () => adminApi.post<DataEnvelope<SyncResult>>('/model-sync').then(unwrap),
}

export type { Channel, ChannelDayStat, ChannelKeyItem, DashboardPayload, GatewayToken, ModelRoute, ModelUsage, RequestLog, SettingItem, SettingValue, UsageModelPoint, UsagePoint, UsageSummary }
export interface AdminUser {
  id: number
  email: string
  name: string
  status: number
  role: string
  created_at: number
  last_login_at: number
  channel_count: number
  key_count: number
  route_count: number
  token_count: number
  request_count: number
}

export const usersApi = {
  list: () => adminApi.get<DataEnvelope<AdminUser[]>>('/users').then(unwrap),
  setStatus: (id: number, status: number) =>
    adminApi.put<DataEnvelope<AdminUser>>(`/users/${id}`, { status }).then(unwrap),
  resetPassword: (id: number, password: string) =>
    adminApi.put<DataEnvelope<string>>(`/users/${id}/password`, { password }).then(unwrap),
  remove: (id: number) => adminApi.delete<DataEnvelope<string>>(`/users/${id}`).then(unwrap),
}

export interface AdminInvite {
  id: number
  note: string
  max_uses: number
  used_count: number
  expires_at: number
  revoked: number
  created_at: number
  last_used_at: number
}

export interface CreateInvitePayload {
  note?: string
  max_uses?: number
  expires_in_hours?: number
}

export const invitesApi = {
  list: () => adminApi.get<DataEnvelope<AdminInvite[]>>('/invites').then(unwrap),
  create: async (payload: CreateInvitePayload): Promise<{ invite: AdminInvite; code: string }> => {
    const res = await adminApi.post<{ data: AdminInvite; code: string }>('/invites', payload)
    return { invite: res.data.data, code: res.data.code }
  },
  revoke: (id: number) => adminApi.delete<DataEnvelope<string>>(`/invites/${id}`).then(unwrap),
}
