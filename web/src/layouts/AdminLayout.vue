<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import {
  Connection,
  Document,
  Key,
  Odometer,
  Setting,
  Share,
  SwitchButton,
  User,
} from '@element-plus/icons-vue'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const workspaceMenus = [
  { path: '/dashboard', label: 'Overview', icon: Odometer },
  { path: '/channels', label: 'Channels', icon: Connection },
  { path: '/model-routes', label: 'Routes', icon: Share },
  { path: '/tokens', label: 'API Key', icon: Key },
  { path: '/logs', label: 'Logs', icon: Document },
]

const adminMenus = computed(() =>
  auth.isAdmin
    ? [
        { path: '/users', label: 'Users', icon: User },
        { path: '/settings', label: 'Settings', icon: Setting },
      ]
    : [],
)

const active = computed(() => route.path)
const email = computed(() => auth.user?.email || '')
const displayName = computed(() => auth.user?.name?.trim() || email.value)
const initial = computed(() => (displayName.value.trim().charAt(0) || 'U').toUpperCase())
const roleLabel = computed(() => (auth.isAdmin ? 'Administrator' : 'Member'))

async function logout() {
  await auth.signOut()
  await router.replace({ name: 'login' })
}
</script>

<template>
  <div class="layout">
    <aside class="sidebar">
      <div class="brand">
        <span class="logo-mark">LG</span>
        <div class="brand-text">
          <span class="logo-text">LLMSTACK</span>
          <span class="logo-sub">Gateway console</span>
        </div>
      </div>

      <nav class="sidebar-nav" aria-label="Primary navigation">
        <div class="nav-label">Workspace</div>
        <router-link
          v-for="m in workspaceMenus"
          :key="m.path"
          :to="m.path"
          class="nav-item"
          :class="{ active: active === m.path }"
        >
          <el-icon :size="17"><component :is="m.icon" /></el-icon>
          <span>{{ m.label }}</span>
        </router-link>

        <template v-if="adminMenus.length">
          <div class="nav-label admin-label">Administration</div>
          <router-link
            v-for="m in adminMenus"
            :key="m.path"
            :to="m.path"
            class="nav-item"
            :class="{ active: active === m.path }"
          >
            <el-icon :size="17"><component :is="m.icon" /></el-icon>
            <span>{{ m.label }}</span>
          </router-link>
        </template>
      </nav>
    </aside>

    <main class="main" :class="{ 'main-flush': route.name === 'channels' }">
      <header class="topbar">
        <div class="topbar-user">
          <span class="avatar">{{ initial }}</span>
          <span class="who" :title="email">{{ displayName }}</span>
          <span class="user-role">{{ roleLabel }}</span>
        </div>
        <el-button class="logout-btn" text size="small" :loading="auth.loading" @click="logout">
          <el-icon><SwitchButton /></el-icon>&nbsp;Logout
        </el-button>
      </header>
      <div class="page">
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </div>
    </main>
  </div>
</template>

<style scoped>
.layout {
  min-height: 100vh;
  display: flex;
  background: var(--ll-bg);
}

/* ---------- Sidebar ---------- */
.sidebar {
  width: 208px;
  flex: 0 0 208px;
  height: 100vh;
  position: sticky;
  top: 0;
  z-index: 30;
  display: flex;
  flex-direction: column;
  padding: 16px 11px 12px;
  background: #ffffff;
  border-right: 1px solid var(--ll-border);
}
.brand {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 2px 7px 18px;
}
.logo-mark {
  width: 32px;
  height: 32px;
  border-radius: 10px;
  background: linear-gradient(135deg, #5b67e0 0%, #3f4bc2 100%);
  box-shadow: 0 4px 12px rgba(79, 91, 213, 0.28), inset 0 1px 0 rgba(255, 255, 255, 0.22);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-weight: 800;
  font-size: 12px;
  letter-spacing: 0.02em;
  color: #fff;
  flex-shrink: 0;
}
.brand-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.logo-text {
  font-size: 13.5px;
  font-weight: 750;
  letter-spacing: 0.08em;
  color: var(--ll-ink);
  line-height: 1.2;
}
.logo-sub {
  font-size: 10px;
  color: var(--ll-subtle);
  letter-spacing: 0.03em;
  margin-top: 2px;
}

.sidebar-nav {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 0 2px;
}
.nav-label {
  padding: 9px 9px 6px;
  font-size: 9.5px;
  font-weight: 650;
  letter-spacing: 0.11em;
  text-transform: uppercase;
  color: var(--ll-subtle);
}
.admin-label {
  margin-top: 12px;
}
.nav-item {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 8px 9px;
  margin-bottom: 2px;
  border-radius: 9px;
  color: var(--ll-muted);
  font-size: 12.5px;
  font-weight: 550;
  text-decoration: none;
  white-space: nowrap;
  transition: background-color 0.16s ease, color 0.16s ease;
}
.nav-item:hover {
  background: var(--ll-soft);
  color: var(--ll-ink);
}
.nav-item.active {
  background: var(--ll-primary-soft);
  color: var(--ll-primary);
  font-weight: 650;
}
.nav-item.active .el-icon {
  color: var(--ll-primary);
}

/* ---------- Topbar ---------- */
.topbar {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  height: 28px;
  margin-bottom: 8px;
}
.topbar-user {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.avatar {
  width: 24px;
  height: 24px;
  border-radius: 7px;
  background: var(--ll-primary-soft);
  color: var(--ll-primary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-weight: 700;
  font-size: 10.5px;
  flex-shrink: 0;
}
.who {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ll-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
}
.user-role {
  font-size: 10.5px;
  color: var(--ll-subtle);
}
.logout-btn {
  font-size: 11.5px;
  color: var(--ll-muted);
  background: transparent;
  border: none;
}
.logout-btn:hover {
  color: #d14b57;
  background: #fff0f1;
}

/* ---------- Main ---------- */
.main {
  flex: 1;
  min-width: 0;
  padding: 12px 26px 30px;
}
.main.main-flush {
  padding: 12px 22px 22px;
}
.page {
  width: 100%;
  max-width: 1500px;
  margin: 0 auto;
  min-width: 0;
}

@media (max-width: 1100px) {
  .sidebar {
    width: 184px;
    flex-basis: 184px;
  }
  .main {
    padding: 12px 18px 26px;
  }
  .main.main-flush {
    padding: 12px 16px 18px;
  }
}

@media (max-width: 900px) {
  .layout {
    flex-direction: column;
  }
  .sidebar {
    width: 100%;
    flex: none;
    height: auto;
    position: sticky;
    top: 0;
    flex-direction: row;
    align-items: center;
    gap: 10px;
    padding: 9px 14px;
    border-right: none;
    border-bottom: 1px solid var(--ll-border);
  }
  .brand {
    padding: 0;
    gap: 8px;
    flex-shrink: 0;
  }
  .logo-mark {
    width: 30px;
    height: 30px;
    border-radius: 9px;
    font-size: 11px;
  }
  .brand-text {
    display: none;
  }
  .sidebar-nav {
    display: flex;
    align-items: center;
    gap: 3px;
    overflow-x: auto;
    overflow-y: hidden;
    padding: 0;
    scrollbar-width: none;
  }
  .sidebar-nav::-webkit-scrollbar {
    display: none;
  }
  .nav-label {
    display: none;
  }
  .nav-item {
    margin: 0;
    padding: 7px 10px;
    font-size: 12px;
    gap: 6px;
  }
  .nav-item .el-icon {
    display: none;
  }
  .main {
    padding: 10px 14px 24px;
  }
  .main.main-flush {
    padding: 10px 12px 16px;
  }
  .topbar {
    height: 26px;
    margin-bottom: 6px;
  }
  .user-role {
    display: none;
  }
}
</style>