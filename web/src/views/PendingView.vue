<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { useAuthStore } from '../stores/auth'

const router = useRouter()
const auth = useAuthStore()
const checking = ref(false)

async function checkStatus() {
  if (checking.value) return
  checking.value = true
  try {
    const next = await auth.refresh()
    if (!next) {
      await router.replace({ name: 'login' })
      return
    }
    if (auth.isApproved) {
      ElMessage.success('Your account has been approved')
      await router.replace({ name: 'dashboard' })
      return
    }
    ElMessage.info('Still waiting for administrator approval')
  } catch {
    ElMessage.error('Unable to check approval status. Please try again.')
  } finally {
    checking.value = false
  }
}

async function logout() {
  await auth.signOut()
  await router.replace({ name: 'login' })
}
</script>

<template>
  <div class="pending-wrap">
    <div class="pending-card">
      <div class="brand">
        <span class="logo-mark">LG</span>
        <span class="brand-name">LLMSTACK</span>
      </div>
      <div class="badge">Pending approval</div>
      <h1>Your account is waiting for approval</h1>
      <p>
        <strong>{{ auth.user?.email }}</strong> has been registered successfully. An administrator needs to
        approve your account before you can access the gateway console.
      </p>
      <div class="actions">
        <el-button type="primary" :loading="checking" @click="checkStatus">Check approval status</el-button>
        <el-button text :loading="auth.loading" @click="logout">Sign out</el-button>
      </div>
      <p class="hint">Once approved, sign in again or click the button above to continue.</p>
    </div>
  </div>
</template>

<style scoped>
.pending-wrap {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 28px;
  background:
    radial-gradient(700px 420px at 12% 8%, rgba(79, 91, 213, 0.10), transparent 65%),
    radial-gradient(700px 420px at 92% 96%, rgba(56, 189, 248, 0.08), transparent 65%),
    #f4f6fb;
}
.pending-card {
  width: 100%;
  max-width: 460px;
  padding: 36px 34px 30px;
  background: #ffffff;
  border-radius: 22px;
  border: 1px solid rgba(230, 233, 242, 0.9);
  box-shadow: 0 24px 70px rgba(24, 32, 60, 0.14);
  text-align: center;
}
.brand {
  display: inline-flex;
  align-items: center;
  gap: 9px;
  margin-bottom: 22px;
}
.logo-mark {
  width: 32px;
  height: 32px;
  border-radius: 10px;
  background: linear-gradient(135deg, #5b67e0 0%, #3f4bc2 100%);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-weight: 800;
  font-size: 12px;
  color: #fff;
}
.brand-name {
  font-size: 13px;
  font-weight: 750;
  letter-spacing: 0.1em;
  color: var(--ll-ink);
}
.badge {
  display: inline-block;
  padding: 4px 11px;
  border-radius: 999px;
  background: #fdf3e2;
  color: #b25a12;
  font-size: 11px;
  font-weight: 650;
  letter-spacing: 0.02em;
}
h1 {
  margin: 14px 0 0;
  font-size: 21px;
  line-height: 1.3;
  letter-spacing: -0.015em;
  color: var(--ll-ink);
}
p {
  margin: 12px 0 0;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--ll-muted);
}
p strong {
  color: var(--ll-ink);
  font-weight: 600;
  word-break: break-all;
}
.actions {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 24px;
}
.actions :deep(.el-button) {
  width: 100%;
  margin-left: 0;
}
.hint {
  margin-top: 18px;
  font-size: 11px;
  color: var(--ll-subtle);
}
</style>
