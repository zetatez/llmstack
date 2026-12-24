import { authApi } from './client'

export interface AuthUser {
  id: number
  email: string
  name?: string
  role?: 'admin' | 'user' | string
  status?: number
}

export interface AuthCredentials {
  email: string
  password: string
}

export interface RegisterCredentials extends AuthCredentials {
  name: string
  code: string
  invite_code?: string
}

interface AuthResponse {
  user: AuthUser
}

export async function sendRegisterCode(email: string, inviteCode?: string): Promise<void> {
  await authApi.post('/send-code', inviteCode ? { email, invite_code: inviteCode } : { email })
}

export async function register(credentials: RegisterCredentials): Promise<AuthUser> {
  const res = await authApi.post<AuthResponse>('/register', credentials)
  return res.data.user
}

export async function login(credentials: AuthCredentials): Promise<AuthUser> {
  const res = await authApi.post<AuthResponse>('/login', credentials)
  return res.data.user
}

export async function logout(): Promise<void> {
  await authApi.post('/logout')
}

/** 恢复当前会话；未登录（401）返回 null，网络/服务异常向上抛出。 */
export async function fetchMe(): Promise<AuthUser | null> {
  try {
    const res = await authApi.get<AuthResponse>('/me')
    return res.data.user
  } catch (err: unknown) {
    const status = (err as { response?: { status?: number } })?.response?.status
    if (status === 401) return null
    throw err
  }
}
