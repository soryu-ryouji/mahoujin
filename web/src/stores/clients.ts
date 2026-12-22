import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { clientsApi } from '../api'
import type { ClientInfo, ServerCatalog } from '../types'
import { errorMessage } from '../utils/format'

export const useClientsStore = defineStore('clients', () => {
  const items = ref<ClientInfo[]>([])
  const catalog = ref<ServerCatalog>({ offers: [] })
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)
  const updatedAt = ref<Date>()
  const onlineCount = computed(() => items.value.filter((client) => client.online).length)

  async function load(silent = false) {
    if (!silent) loading.value = true
    try {
      const result = await clientsApi.list()
      error.value = ''
      items.value = result.items
      catalog.value = result.catalog ?? { offers: [] }
      loaded.value = true
      updatedAt.value = new Date()
    } catch (cause) {
      error.value = errorMessage(cause)
    } finally {
      loading.value = false
    }
  }

  async function remove(id: string) {
    await clientsApi.remove(id)
    items.value = items.value.filter((client) => client.clientId !== id)
  }

  return { items, catalog, loading, error, loaded, updatedAt, onlineCount, load, remove }
})
