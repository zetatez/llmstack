const FALLBACK = '/dashboard'

/** 仅接受站内绝对路径，防止开放重定向与未登录页循环跳转。 */
export function safeRedirect(value: unknown, fallback = FALLBACK): string {
  if (typeof value !== 'string' || !value.startsWith('/')) return fallback
  if (value.startsWith('//') || value.startsWith('/\\')) return fallback
  const path = value.split(/[?#]/, 1)[0]
  if (path === '/login' || path === '/register') return fallback
  return value
}
