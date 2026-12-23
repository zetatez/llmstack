export type AuthMode = 'login' | 'register'

interface HttpError {
  response?: {
    status?: number
    data?: unknown
  }
}

function serverMessage(data: unknown): string {
  if (!data || typeof data !== 'object') return ''
  const body = data as Record<string, unknown>
  for (const key of ['error', 'message']) {
    const value = body[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

/** 将认证接口异常转换为面向用户的友好提示。 */
export function authErrorMessage(err: unknown, mode: AuthMode): string {
  const response = (err as HttpError | null)?.response
  if (!response) return 'Unable to reach the server. Check your network connection and try again.'

  const status = response.status
  if (status === 401) return 'Incorrect email or password. Please try again.'
  if (mode === 'register' && status === 409) return 'This email is already registered. Sign in instead.'
  if (status === 400) return serverMessage(response.data) || 'Please check your email address and password.'
  if (status === 429) return 'Too many attempts. Please wait a moment and try again.'
  if (status !== undefined && status >= 500) return 'The service is temporarily unavailable. Please try again later.'
  return serverMessage(response.data) || 'Request failed. Please try again.'
}
