<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { LoaderCircle, MonitorSmartphone, Search, Server, Trash2, TriangleAlert } from 'lucide-vue-next'
import AppModal from '../components/AppModal.vue'
import ClientBundles from '../components/ClientBundles.vue'
import ClientCard from '../components/ClientCard.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import FilterTabs from '../components/FilterTabs.vue'
import LoadingState from '../components/LoadingState.vue'
import PageHeading from '../components/PageHeading.vue'
import PageSearch from '../components/PageSearch.vue'
import ServerCatalogPanel from '../components/ServerCatalogPanel.vue'
import { useResourcePolling } from '../composables/useResourcePolling'
import { useClientsStore } from '../stores/clients'
import type { ClientInfo } from '../types'
import { errorMessage } from '../utils/format'
import { useToasts } from '../utils/toast'

const clients = useClientsStore()
const toasts = useToasts()
const search = ref('')
const statusOptions = [
  { value: '', label: '全部' },
  { value: 'online', label: '在线' },
  { value: 'running', label: '执行中' },
  { value: 'offline', label: '离线' },
] as const
const status = ref<typeof statusOptions[number]['value']>('')
const dialog = ref<{ kind: 'catalog' } | { kind: 'deployment'; clientId: string } | null>(null)
const deleteTarget = ref<ClientInfo | null>(null)
const deleting = ref(false)
const hasCatalog = computed(() => !!(clients.catalog.profile || clients.catalog.offers.length || clients.catalog.uncached?.length || clients.catalog.pending?.length))
// Polling replaces the client objects. Resolve the original target by identity,
// never by position in the filtered list.
const target = computed(() => {
  const current = dialog.value
  return current?.kind === 'deployment' ? clients.items.find(c => c.clientId === current.clientId) : undefined
})
watch(target, client => {
  if (!client && dialog.value?.kind === 'deployment') dialog.value = null
})

const filteredClients = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return clients.items.filter((client) => {
    if (status.value === 'online' && !client.online) return false
    if (status.value === 'offline' && client.online) return false
    if (status.value === 'running' && (!client.online || !client.runningJobs)) return false
    if (!keyword) return true
    const haystack = [
      client.clientId,
      client.hostId,
      client.peerIp,
      client.workerUrl,
      client.software?.version,
      client.software?.platform,
      ...client.gpus.map(gpu => gpu.name),
      ...client.resources.flatMap(resource => [resource.name, resource.id, ...resource.pipelines]),
    ]
    return haystack.some(value => (value ?? '').toLowerCase().includes(keyword))
  })
})

function clientAddress(client: ClientInfo): string {
  const peer = (client.peerIp || '').trim()
  if (peer) return peer
  const raw = (client.workerUrl || '').trim()
  if (!raw) return 'IP 未上报'
  try {
    return new URL(raw).hostname.replace(/^\[|\]$/g, '')
  } catch {
    return raw.replace(/^https?:\/\//, '').split('/')[0].split(':')[0]
  }
}

async function deleteClient() {
  if (!deleteTarget.value) return
  const client = deleteTarget.value
  deleting.value = true
  try {
    await clients.remove(client.clientId)
    deleteTarget.value = null
    toasts.push(`已删除离线客户端 ${client.clientId}`, 'success')
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
  } finally {
    deleting.value = false
  }
}

const refresh = useResourcePolling(clients.load)
</script>

<template>
  <div class="clients-page page">
    <PageHeading title="客户端监控" :count="status || search.trim() ? `匹配 ${filteredClients.length} 台` : undefined"
      :loading="clients.loading" :updated-at="clients.updatedAt" @refresh="refresh()">
      <button v-if="hasCatalog" type="button" class="button button--primary" aria-haspopup="dialog" @click="dialog = { kind: 'catalog' }">
        <Server :size="16" />服务器资源
        <span v-if="clients.catalog.pending?.length" class="catalog-pending">{{ clients.catalog.pending.length }} 待就绪</span>
      </button>
    </PageHeading>
    <section v-if="clients.items.length && !clients.onlineCount" class="inline-alert inline-alert--warning" role="status">
      <TriangleAlert :size="16" />
      <span>所有客户端均离线，资源已停止派单；恢复心跳后会自动继续。</span>
    </section>
    <div class="filter-bar">
      <FilterTabs v-model="status" label="按客户端状态筛选" :options="statusOptions" />
      <PageSearch v-model="search" label="搜索客户端" placeholder="搜索客户端、IP、显卡或管线…" />
    </div>
    <ErrorState v-if="clients.error" :message="clients.error" @retry="refresh()" />
    <LoadingState v-if="clients.loading && !clients.loaded" class="panel" label="正在获取客户端状态…" />
    <div v-else-if="filteredClients.length" class="client-grid">
      <ClientCard v-for="client in filteredClients" :key="client.clientId" :client="client" :address="clientAddress(client)"
        @manage="dialog = { kind: 'deployment', clientId: client.clientId }" @remove="deleteTarget = client" />
    </div>
    <EmptyState v-else-if="!clients.error && clients.items.length" class="panel" title="没有匹配的客户端"
      description="尝试调整搜索关键词或客户端状态。" :icon="Search">
      <button class="button button--secondary button--small" @click="search = ''; status = ''">清除筛选</button>
    </EmptyState>
    <EmptyState v-else-if="!clients.error" class="panel" title="等待客户端连接"
      description="在目标机器运行以下命令。客户端上报心跳后，就可以在这里查看负载并分配管线。" :icon="MonitorSmartphone">
      <code>mahoujin-client --config mahoujin-client.toml</code>
    </EmptyState>

    <AppModal :open="dialog !== null" :title="target ? `部署管理 · ${target.clientId}` : '服务器资源'"
      :description="target ? `${clientAddress(target)} · ${target.online ? '在线' : '离线'}` : '查看中心缓存与执行配置。分配资源请在目标客户端打开部署管理。'"
      @close="dialog = null">
      <ServerCatalogPanel v-if="dialog?.kind === 'catalog'" :catalog="clients.catalog" @refresh="clients.load(true)" />
      <ClientBundles v-else-if="target" :key="target.clientId" :client="target" :catalog="clients.catalog" @refresh="clients.load(true)" />
    </AppModal>

    <AppModal :open="deleteTarget !== null" title="删除离线客户端" width="small" @close="deleteTarget = null">
      <div class="confirm-content">
        <span class="confirm-content__icon confirm-content__icon--danger"><Trash2 :size="24" /></span>
        <p>确定删除 <strong class="mono">{{ deleteTarget?.clientId }}</strong> 吗？</p>
        <span>将删除该客户端的离线资源、部署计划和管线路由，不会删除任务历史或解除主机安全锁。此操作不可撤销。</span>
      </div>
      <template #footer>
        <button class="button button--secondary" :disabled="deleting" @click="deleteTarget = null">取消</button>
        <button class="button button--danger" :disabled="deleting" @click="deleteClient"><LoaderCircle v-if="deleting" class="spin" :size="16" />确认删除</button>
      </template>
    </AppModal>
  </div>
</template>

<style scoped>
.client-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 18px; }
.client-card:only-child { grid-column: 1 / -1; }
.catalog-pending { padding: 1px 6px; background: var(--amber-soft); color: var(--amber); border-radius: 5px; font-size: 11px; }
.empty-state code { display: block; padding: 8px 12px; border-radius: 6px; background: var(--surface-2); overflow-wrap: anywhere; font-size: 12px; }
@media (max-width: 1090px) {
  .client-grid { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 560px) {
  .client-grid { gap: 14px; }
}
@media (max-width: 360px) {
  .page-heading .button { padding-inline: 8px; }
  .page-heading .button:has(.catalog-pending) svg { display: none; }
}
</style>
