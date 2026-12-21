import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { hostsApi, nodesApi, pipelinesApi } from '../api'
import type { ClusterNode, ProviderInfo } from '../types'
import { errorMessage } from '../utils/format'

export const useNodesStore = defineStore('nodes', () => {
  const providers = ref<ProviderInfo[]>([])
  const items = ref<ClusterNode[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)
  const hasItems = computed(() => items.value.length > 0)

  async function load() {
    loading.value = true
    error.value = ''
    try {
      const [list, catalog] = await Promise.all([nodesApi.list(), pipelinesApi.providers()])
      items.value = list
      providers.value = catalog
      loaded.value = true
    } catch (cause) {
      error.value = errorMessage(cause)
    } finally {
      loading.value = false
    }
  }

  function replace(node: ClusterNode) {
    const index = items.value.findIndex((item) => item.id === node.id)
    if (index >= 0) items.value[index] = node
    else items.value.unshift(node)
  }

  async function check(id: string) {
    const node = await nodesApi.check(id)
    replace(node)
    return node
  }

  async function discover(id: string) {
    const result = await nodesApi.discover(id)
    replace(result.node)
    return result
  }

  async function unblock(hostId: string) {
    const updatedNodes = await hostsApi.unblock(hostId)
    for (const node of updatedNodes) replace(node)
    return updatedNodes
  }

  return { providers, items, loading, error, loaded, hasItems, load, check, discover, unblock }
})
