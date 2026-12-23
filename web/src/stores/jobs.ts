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
  const updatedAt = ref<Date>()
  const hasItems = computed(() => items.value.length > 0)
  let listRequest = 0
  let detailRequest = 0

  function replace(job: Job) {
    const index = items.value.findIndex((item) => item.id === job.id)
    if (index >= 0) items.value[index] = job
    else items.value.unshift(job)
    if (selected.value?.id === job.id) selected.value = job
  }

  async function load(status?: JobStatus, silent = false, mine = false) {
    const request = ++listRequest
    if (!silent) loading.value = true
    error.value = ''
    try {
      const result = await jobsApi.list(status, 100, mine)
      if (request !== listRequest) return
      items.value = result
      if (selected.value) {
        selected.value = items.value.find((job) => job.id === selected.value?.id) ?? selected.value
      }
      loaded.value = true
      updatedAt.value = new Date()
    } catch (cause) {
      if (request !== listRequest) return
      error.value = errorMessage(cause)
      if (!silent) throw cause
    } finally {
      if (request === listRequest) loading.value = false
    }
  }

  async function loadDetail(id: string) {
    const request = ++detailRequest
    detailLoading.value = true
    try {
      const job = await jobsApi.get(id)
      if (request === detailRequest) selected.value = job
    } catch (cause) {
      if (request === detailRequest) throw cause
    } finally {
      if (request === detailRequest) detailLoading.value = false
    }
  }

  async function cancel(id: string) {
    const job = await jobsApi.cancel(id)
    replace(job)
    return job
  }

  // Discard polls that started before the deletion committed. They can arrive
  // after the confirmation and otherwise put deleted thumbnails back on screen.
  function invalidateReads() {
    listRequest++
    detailRequest++
    loading.value = detailLoading.value = false
  }

  async function removeJobs(ids: string[]) {
    if (ids.length === 1) await jobsApi.remove(ids[0])
    else await jobsApi.removeMany(ids)
    invalidateReads()
    const removed = new Set(ids)
    items.value = items.value.filter(job => !removed.has(job.id))
    if (selected.value && removed.has(selected.value.id)) selected.value = null
  }

  async function removeArtifacts(ids: string[]) {
    const result = await jobsApi.removeArtifacts(ids)
    invalidateReads()
    const removed = new Set(ids)
    const withoutRemoved = (job: Job) => ({ ...job, artifacts: job.artifacts.filter(a => !removed.has(a.id)) })
    items.value = items.value.map(withoutRemoved)
    if (selected.value) selected.value = withoutRemoved(selected.value)
    return result
  }

  function clearSelected() {
    detailRequest++
    detailLoading.value = false
    selected.value = null
  }

  return {
    items,
    selected,
    loading,
    detailLoading,
    error,
    loaded,
    updatedAt,
    hasItems,
    load,
    loadDetail,
    cancel,
    removeJobs,
    removeArtifacts,
    replace,
    clearSelected,
  }
})
