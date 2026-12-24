import { describe, expect, it } from 'vitest'
import { validateCredentials, validateLogin, validateRegistration } from './auth-validation'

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

describe('validateLogin', () => {
  it('accepts the default admin identifier', () => {
    expect(validateLogin('admin', 'AAaa00__')).toBe('')
  })

  it('accepts email identifiers and rejects empty/short input', () => {
    expect(validateLogin('user@example.com', 'password123')).toBe('')
    expect(validateLogin('   ', 'password123')).toMatch(/email or username/i)
    expect(validateLogin('admin', '1234567')).toMatch(/8/)
  })
})

describe('validateRegistration', () => {
  it('requires a name along with email, password and code', () => {
    expect(validateRegistration('', 'user@example.com', 'password123', '123456')).toMatch(/name/i)
    expect(validateRegistration('Alice', 'user@example.com', '1234567', '123456')).toMatch(/8/)
    expect(validateRegistration('Alice', 'user@example.com', 'password123', '123456')).toBe('')
  })
})
