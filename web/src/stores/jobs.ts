import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { jobsApi } from '../api'
import type { Job, JobStatus } from '../types'
import { errorMessage } from '../utils/format'

export const useJobsStore = defineStore('jobs', () => {
  const items = ref<Job[]>([])
  const selected = ref<Job | null>(null)
  const loading = ref(false)
  const detailLoading = ref(false)
  const error = ref('')
  const loaded = ref(false)
  const hasItems = computed(() => items.value.length > 0)

  function replace(job: Job) {
    const index = items.value.findIndex((item) => item.id === job.id)
    if (index >= 0) items.value[index] = job
    else items.value.unshift(job)
    if (selected.value?.id === job.id) selected.value = job
  }

  async function load(status?: JobStatus, silent = false) {
    if (!silent) loading.value = true
    error.value = ''
    try {
      items.value = await jobsApi.list(status)
      if (selected.value) {
        selected.value = items.value.find((job) => job.id === selected.value?.id) ?? selected.value
      }
      loaded.value = true
    } catch (cause) {
      error.value = errorMessage(cause)
      if (!silent) throw cause
    } finally {
      loading.value = false
    }
  }

  async function loadDetail(id: string) {
    detailLoading.value = true
    try {
      selected.value = await jobsApi.get(id)
    } finally {
      detailLoading.value = false
    }
  }

  async function cancel(id: string) {
    const job = await jobsApi.cancel(id)
    replace(job)
    return job
  }

  async function remove(id: string) {
    await jobsApi.remove(id)
    items.value = items.value.filter((job) => job.id !== id)
    if (selected.value?.id === id) selected.value = null
  }

  function clearSelected() {
    selected.value = null
  }

  return {
    items,
    selected,
    loading,
    detailLoading,
    error,
    loaded,
    hasItems,
    load,
    loadDetail,
    cancel,
    remove,
    replace,
    clearSelected,
  }
})
