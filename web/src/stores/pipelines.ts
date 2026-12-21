import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { pipelinesApi } from '../api'
import type { Pipeline, PipelineInput, PipelineUpdate, ProviderInfo } from '../types'
import { errorMessage } from '../utils/format'

export const usePipelinesStore = defineStore('pipelines', () => {
  const providers = ref<ProviderInfo[]>([])
  const items = ref<Pipeline[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)
  const hasItems = computed(() => items.value.length > 0)

  async function load() {
    loading.value = true
    error.value = ''
    try {
      const [catalog, list] = await Promise.all([pipelinesApi.providers(), pipelinesApi.list()])
      providers.value = catalog
      items.value = list
      loaded.value = true
    } catch (cause) {
      error.value = errorMessage(cause)
    } finally {
      loading.value = false
    }
  }

  function replace(pipeline: Pipeline) {
    const index = items.value.findIndex((item) => item.name === pipeline.name)
    if (index >= 0) items.value[index] = pipeline
    else items.value.unshift(pipeline)
  }

  async function create(input: PipelineInput) {
    const pipeline = await pipelinesApi.create(input)
    replace(pipeline)
    return pipeline
  }

  async function update(name: string, input: PipelineUpdate) {
    const pipeline = await pipelinesApi.update(name, input)
    items.value = items.value.filter((item) => item.name !== name)
    replace(pipeline)
    return pipeline
  }

  async function remove(name: string) {
    await pipelinesApi.remove(name)
    items.value = items.value.filter((item) => item.name !== name)
  }

  return { providers, items, loading, error, loaded, hasItems, load, create, update, remove }
})
