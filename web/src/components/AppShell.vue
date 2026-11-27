<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import {
  Activity,
  ChevronRight,
  LayoutDashboard,
  ListTodo,
  LogOut,
  Menu,
  ServerCog,
  Workflow,
  X,
} from 'lucide-vue-next'
import BrandMark from './BrandMark.vue'
import { useAuthStore } from '../stores/auth'
import { useSummaryStore } from '../stores/summary'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const summary = useSummaryStore()
const mobileOpen = ref(false)

const navigation = [
  { name: 'overview', label: '集群总览', icon: LayoutDashboard },
  { name: 'nodes', label: '节点管理', icon: ServerCog },
  { name: 'pipelines', label: '管线管理', icon: Workflow },
  { name: 'jobs', label: '任务中心', icon: ListTodo },
]

const title = computed(() => String(route.meta.title ?? 'Mahoujin'))
const subtitle = computed(() => String(route.meta.subtitle ?? ''))

function logout() {
  auth.logout()
  void router.replace({ name: 'login' })
}

onMounted(() => void summary.load(true))
onBeforeUnmount(() => { mobileOpen.value = false })
</script>

<template>
  <div class="app-shell">
    <Transition name="fade">
      <button v-if="mobileOpen" class="sidebar-scrim" aria-label="关闭导航" @click="mobileOpen = false" />
    </Transition>
    <aside class="sidebar" :class="{ 'sidebar--open': mobileOpen }">
      <div class="sidebar__brand">
        <BrandMark :size="39" />
        <div><strong>Mahoujin</strong><span>AI GENERATION GRID</span></div>
        <button class="icon-button sidebar__close" aria-label="关闭导航" @click="mobileOpen = false"><X :size="20" /></button>
      </div>
      <nav class="sidebar__nav" aria-label="主导航">
        <span class="sidebar__section-label">控制台</span>
        <RouterLink
          v-for="item in navigation"
          :key="item.name"
          :to="{ name: item.name }"
          class="sidebar__link"
          @click="mobileOpen = false"
        >
          <component :is="item.icon" :size="19" :stroke-width="1.8" />
          <span>{{ item.label }}</span>
          <ChevronRight class="sidebar__link-arrow" :size="15" />
        </RouterLink>
      </nav>
      <div class="sidebar__bottom">
        <div class="sidebar__system">
          <div class="sidebar__system-icon"><Activity :size="18" /></div>
          <div>
            <strong>{{ summary.error ? 'API 连接异常' : '调度服务已连接' }}</strong>
            <span>{{ summary.data ? `${summary.data.nodes.online}/${summary.data.nodes.total} 个节点在线` : '等待状态同步' }}</span>
          </div>
          <span class="live-dot" :class="{ 'live-dot--error': summary.error }" />
        </div>
        <div class="sidebar__footnote">本地算力 · 统一编排</div>
      </div>
    </aside>

    <div class="app-main">
      <header class="topbar">
        <button class="icon-button topbar__menu" type="button" aria-label="打开导航" @click="mobileOpen = true"><Menu :size="22" /></button>
        <div class="topbar__title">
          <h1>{{ title }}</h1>
          <p>{{ subtitle }}</p>
        </div>
        <div class="topbar__actions">
          <span class="topbar__environment"><span class="live-dot" />本地集群</span>
          <span class="topbar__divider" />
          <button class="button button--ghost button--small" type="button" title="退出登录" @click="logout">
            <LogOut :size="16" /><span class="topbar__logout-label">退出</span>
          </button>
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
  </div>
</template>
