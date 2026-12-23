import { computed, ref } from 'vue'
import { defineStore, getActivePinia } from 'pinia'
import { getStoredToken, request, resetSessionSignal, storeToken } from '../api/client'
import type { User } from '../api/users'
import { useClientsStore } from './clients'
import { useJobsStore } from './jobs'
import { useNodesStore } from './nodes'
import { usePipelinesStore } from './pipelines'
import { useSummaryStore } from './summary'
import { useToasts } from '../utils/toast'

export const useAuthStore = defineStore('auth', () => {
  const pinia = getActivePinia()!
  const token = ref(getStoredToken())
  const user = ref<User | null>(null)
  const authenticating = ref(false)
  const isAuthenticated = computed(() => !!user.value)
  const isAdmin = computed(() => user.value?.role === 'admin')
  let revision = 0

  function setUser(next: User | null) {
    if (user.value && (user.value.id !== next?.id || user.value.role !== next.role)) {
      // A role change can invalidate access without rotating the token.
      if (next) resetSessionSignal()
      // Drop the instances as well as their snapshots. Even if an old poll
      // finishes late, its closure cannot update the next user's store.
      for (const useStore of [useJobsStore, useClientsStore, useNodesStore, usePipelinesStore, useSummaryStore]) {
        if (!(useStore.$id in pinia.state.value)) continue
        useStore(pinia).$dispose()
        delete pinia.state.value[useStore.$id]
      }
      useToasts().clear()
    }
    user.value = next
  }

  async function refresh() {
    if (!token.value || authenticating.value) return
    const attempt = ++revision
    const profile = await request<User>('/me')
    if (attempt === revision) setUser(profile)
  }

  async function login(value: string) {
    const normalized = value.trim()
    if (!normalized) throw new Error('请输入 API token。')
    const attempt = ++revision
    authenticating.value = true
    try {
      const profile = await request<User>('/me', {
        auth: false, headers: { Authorization: `Bearer ${normalized}` },
      })
      if (attempt !== revision) return
      storeToken(normalized)
      token.value = normalized
      setUser(profile)
    } finally {
      if (attempt === revision) authenticating.value = false
    }
  }

  function logout() {
    revision++
    authenticating.value = false
    storeToken('')
    token.value = ''
    setUser(null)
  }

  return { token, user, authenticating, isAuthenticated, isAdmin, refresh, login, logout }
})
