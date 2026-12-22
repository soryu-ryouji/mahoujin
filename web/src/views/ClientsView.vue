<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Cpu, Gauge, Layers, LoaderCircle, MonitorSmartphone, Package, Search, Server, Trash2, TriangleAlert } from 'lucide-vue-next'
import AppModal from '../components/AppModal.vue'
import ServerCatalogPanel from '../components/ServerCatalogPanel.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import LoadingState from '../components/LoadingState.vue'
import StatusBadge from '../components/StatusBadge.vue'
import ClientVersion from '../components/ClientVersion.vue'
import ClientBundles from '../components/ClientBundles.vue'
import UsageBar from '../components/UsageBar.vue'
import { useResourcePolling } from '../composables/useResourcePolling'
import { resourceAvailable } from '../utils/resourceStatus'
import { useClientsStore } from '../stores/clients'
import type { ClientInfo, ClientResourceStatus, GPUMetrics, NodeHealth, Provider, SystemMetrics } from '../types'
import { errorMessage, formatBytes, providerLabels } from '../utils/format'
import { useToasts } from '../utils/toast'

type ResourceBadge = 'busy' | 'disabled' | 'blocked' | NodeHealth

const clients = useClientsStore()
const toasts = useToasts()
const search = ref('')
const onlineOnly = ref(false)
const dialog = ref<{ kind: 'catalog' } | { kind: 'deployment'; clientId: string } | null>(null)
const deleteTarget = ref<ClientInfo | null>(null)
const deleting = ref(false)
const hasCatalog = computed(() => !!(clients.catalog.profile || clients.catalog.offers.length || clients.catalog.pending?.length))
// Polling replaces the client objects. Resolve the original target by identity,
// never by position in the filtered list.
const target = computed(() => {
  const current = dialog.value
  return current?.kind === 'deployment' ? clients.items.find(c => c.clientId === current.clientId) : undefined
})
watch(target, client => {
  if (!client && dialog.value?.kind === 'deployment') dialog.value = null
})

function deploymentStatus(client: ClientInfo) {
  const plan = client.deployment
  if (!plan || plan.state === 'complete' || plan.state === 'cancelled') return ''
  if (plan.state === 'failed') return '部署失败'
  if (!client.online) return '等待上线'
  if (plan.state === 'downloading' && plan.total) return `下载中 ${Math.floor(plan.done / plan.total * 100)}%`
  if (plan.state === 'verifying') return '校验中'
  if (plan.state === 'draining') return '等待任务结束'
  if (plan.state === 'activating') return '启用中'
  return '部署中'
}

const filteredClients = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return clients.items.filter((client) => {
    if (onlineOnly.value && !client.online) return false
    if (!keyword) return true
    const haystack = [
      client.clientId,
      client.hostId,
      client.workerUrl,
      client.software?.version,
      client.software?.platform,
      ...client.resources.map((resource) => resource.name),
      ...client.resources.flatMap((resource) => resource.pipelines),
    ]
    return haystack.some((value) => (value ?? '').toLowerCase().includes(keyword))
  })
})

const offlineHint = '离线客户端的资源不会派单；仅有监控的客户端超过 5 分钟未上报会移除，持久化部署需手动删除。'

function usagePercent(used: number, total: number): number {
  return total > 0 ? Math.min(100, Math.max(0, used / total * 100)) : 0
}

function averageUtilization(gpus: GPUMetrics[]): number | null {
  const values = gpus.map((gpu) => gpu.utilization).filter((value): value is number => value !== null)
  if (!values.length) return null
  return values.reduce((sum, value) => sum + value, 0) / values.length
}

function utilizationLabel(gpus: GPUMetrics[]): string {
  const value = averageUtilization(gpus)
  return value === null ? '—' : `${Math.round(value)}%`
}

function percentLabel(value: number | null): string {
  return value === null ? '—' : `${Math.round(value)}%`
}

function gpuMemoryPercent(gpu: GPUMetrics): number {
  return usagePercent(gpu.memoryUsed, gpu.memoryTotal)
}

function systemMemoryPercent(system: SystemMetrics | null): number | null {
  if (!system || system.memoryTotal <= 0) return null
  return usagePercent(system.memoryUsed, system.memoryTotal)
}

function providerLabel(provider: Provider): string {
  return providerLabels[provider] ?? provider
}

function resourceStatus(resource: ClientResourceStatus): ResourceBadge {
  if (!resource.enabled) return 'disabled'
  if (resource.blocked) return 'blocked'
  if (resource.busy) return 'busy'
  return resource.health
}

function resourceStatusLabel(resource: ClientResourceStatus): string {
  if (resource.busy) return resource.runningPipeline ? `执行 ${resource.runningPipeline}` : '占用中'
  if (!resource.enabled) return '已停用'
  if (resource.blocked) return '主机锁定'
  return { online: '在线', offline: '离线', unknown: '未检查' }[resource.health]
}

function clientTitle(client: ClientInfo): string {
  return `${client.clientId} · ${client.hostId || '未指定主机'}`
}

function clientAddress(client: ClientInfo): string {
  const peer = (client.peerIp || '').trim()
  if (peer) {
    return peer
  }
  const raw = (client.workerUrl || '').trim()
  if (!raw) {
    return 'IP 未上报'
  }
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

useResourcePolling(clients.load)
</script>

<template>
  <div class="clients-page page">
    <section v-if="clients.items.length && !clients.onlineCount" class="inline-alert inline-alert--warning" role="status">
      <TriangleAlert :size="16" />
      <span>所有客户端均离线，资源已停止派单；恢复心跳后会自动继续。</span>
    </section>

    <section class="panel">
      <div class="filter-bar">
        <div class="search-input">
          <Search :size="17" />
          <input v-model="search" type="search" placeholder="搜索客户端、版本、平台、资源或管线…" aria-label="搜索客户端" />
        </div>
        <div class="filter-bar__right">
          <label class="filter-check"><input v-model="onlineOnly" type="checkbox" />仅在线</label>
          <button v-if="hasCatalog" type="button" class="button button--secondary button--small" aria-haspopup="dialog" @click="dialog = { kind: 'catalog' }">
            <Server :size="15" />服务器资源
            <span v-if="clients.catalog.pending?.length" class="catalog-pending">{{ clients.catalog.pending.length }} 待就绪</span>
          </button>
        </div>
      </div>

      <ErrorState v-if="clients.error" :message="clients.error" @retry="clients.load()" />
      <LoadingState v-if="clients.loading && !clients.loaded" label="正在获取客户端状态…" />
      <div v-else-if="filteredClients.length" class="client-grid">
        <article v-for="client in filteredClients" :key="client.clientId" class="client-card" :class="{ 'client-card--offline': !client.online }" :aria-label="clientTitle(client)">
          <header class="client-card__head">
            <span class="client-card__icon"><MonitorSmartphone :size="17" /></span>
            <div class="client-card__identity">
              <strong :title="client.clientId">{{ client.clientId }}</strong>
              <span>{{ clientAddress(client) }}</span>
            </div>
            <div class="client-card__badges">
              <span :title="client.online ? undefined : offlineHint">
                <StatusBadge :status="client.online ? 'online' : 'offline'" :label="client.online ? '在线' : '离线'" />
              </span>
              <StatusBadge v-if="client.runningJobs" status="busy" :label="`${client.runningJobs} 个任务`" />
              <span v-if="deploymentStatus(client)" class="deployment-state" :class="{ failed: client.deployment?.state === 'failed' }">{{ deploymentStatus(client) }}</span>
            </div>
            <button v-if="client.sync || client.deployment" type="button" class="button button--secondary button--small manage-client" aria-haspopup="dialog"
              :aria-label="`部署管理 · ${client.clientId}`" @click="dialog = { kind: 'deployment', clientId: client.clientId }">
              <Package :size="15" />部署管理
            </button>
            <button v-if="!client.online" type="button" class="icon-button icon-button--small icon-button--danger delete-client" title="删除离线客户端"
              :aria-label="`删除离线客户端 · ${client.clientId}`" @click="deleteTarget = client">
              <Trash2 :size="15" />
            </button>
          </header>

          <ClientVersion v-if="client.software" :software="client.software" :latest="client.latestVersion" :online="client.online" />

          <div class="client-card__stats">
            <div><span>资源</span><strong>{{ client.resourceCount }}</strong></div>
            <div><span>管线</span><strong>{{ client.pipelineCount }}</strong></div>
            <div>
              <span>GPU 平均</span>
              <strong>{{ utilizationLabel(client.gpus) }}</strong>
            </div>
          </div>

          <div class="client-card__body">
            <section class="client-block">
              <div class="client-block__title">
                <span><Cpu :size="13" />GPU 占用</span>
                <span v-if="client.gpus.length > 1">{{ client.gpus.length }} 张</span>
              </div>
              <div v-if="client.gpus.length" class="client-gpu-list">
                <div v-for="gpu in client.gpus" :key="gpu.index" class="client-gpu">
                  <div class="client-gpu__head">
                    <strong v-if="client.gpus.length > 1">GPU {{ gpu.index }}</strong>
                    <span class="client-gpu__name" :class="{ 'client-gpu__name--solo': client.gpus.length === 1 }" :title="gpu.name">{{ gpu.name }}</span>
                    <span v-if="gpu.temperature !== null" class="client-gpu__temp">{{ gpu.temperature }}°C</span>
                  </div>
                  <div class="client-meter">
                    <div class="client-meter__head">
                      <span>核心利用率</span>
                      <strong>{{ percentLabel(gpu.utilization) }}</strong>
                    </div>
                    <UsageBar :value="gpu.utilization" :title="`核心利用率 ${percentLabel(gpu.utilization)}`" />
                  </div>
                  <div class="client-meter">
                    <div class="client-meter__head">
                      <span>显存 {{ formatBytes(gpu.memoryUsed) }} / {{ formatBytes(gpu.memoryTotal) }}</span>
                      <strong>{{ gpuMemoryPercent(gpu).toFixed(0) }}%</strong>
                    </div>
                    <UsageBar
                      :value="gpuMemoryPercent(gpu)"
                      :title="`显存占用 ${gpuMemoryPercent(gpu).toFixed(0)}%（${formatBytes(gpu.memoryUsed)} / ${formatBytes(gpu.memoryTotal)}）`"
                    />
                  </div>
                </div>
              </div>
              <p v-else class="client-block__empty"><TriangleAlert :size="13" />未收到 GPU 数据，client 未安装 nvidia-smi 或没有 NVIDIA GPU。</p>
            </section>

            <section class="client-block">
              <div class="client-block__title">
                <span><Gauge :size="13" />主机占用</span>
              </div>
              <div v-if="client.system" class="client-meter-list">
                <div class="client-meter">
                  <div class="client-meter__head">
                    <span>CPU 使用率</span>
                    <strong>{{ percentLabel(client.system.cpuUtilization) }}</strong>
                  </div>
                  <UsageBar :value="client.system.cpuUtilization" :title="`CPU 使用率 ${percentLabel(client.system.cpuUtilization)}`" />
                </div>
                <div class="client-meter">
                  <div class="client-meter__head">
                    <span>内存 {{ formatBytes(client.system.memoryUsed) }} / {{ formatBytes(client.system.memoryTotal) }}</span>
                    <strong>{{ percentLabel(systemMemoryPercent(client.system)) }}</strong>
                  </div>
                  <UsageBar :value="systemMemoryPercent(client.system)" :title="`内存占用 ${percentLabel(systemMemoryPercent(client.system))}`" />
                </div>
              </div>
              <p v-else class="client-block__empty"><TriangleAlert :size="13" />该 Client 暂无 CPU 和内存指标。</p>
            </section>

            <section class="client-block client-inventory">
              <div class="client-block__title">
                <span><Layers :size="13" />资源与管线</span>
                <span>{{ client.resourceCount }} 个资源 · {{ client.pipelineCount }} 条管线</span>
              </div>
              <div v-if="client.resources.length" class="client-resource-list">
                <div v-for="resource in client.resources" :key="resource.id" class="client-resource">
                  <div class="client-resource__head">
                    <div class="client-resource__identity">
                      <strong>{{ resource.name }}</strong>
                      <span>{{ resource.capability.label || providerLabel(resource.provider) }} · <code>{{ resource.id }}</code> · {{ resource.capability.kinds.join(' / ') }}<template v-if="resource.capability.target === 'slots'"> · 槽位 {{ resource.inUse }}/{{ resource.capacity }}</template></span>
                    </div>
                    <StatusBadge v-if="client.online" :status="resourceStatus(resource)" :label="resourceStatusLabel(resource)" />
                    <StatusBadge v-else status="disabled" label="客户端离线" />
                  </div>
                  <div v-if="resource.pipelines.length" class="tag-list" :class="{ 'tag-list--muted': !client.online || !resourceAvailable(resource) }">
                    <span v-for="pipeline in resource.pipelines" :key="pipeline" class="tag">{{ pipeline }}</span>
                  </div>
                  <p v-else class="client-resource__none">等待中心分配或验证</p>
                  <details v-if="resource.statusMessage && !resourceAvailable(resource)" class="client-resource__message">
                    <summary>状态详情</summary>
                    {{ resource.statusMessage }}
                  </details>
                </div>
              </div>
              <p v-else class="client-block__empty">正在监控，尚未同步执行配置。请检查 Server 的 runtime_file 和客户端日志。</p>
            </section>
          </div>
        </article>
      </div>
      <EmptyState
        v-else-if="!clients.error && clients.items.length"
        title="没有匹配的客户端"
        description="尝试调整搜索关键词，或取消“仅在线”筛选。"
        :icon="Search"
      >
        <button class="button button--secondary button--small" @click="search = ''; onlineOnly = false">清除筛选</button>
      </EmptyState>
      <EmptyState
        v-else-if="!clients.error"
        title="等待客户端连接"
        description="在目标机器运行 mahoujin-client --config mahoujin-client.toml。执行配置由 Server 下发；只上报监控的客户端也会显示在这里。"
        :icon="MonitorSmartphone"
      />
    </section>

    <AppModal :open="dialog !== null" :title="target ? `部署管理 · ${target.clientId}` : '服务器资源'"
      :description="target ? `${clientAddress(target)} · ${target.online ? '在线' : '离线'}` : '查看中心缓存与执行配置。分配资源请在目标客户端打开部署管理。'"
      @close="dialog = null">
      <ServerCatalogPanel v-if="dialog?.kind === 'catalog'" :catalog="clients.catalog" @refresh="clients.load(true)" />
      <ClientBundles v-else-if="target" :key="target.clientId" :client="target" :catalog="clients.catalog" @refresh="clients.load(true)" />
    </AppModal>

    <AppModal :open="deleteTarget !== null" title="删除离线客户端" width="small" @close="deleteTarget = null">
      <div class="confirm-content">
        <span class="confirm-content__icon"><Trash2 :size="24" /></span>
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
.filter-bar__right { gap: 16px; }
.catalog-pending { color: var(--amber); font-size: 11px; }
.manage-client svg, .deployment-state { color: var(--accent); }
.delete-client { flex: 0 0 auto; }
.client-card__badges { align-items: center; gap: 8px; }
.deployment-state { font-size: 11px; }
.deployment-state.failed { color: var(--red); }
.client-card:only-child { grid-column: 1 / -1; }
.client-block { min-width: 0; }
.client-resource__message { overflow-wrap: anywhere; }
.client-resource__message summary { cursor: pointer; }
.client-resource .tag { white-space: normal; overflow-wrap: anywhere; max-width: 100%; background: var(--surface); }
@media (min-width: 769px) {
  .client-card:only-child .client-card__body { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 20px 32px; padding: 18px; }
  .client-inventory { grid-column: 1 / -1; }
  .client-card:only-child .client-resource-list { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 360px), 1fr)); }
}
@media (max-width: 560px) {
  .client-card__head { align-items: center; }
  .client-card__badges { order: 1; }
  .manage-client, .filter-bar__right .button { min-height: 38px; }
}
</style>
