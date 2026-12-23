import { describe, expect, it } from 'vitest'
import { authErrorMessage } from './auth-errors'

describe('authErrorMessage', () => {
  it('maps 401 to credential error', () => {
    expect(authErrorMessage({ response: { status: 401 } }, 'login')).toMatch(/Incorrect email or password/i)
  })

  it('maps 409 to existing email on register', () => {
    expect(authErrorMessage({ response: { status: 409 } }, 'register')).toMatch(/already registered/i)
  })

  it('distinguishes network and service errors', () => {
    expect(authErrorMessage(new Error('network'), 'login')).toMatch(/network/i)
    expect(authErrorMessage({ response: { status: 500 } }, 'login')).toMatch(/unavailable/i)
  })
})
