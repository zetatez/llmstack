export const MIN_PASSWORD_LENGTH = 8

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

export function isValidEmail(email: string): boolean {
  return EMAIL_RE.test(email.trim())
}

export function isValidPassword(password: string): boolean {
  return password.length >= MIN_PASSWORD_LENGTH
}

/** 返回第一条本地校验错误，通过时返回空字符串。 */
export function validateCredentials(email: string, password: string): string {
  if (!isValidEmail(email)) return 'Enter a valid email address.'
  if (!isValidPassword(password)) return `Password must be at least ${MIN_PASSWORD_LENGTH} characters.`
  return ''
}

/** 登录标识不要求邮箱格式（管理员默认标识为 admin）。 */
export function validateLogin(identifier: string, password: string): string {
  if (!identifier.trim()) return 'Enter your email or username.'
  if (!isValidPassword(password)) return `Password must be at least ${MIN_PASSWORD_LENGTH} characters.`
  return ''
}

/** 注册时的验证码校验（6 位数字）。 */
export function validateRegisterCode(code: string): string {
  if (!/^\d{6}$/.test(code.trim())) return 'Enter the 6-digit verification code sent to your email.'
  return ''
}

export function validateRegistration(name: string, email: string, password: string, code: string): string {
  if (!name.trim()) return 'Enter your name.'
  if (name.trim().length > 80) return 'Name must be at most 80 characters.'
  return validateCredentials(email, password) || validateRegisterCode(code)
}
