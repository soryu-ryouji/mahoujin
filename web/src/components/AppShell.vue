<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'
import { RouterLink, RouterView, useRouter } from 'vue-router'
import { ListTodo, LogOut, MonitorSmartphone, ServerCog, Workflow } from 'lucide-vue-next'
import { version } from '../../package.json'
import BrandMark from './BrandMark.vue'
import { useAuthStore } from '../stores/auth'
import { useSummaryStore } from '../stores/summary'

const router = useRouter()
const auth = useAuthStore()
const summary = useSummaryStore()

const navigation = [
  { name: 'clients', label: '客户端', icon: MonitorSmartphone },
  { name: 'nodes', label: '资源', icon: ServerCog },
  { name: 'pipelines', label: '管线', icon: Workflow },
  { name: 'jobs', label: '任务', icon: ListTodo },
]

let summaryTimer: number | undefined

function logout() {
  auth.logout()
  void router.replace({ name: 'login' })
}

onMounted(() => {
  void summary.load(true)
  summaryTimer = window.setInterval(() => void summary.load(true), 15000)
})

onBeforeUnmount(() => window.clearInterval(summaryTimer))
</script>

<template>
  <div class="app-shell">
    <header class="app-header">
      <div class="app-header__inner">
        <RouterLink class="app-brand" :to="{ name: 'clients' }" aria-label="Mahoujin 客户端" :title="`Mahoujin Web v${version}`">
          <BrandMark :size="28" /><strong>Mahoujin</strong>
        </RouterLink>
        <nav class="app-nav" aria-label="主导航">
          <RouterLink v-for="item in navigation" :key="item.name" :to="{ name: item.name }" class="app-nav__link">
            <component :is="item.icon" :size="15" :stroke-width="1.8" />
            <span>{{ item.label }}</span>
          </RouterLink>
        </nav>
        <div class="app-header__actions">
          <span class="app-status" :class="{ 'app-status--error': summary.error }" :title="summary.error || ''">
            <span class="live-dot" :class="{ 'live-dot--error': summary.error }" />
            <span v-if="summary.data">{{ summary.data.clients.online }}/{{ summary.data.clients.total }} 客户端 · {{ summary.data.nodes.online }}/{{ summary.data.nodes.total }} 资源在线</span>
            <span v-else-if="summary.error">API 连接异常</span>
            <span v-else>同步中</span>
          </span>
          <span class="header-divider" />
          <button class="button button--ghost button--small" type="button" title="退出登录" @click="logout">
            <LogOut :size="14" /><span>退出</span>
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
