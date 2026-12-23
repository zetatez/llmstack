import { describe, expect, it } from 'vitest'
import { validateCredentials } from './auth-validation'

describe('validateCredentials', () => {
  it('accepts valid email and 8+ char password', () => {
    expect(validateCredentials('user@example.com', '12345678')).toBe('')
  })

  it('rejects invalid email', () => {
    expect(validateCredentials('not-an-email', '12345678')).toMatch(/email/i)
  })

  it('rejects short password', () => {
    expect(validateCredentials('user@example.com', '1234567')).toMatch(/8/)
  })
})
