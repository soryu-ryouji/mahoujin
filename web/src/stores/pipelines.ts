import { ref } from 'vue'
import { defineStore } from 'pinia'
import { pipelinesApi } from '../api'
import type { PipelineCatalogEntry } from '../types'
import { errorMessage } from '../utils/format'

export const usePipelinesStore = defineStore('pipelines', () => {
  const items = ref<PipelineCatalogEntry[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)
  const updatedAt = ref<Date>()

  async function load() {
    if (loading.value) return
    loading.value = true
    try {
      items.value = await pipelinesApi.catalog()
      loaded.value = true
      updatedAt.value = new Date()
      error.value = ''
    } catch (cause) {
      error.value = errorMessage(cause)
    } finally {
      loading.value = false
    }
  }
  return { items, loading, error, loaded, updatedAt, load }
})
