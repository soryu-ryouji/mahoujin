import { ref } from 'vue'
import { defineStore } from 'pinia'
import { summaryApi } from '../api'
import type { Summary } from '../types'
import { errorMessage } from '../utils/format'

export const useSummaryStore = defineStore('summary', () => {
  const data = ref<Summary | null>(null)
  const loading = ref(false)
  const error = ref('')

  async function load(silent = false) {
    if (!silent) loading.value = true
    try {
      data.value = await summaryApi.get()
      error.value = ''
    } catch (cause) {
      error.value = errorMessage(cause)
      if (!silent) throw cause
    } finally {
      loading.value = false
    }
  }

  return { data, loading, error, load }
})
