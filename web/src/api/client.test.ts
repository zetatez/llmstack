import { describe, expect, it } from 'vitest'
import { adminApi, authApi } from './client'

describe('API clients', () => {
  it('sends session credentials on both business and auth requests', () => {
    expect(adminApi.defaults.withCredentials).toBe(true)
    expect(authApi.defaults.withCredentials).toBe(true)
    expect(adminApi.defaults.baseURL).toBe('/api/admin')
    expect(authApi.defaults.baseURL).toBe('/api/auth')
  })
})
