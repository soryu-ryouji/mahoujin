import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { hostsApi, nodesApi } from '../api'
import type { ClusterNode, NodeInput } from '../types'
import { errorMessage } from '../utils/format'

export const useNodesStore = defineStore('nodes', () => {
  const items = ref<ClusterNode[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)
  const hasItems = computed(() => items.value.length > 0)

  async function load() {
    loading.value = true
    error.value = ''
    try {
      items.value = await nodesApi.list()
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

  async function create(input: NodeInput) {
    const node = await nodesApi.create(input)
    replace(node)
    return node
  }

  async function update(id: string, input: NodeInput) {
    const node = await nodesApi.update(id, input)
    replace(node)
    return node
  }

  async function remove(id: string) {
    await nodesApi.remove(id)
    items.value = items.value.filter((item) => item.id !== id)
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

  return { items, loading, error, loaded, hasItems, load, create, update, remove, check, discover, unblock }
})
