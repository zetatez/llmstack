<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { useAuthStore } from '../stores/auth'
import { authErrorMessage } from '../utils/auth-errors'
import { validateLogin } from '../utils/auth-validation'
import { safeRedirect } from '../utils/redirect'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const email = ref('')
const password = ref('')
const loading = ref(false)
const error = ref('')

async function onSubmit() {
  if (loading.value) return
  error.value = validateLogin(email.value, password.value)
  if (error.value) return

  loading.value = true
  try {
    await auth.signIn({ email: email.value.trim(), password: password.value })
    ElMessage.success('Signed in')
    await router.replace(safeRedirect(route.query.redirect))
  } catch (err: unknown) {
    error.value = authErrorMessage(err, 'login')
  } finally {
    loading.value = false
  }
}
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
          <h1>One gateway.<br />Every model.</h1>
          <p>Route, monitor and control your model providers from a single, focused workspace.</p>
        </div>
        <ul class="hero-points">
          <li>Unified OpenAI-compatible endpoint</li>
          <li>Per-user channels, keys and routes</li>
          <li>Live usage, latency and failure insights</li>
        </ul>
        <div class="hero-foot">Secure multi-user gateway console</div>
      </section>

      <section class="auth-panel">
        <div class="mobile-brand">
          <span class="logo-mark">LG</span>
          <span>LLMSTACK</span>
        </div>
        <div class="panel-head">
          <h2 class="title">Welcome back</h2>
          <p class="subtitle">Sign in to continue to your workspace.</p>
        </div>

        <el-alert v-if="error" class="error" type="error" :title="error" :closable="false" show-icon role="alert" />

        <el-form class="auth-form" @submit.prevent="onSubmit">
          <el-form-item>
            <el-input v-model="email" type="text" placeholder="Email or username" size="large" autocomplete="username" aria-label="Email or username" :disabled="loading" />
          </el-form-item>
          <el-form-item>
            <el-input v-model="password" type="password" placeholder="Password" size="large" autocomplete="current-password" aria-label="Password" :disabled="loading" @keyup.enter="onSubmit" />
          </el-form-item>
          <el-button type="primary" class="w-full" size="large" native-type="submit" :loading="loading" :disabled="loading">
            Sign In
          </el-button>
        </el-form>

        <p class="switch">
          New to LLMSTACK?
          <router-link :to="{ name: 'register', query: route.query.redirect ? { redirect: route.query.redirect } : {} }">Create an account</router-link>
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
  min-height: 600px;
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
  margin-top: 60px;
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
  padding: 54px 46px;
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
  margin-bottom: 26px;
}
.mobile-brand .logo-mark {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  font-size: 11px;
}
.panel-head {
  margin-bottom: 24px;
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
  margin-bottom: 14px;
}
.auth-form :deep(.el-input__wrapper) {
  padding: 1px 13px;
}
.w-full {
  width: 100%;
  margin-top: 6px;
  height: 42px;
}
.switch {
  margin: 22px 0 0;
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
    padding: 34px 28px;
  }
  .mobile-brand {
    display: flex;
  }
}
</style>