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

const inviteQuery = route.query.invite
const name = ref('')
const email = ref('')
const inviteCode = ref(typeof inviteQuery === 'string' ? inviteQuery.trim() : '')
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
  if (!inviteCode.value.trim()) {
    error.value = 'An invite code is required to register.'
    return
  }
  if (!isValidEmail(email.value)) {
    error.value = 'Enter a valid email address.'
    return
  }
  error.value = ''
  sending.value = true
  try {
    await auth.requestCode(email.value.trim(), inviteCode.value.trim() || undefined)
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
  if (!inviteCode.value.trim()) {
    error.value = 'An invite code is required to register.'
    return
  }
  error.value = validateRegistration(name.value, email.value, password.value, code.value)
  if (error.value) return

  loading.value = true
  try {
    await auth.signUp({
      name: name.value.trim(),
      email: email.value.trim(),
      password: password.value,
      code: code.value.trim(),
      ...(inviteCode.value.trim() ? { invite_code: inviteCode.value.trim() } : {}),
    })
    ElMessage.success('Account created — awaiting administrator approval')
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
    <div class="auth-shell">
      <section class="auth-hero">
        <div class="hero-glow"></div>
        <div class="hero-brand">
          <span class="logo-mark">LG</span>
          <span class="hero-brand-name">LLMSTACK</span>
        </div>
        <div class="hero-copy">
          <h1>Your models,<br />your keys,<br />your space.</h1>
          <p>Create a private workspace with isolated channels, API keys, routes and request history.</p>
        </div>
        <ul class="hero-points">
          <li>Invite-code email signup</li>
          <li>Admin-approved workspace access</li>
          <li>Isolated data for every member</li>
        </ul>
        <div class="hero-foot">Secure multi-user gateway console</div>
      </section>

      <section class="auth-panel">
        <div class="mobile-brand">
          <span class="logo-mark">LG</span>
          <span>LLMSTACK</span>
        </div>
        <div class="panel-head">
          <h2 class="title">Create your account</h2>
          <p class="subtitle">You need a valid invite code from your administrator. Your account can be used once approved.</p>
        </div>

        <el-alert v-if="error" class="error" type="error" :title="error" :closable="false" show-icon role="alert" />

        <el-form class="auth-form" @submit.prevent="onSubmit">
          <el-form-item>
            <el-input v-model="name" type="text" placeholder="Name" size="large" autocomplete="name" aria-label="Name" :disabled="loading" />
          </el-form-item>
          <el-form-item>
            <el-input v-model="email" type="email" placeholder="Email" size="large" autocomplete="email" aria-label="Email" :disabled="loading" />
          </el-form-item>
          <el-form-item>
            <el-input v-model="inviteCode" type="text" placeholder="Invite code (required)" size="large" autocomplete="off" aria-label="Invite code" :disabled="loading" />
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
      </section>
    </div>
  </div>
</template>

<style scoped>
.auth-wrap {
  position: relative;
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 28px;
  background:
    radial-gradient(700px 420px at 12% 8%, rgba(79, 91, 213, 0.10), transparent 65%),
    radial-gradient(700px 420px at 92% 96%, rgba(56, 189, 248, 0.08), transparent 65%),
    #f4f6fb;
  overflow: hidden;
}
.auth-shell {
  width: 100%;
  max-width: 960px;
  min-height: 640px;
  display: grid;
  grid-template-columns: 1.05fr 0.95fr;
  background: #ffffff;
  border-radius: 24px;
  border: 1px solid rgba(230, 233, 242, 0.9);
  box-shadow: 0 28px 80px rgba(24, 32, 60, 0.14);
  overflow: hidden;
  position: relative;
  z-index: 1;
}
.auth-hero {
  position: relative;
  padding: 44px 42px;
  display: flex;
  flex-direction: column;
  color: #fff;
  background: linear-gradient(160deg, #1c2142 0%, #2a3164 52%, #3d48a8 100%);
  overflow: hidden;
}
.hero-glow {
  position: absolute;
  width: 360px;
  height: 360px;
  right: -120px;
  top: -140px;
  border-radius: 50%;
  background: radial-gradient(circle, rgba(126, 140, 255, 0.55), transparent 68%);
  pointer-events: none;
}
.hero-brand {
  display: flex;
  align-items: center;
  gap: 10px;
  position: relative;
}
.logo-mark {
  width: 36px;
  height: 36px;
  border-radius: 11px;
  background: linear-gradient(135deg, #7c88ff 0%, #4f5bd5 100%);
  box-shadow: 0 5px 16px rgba(0, 0, 0, 0.22), inset 0 1px 0 rgba(255, 255, 255, 0.28);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-weight: 800;
  font-size: 13px;
  color: #fff;
  flex-shrink: 0;
}
.hero-brand-name {
  font-size: 14px;
  font-weight: 750;
  letter-spacing: 0.12em;
}
.hero-copy {
  margin-top: 58px;
  position: relative;
}
.hero-copy h1 {
  margin: 0;
  font-size: 36px;
  line-height: 1.14;
  letter-spacing: -0.025em;
  font-weight: 750;
}
.hero-copy p {
  margin: 16px 0 0;
  max-width: 330px;
  font-size: 13.5px;
  line-height: 1.65;
  color: rgba(235, 239, 255, 0.72);
}
.hero-points {
  list-style: none;
  margin: 34px 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
  position: relative;
}
.hero-points li {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 12.5px;
  color: rgba(240, 243, 255, 0.88);
}
.hero-points li::before {
  content: '';
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #9aa5ff;
  box-shadow: 0 0 0 4px rgba(154, 165, 255, 0.15);
  flex-shrink: 0;
}
.hero-foot {
  margin-top: auto;
  padding-top: 26px;
  font-size: 11px;
  letter-spacing: 0.04em;
  color: rgba(224, 230, 255, 0.48);
  position: relative;
}
.auth-panel {
  padding: 46px 44px;
  display: flex;
  flex-direction: column;
  justify-content: center;
  background: #ffffff;
}
.mobile-brand {
  display: none;
  align-items: center;
  gap: 9px;
  font-weight: 750;
  letter-spacing: 0.09em;
  color: var(--ll-ink);
  margin-bottom: 24px;
}
.mobile-brand .logo-mark {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  font-size: 11px;
}
.panel-head {
  margin-bottom: 22px;
}
.title {
  margin: 0;
  font-size: 24px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--ll-ink);
}
.subtitle {
  margin: 6px 0 0;
  color: var(--ll-muted);
  font-size: 13px;
}
.error {
  margin-bottom: 16px;
}
.auth-form :deep(.el-form-item) {
  margin-bottom: 13px;
}
.auth-form :deep(.el-input__wrapper) {
  padding: 1px 13px;
}
.code-row {
  display: flex;
  gap: 8px;
  width: 100%;
}
.code-row :deep(.el-input) {
  flex: 1;
  min-width: 0;
}
.w-full {
  width: 100%;
  margin-top: 6px;
  height: 42px;
}
.switch {
  margin: 20px 0 0;
  text-align: center;
  color: var(--ll-muted);
  font-size: 12.5px;
}
.switch a {
  color: var(--ll-primary);
  font-weight: 600;
  text-decoration: none;
}
.switch a:hover {
  text-decoration: underline;
}

@media (max-width: 820px) {
  .auth-wrap {
    padding: 16px;
  }
  .auth-shell {
    max-width: 460px;
    min-height: 0;
    grid-template-columns: 1fr;
    border-radius: 20px;
  }
  .auth-hero {
    display: none;
  }
  .auth-panel {
    padding: 32px 26px;
  }
  .mobile-brand {
    display: flex;
  }
}
</style>