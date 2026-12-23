<script setup lang="ts">
import { computed, watch } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { ListTodo, LogOut, MonitorSmartphone, ServerCog, Users, Workflow } from 'lucide-vue-next'
import { version } from '../../package.json'
import BrandMark from './BrandMark.vue'
import { useAuthStore } from '../stores/auth'
import { useClientsStore } from '../stores/clients'
import { useSummaryStore } from '../stores/summary'

const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const clients = useClientsStore()
const summary = useSummaryStore()

// Keep the header and the unfiltered client list on the same polling snapshot.
const onClientsPage = computed(() => route.name === 'clients')
const counts = computed(() => {
  if (!onClientsPage.value) return summary.data?.clients
  return clients.loaded ? { online: clients.onlineCount, total: clients.items.length } : undefined
})
const error = computed(() => onClientsPage.value ? clients.error : summary.error)
const status = computed(() => {
  if (error.value) return 'error'
  if (!counts.value?.total) return 'idle'
  if (!counts.value.online) return 'error'
  return counts.value.online === counts.value.total ? 'online' : 'partial'
})

const navigation = computed(() => [
  { name: 'clients', label: '客户端', icon: MonitorSmartphone, admin: true },
  { name: 'nodes', label: '资源', icon: ServerCog, admin: true },
  { name: 'pipelines', label: '管线', icon: Workflow },
  { name: 'jobs', label: auth.isAdmin ? '任务' : '我的任务', icon: ListTodo },
  { name: 'users', label: '用户管理', icon: Users, admin: true },
].filter(item => !item.admin || auth.isAdmin))

watch(onClientsPage, (usingList, _, onCleanup) => {
  if (usingList) return
  void summary.load(true)
  const timer = window.setInterval(() => void summary.load(true), 15000)
  onCleanup(() => window.clearInterval(timer))
}, { immediate: true })

function logout() {
  auth.logout()
  void router.replace({ name: 'login' })
}
</script>

<template>
  <div class="app-shell">
    <header class="app-header">
      <div class="app-header__inner">
        <RouterLink class="app-brand" :to="{ name: auth.isAdmin ? 'clients' : 'jobs' }" aria-label="Mahoujin 首页" :title="`Mahoujin Web v${version}`">
          <BrandMark :size="32" /><strong>Mahoujin</strong>
        </RouterLink>
        <nav class="app-nav" aria-label="主导航">
          <RouterLink v-for="item in navigation" :key="item.name" :to="{ name: item.name }" class="app-nav__link">
            <component :is="item.icon" :size="17" :stroke-width="1.8" />
            <span>{{ item.label }}</span>
          </RouterLink>
        </nav>
        <div class="app-header__actions">
          <span class="app-status" :class="`app-status--${status}`" :title="error || undefined" role="status">
            <span class="live-dot" />
            <span v-if="error">API 连接异常</span>
            <span v-else-if="!auth.isAdmin && summary.data?.jobs">排队中 <strong>{{ summary.data.jobs.queued }}</strong> · 运行中 <strong>{{ summary.data.jobs.running }}</strong></span>
            <span v-else-if="counts"><strong>{{ counts.online }}/{{ counts.total }}</strong> 客户端在线</span>
            <span v-else>同步中</span>
          </span>
          <span class="header-divider" />
          <span v-if="auth.user" class="app-account" :title="auth.user.username">{{ auth.user.username }}</span>
          <button class="button button--ghost button--small" type="button" title="退出登录" aria-label="退出登录" @click="logout">
            <LogOut :size="16" /><span>退出</span>
          </button>
        </div>
      </div>
    </header>
    <main class="page-content">
      <RouterView v-slot="{ Component }">
        <Transition name="page" mode="out-in">
          <component :is="Component" />
        </Transition>
      </RouterView>
    </main>
  </div>
</template>
