import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { getStoredToken, storeToken } from '../api/client'
import { summaryApi } from '../api'

export const useAuthStore = defineStore('auth', () => {
  const token = ref(getStoredToken())
  const authenticating = ref(false)
  const isAuthenticated = computed(() => Boolean(token.value))

  async function login(value: string) {
    const normalized = value.trim()
    if (!normalized) throw new Error('请输入 API token。')
    authenticating.value = true
    storeToken(normalized)
    token.value = normalized
    try {
      // /health 不鉴权，因此通过 /summary 验证 token 是否有效。
      await summaryApi.get()
    } catch (error) {
      storeToken('')
      token.value = ''
      throw error
    } finally {
      authenticating.value = false
    }
  }

  function logout() {
    storeToken('')
    token.value = ''
  }

  return { token, authenticating, isAuthenticated, login, logout }
})
