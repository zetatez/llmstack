<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { useAuthStore } from '../stores/auth'
import { authErrorMessage } from '../utils/auth-errors'
import { isValidEmail, validateRegistration } from '../utils/auth-validation'
import { safeRedirect } from '../utils/redirect'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const email = ref('')
const code = ref('')
const password = ref('')
const loading = ref(false)
const sending = ref(false)
const countdown = ref(0)
const error = ref('')
let timer: number | undefined

function startCountdown(seconds = 60) {
  countdown.value = seconds
  window.clearInterval(timer)
  timer = window.setInterval(() => {
    countdown.value -= 1
    if (countdown.value <= 0) {
      window.clearInterval(timer)
      countdown.value = 0
    }
  }, 1000)
}

async function onSendCode() {
  if (sending.value || countdown.value > 0) return
  if (!isValidEmail(email.value)) {
    error.value = 'Enter a valid email address.'
    return
  }
  error.value = ''
  sending.value = true
  try {
    await auth.requestCode(email.value.trim())
    ElMessage.success('Verification code sent')
    startCountdown()
  } catch (err: unknown) {
    error.value = authErrorMessage(err, 'register')
  } finally {
    sending.value = false
  }
}

async function onSubmit() {
  if (loading.value) return
  error.value = validateRegistration(email.value, password.value, code.value)
  if (error.value) return

  loading.value = true
  try {
    await auth.signUp({ email: email.value.trim(), password: password.value, code: code.value.trim() })
    ElMessage.success('Account created')
    await router.replace(safeRedirect(route.query.redirect))
  } catch (err: unknown) {
    error.value = authErrorMessage(err, 'register')
  } finally {
    loading.value = false
  }
}

onBeforeUnmount(() => window.clearInterval(timer))
</script>

<template>
  <div class="auth-wrap">
    <div class="blob blob-1"></div>
    <div class="blob blob-2"></div>
    <el-card class="auth-card">
      <div class="brand">
        <span class="logo-mark">LG</span>
        <div class="brand-text">
          <h2 class="title">LLMGATE</h2>
          <p class="subtitle">Create your account</p>
        </div>
      </div>

      <el-alert v-if="error" class="error" type="error" :title="error" :closable="false" show-icon role="alert" />

      <el-form @submit.prevent="onSubmit">
        <el-form-item>
          <el-input v-model="email" type="email" placeholder="Email" size="large" autocomplete="email" aria-label="Email" :disabled="loading" />
        </el-form-item>
        <el-form-item>
          <div class="code-row">
            <el-input v-model="code" type="text" inputmode="numeric" maxlength="6" placeholder="6-digit verification code" size="large" autocomplete="one-time-code" aria-label="Verification code" :disabled="loading" />
            <el-button size="large" :loading="sending" :disabled="loading || sending || countdown > 0" @click="onSendCode">
              {{ countdown > 0 ? `Resend (${countdown}s)` : 'Send code' }}
            </el-button>
          </div>
        </el-form-item>
        <el-form-item>
          <el-input v-model="password" type="password" placeholder="Password (at least 8 characters)" size="large" autocomplete="new-password" aria-label="Password" :disabled="loading" @keyup.enter="onSubmit" />
        </el-form-item>
        <el-button type="primary" class="w-full" size="large" native-type="submit" :loading="loading" :disabled="loading">
          Create Account
        </el-button>
      </el-form>

      <p class="switch">
        Already have an account?
        <router-link :to="{ name: 'login', query: route.query.redirect ? { redirect: route.query.redirect } : {} }">Sign in</router-link>
      </p>
    </el-card>
  </div>
</template>

<style scoped>
.auth-wrap {
  position: relative;
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: radial-gradient(900px 480px at 50% -10%, rgba(150,157,168,.18), transparent 60%), var(--ll-bg);
  overflow: hidden;
}
.blob { position: absolute; border-radius: 50%; filter: blur(90px); opacity: 0.22; pointer-events: none; }
.blob-1 { width: 420px; height: 420px; background: #b6bcc6; top: -120px; right: -80px; }
.blob-2 { width: 360px; height: 360px; background: #8f97a3; bottom: -120px; left: -60px; }
.auth-card {
  width: 100%;
  max-width: 400px;
  border-radius: 16px;
  box-shadow: 0 12px 40px rgba(0, 0, 0, 0.12);
  position: relative;
  z-index: 1;
}
.brand { display: flex; align-items: center; gap: 12px; justify-content: center; margin-bottom: 20px; }
.logo-mark {
  width: 44px;
  height: 44px;
  border-radius: 12px;
  background: linear-gradient(135deg, #e2e5ea, #b6bcc6);
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, .45), 0 0 0 1px rgba(0, 0, 0, .22);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-weight: 800;
  font-size: 16px;
  color: #1f2430;
  flex-shrink: 0;
}
.brand-text { text-align: left; }
.title { margin: 0; font-size: 17px; }
.subtitle { margin: 2px 0 0; color: var(--ll-muted); font-size: 12px; }
.error { margin-bottom: 12px; }
.code-row { display: flex; gap: 8px; width: 100%; }
.code-row :deep(.el-input) { flex: 1; min-width: 0; }
.w-full { width: 100%; }
.switch { margin: 14px 0 0; text-align: center; color: var(--ll-muted); font-size: 12px; }
.switch a { color: var(--el-color-primary); text-decoration: none; }
.switch a:hover { text-decoration: underline; }
@media (max-width: 480px) { .auth-wrap { padding: 12px; } }
</style>
