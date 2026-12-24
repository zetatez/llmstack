import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { fetchMe, login, logout, register, sendRegisterCode, type AuthCredentials, type AuthUser, type RegisterCredentials } from '../api/auth'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<AuthUser | null>(null)
  const initialized = ref(false)
  const restoring = ref(false)
  const signingOut = ref(false)
  let restorePromise: Promise<void> | null = null

  const isAuthenticated = computed(() => user.value !== null)
  const isAdmin = computed(() => user.value?.role === 'admin')
  const loading = computed(() => restoring.value || signingOut.value)

  async function restore(): Promise<void> {
    if (initialized.value) return
    if (restorePromise) return restorePromise
    restoring.value = true
    restorePromise = (async () => {
      try {
        user.value = await fetchMe()
      } catch {
        user.value = null
      } finally {
        initialized.value = true
        restoring.value = false
        restorePromise = null
      }
    })()
    return restorePromise
  }

  async function signIn(credentials: AuthCredentials): Promise<AuthUser> {
    const next = await login(credentials)
    user.value = next
    initialized.value = true
    return next
  }

  async function signUp(credentials: RegisterCredentials): Promise<AuthUser> {
    const next = await register(credentials)
    user.value = next
    initialized.value = true
    return next
  }

  async function requestCode(email: string, inviteCode?: string): Promise<void> {
    if (inviteCode) await sendRegisterCode(email, inviteCode)
    else await sendRegisterCode(email)
  }

  async function signOut(): Promise<void> {
    if (signingOut.value) return
    signingOut.value = true
    try {
      await logout()
    } catch {
      // 即使网络失败也清除本地状态，避免停留在已登录界面。
    } finally {
      signingOut.value = false
      reset()
    }
  }

  function reset(): void {
    user.value = null
    initialized.value = true
    restoring.value = false
    restorePromise = null
  }

  return { user, initialized, restoring, signingOut, loading, isAuthenticated, isAdmin, restore, signIn, signUp, requestCode, signOut, reset }
})
