import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { clientsApi } from '../api'
import type { ClientInfo } from '../types'
import { errorMessage } from '../utils/format'

export const useClientsStore = defineStore('clients', () => {
  const items = ref<ClientInfo[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)
  const onlineCount = computed(() => items.value.filter((client) => client.online).length)

  async function load(silent = false) {
    if (!silent) loading.value = true
    error.value = ''
    try {
      items.value = await clientsApi.list()
      loaded.value = true
    } catch (cause) {
      error.value = errorMessage(cause)
    } finally {
      loading.value = false
    }
  }

  return { items, loading, error, loaded, onlineCount, load }
})
