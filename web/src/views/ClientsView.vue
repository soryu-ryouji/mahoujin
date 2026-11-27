<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { Cpu, Gauge, Layers, MonitorSmartphone, RefreshCw, Search, TriangleAlert } from 'lucide-vue-next'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import LoadingState from '../components/LoadingState.vue'
import StatusBadge from '../components/StatusBadge.vue'
import UsageBar from '../components/UsageBar.vue'
import { useClientsStore } from '../stores/clients'
import type { ClientInfo, ClientResourceStatus, GPUMetrics, NodeHealth, Provider, SystemMetrics } from '../types'
import { formatBytes, formatDate, providerLabels } from '../utils/format'

type ResourceBadge = 'busy' | 'disabled' | 'blocked' | NodeHealth

const clients = useClientsStore()
const search = ref('')
const onlineOnly = ref(false)
let pollTimer: number | undefined

const filteredClients = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return clients.items.filter((client) => {
    if (onlineOnly.value && !client.online) return false
    if (!keyword) return true
    const haystack = [
      client.clientId,
      client.hostId,
      client.agentUrl,
      ...client.resources.map((resource) => resource.name),
      ...client.resources.flatMap((resource) => resource.pipelines),
    ]
    return haystack.some((value) => (value ?? '').toLowerCase().includes(keyword))
  })
})

const totals = computed(() => ({
  resources: clients.items.reduce((sum, client) => sum + client.resourceCount, 0),
  pipelines: clients.items.reduce((sum, client) => sum + client.pipelineCount, 0),
}))

const offlineCount = computed(() => clients.items.filter((client) => !client.online).length)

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

function memoryLabel(gpus: GPUMetrics[]): string {
  const total = gpus.reduce((result, gpu) => ({ used: result.used + gpu.memoryUsed, total: result.total + gpu.memoryTotal }), { used: 0, total: 0 })
  return `${formatBytes(total.used)} / ${formatBytes(total.total)}`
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

async function loadAll(silent = false) {
  await clients.load(silent)
}

onMounted(() => {
  void loadAll()
  pollTimer = window.setInterval(() => void loadAll(true), 10000)
})

onBeforeUnmount(() => window.clearInterval(pollTimer))
</script>

<template>
  <div class="clients-page">
    <header class="page-head">
      <div>
        <h1>客户端</h1>
        <p>{{ clients.onlineCount }} / {{ clients.items.length }} 客户端在线 · {{ totals.resources }} 个资源 · {{ totals.pipelines }} 条管线 · 每 10 秒刷新</p>
      </div>
      <div class="page-head__actions">
        <button class="icon-button" type="button" title="刷新客户端" aria-label="刷新客户端" :disabled="clients.loading" @click="loadAll()">
          <RefreshCw :size="15" :class="{ spin: clients.loading }" />
        </button>
      </div>
    </header>

    <section v-if="offlineCount" class="inline-alert inline-alert--warning" role="status">
      <TriangleAlert :size="16" />
      <span>{{ offlineCount }} 个客户端心跳已过期，资源已停止派单；停止超过 5 分钟的客户端会从列表移除。</span>
    </section>

    <section class="panel">
      <div class="filter-bar">
        <div class="search-input">
          <Search :size="17" />
          <input v-model="search" type="search" placeholder="搜索 clientId、hostId、资源或管线…" aria-label="搜索客户端" />
        </div>
        <div class="filter-bar__right">
          <label class="filter-check"><input v-model="onlineOnly" type="checkbox" />仅在线</label>
        </div>
      </div>

      <ErrorState v-if="clients.error" :message="clients.error" @retry="loadAll()" />
      <LoadingState v-if="clients.loading && !clients.loaded" label="正在获取客户端状态…" />
      <div v-else-if="filteredClients.length" class="client-grid">
        <article v-for="client in filteredClients" :key="client.clientId" class="client-card" :class="{ 'client-card--offline': !client.online }" :aria-label="clientTitle(client)">
          <header class="client-card__head">
            <span class="client-card__icon"><MonitorSmartphone :size="17" /></span>
            <div class="client-card__identity">
              <strong :title="client.clientId">{{ client.clientId }}</strong>
              <span>主机 <code>{{ client.hostId || '未指定' }}</code> · 心跳 {{ formatDate(client.lastHeartbeat, true) }}</span>
            </div>
            <div class="client-card__badges">
              <StatusBadge :status="client.online ? 'online' : 'offline'" :label="client.online ? '在线' : '离线'" />
              <StatusBadge v-if="client.runningJobs" status="busy" :label="`${client.runningJobs} 个任务`" />
            </div>
          </header>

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
                <span v-if="client.gpus.length">{{ client.gpus.length }} 张 · 显存 {{ memoryLabel(client.gpus) }}</span>
              </div>
              <div v-if="client.gpus.length" class="client-gpu-list">
                <div v-for="gpu in client.gpus" :key="gpu.index" class="client-gpu">
                  <div class="client-gpu__head">
                    <strong>GPU {{ gpu.index }}</strong>
                    <span class="client-gpu__name" :title="gpu.name">{{ gpu.name }}</span>
                    <span class="client-gpu__value">{{ percentLabel(gpu.utilization) }}</span>
                  </div>
                  <UsageBar :value="gpu.utilization" :title="`核心利用率 ${percentLabel(gpu.utilization)}`" />
                  <div class="client-gpu__memory">
                    <span>显存 {{ formatBytes(gpu.memoryUsed) }} / {{ formatBytes(gpu.memoryTotal) }}</span>
                    <span>{{ gpuMemoryPercent(gpu).toFixed(0) }}%<template v-if="gpu.temperature !== null"> · {{ gpu.temperature }}°C</template></span>
                  </div>
                  <UsageBar
                    :value="gpuMemoryPercent(gpu)"
                    :title="`显存占用 ${gpuMemoryPercent(gpu).toFixed(0)}%（${formatBytes(gpu.memoryUsed)} / ${formatBytes(gpu.memoryTotal)}）`"
                  />
                </div>
              </div>
              <p v-else class="client-block__empty"><TriangleAlert :size="13" />未收到 GPU 数据，client 未安装 nvidia-smi 或没有 NVIDIA GPU。</p>
            </section>

            <section class="client-block">
              <div class="client-block__title">
                <span><Gauge :size="13" />主机占用</span>
                <span v-if="client.system">内存 {{ formatBytes(client.system.memoryUsed) }} / {{ formatBytes(client.system.memoryTotal) }}</span>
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
                    <span>内存占用</span>
                    <strong>{{ percentLabel(systemMemoryPercent(client.system)) }}</strong>
                  </div>
                  <UsageBar :value="systemMemoryPercent(client.system)" :title="`内存占用 ${percentLabel(systemMemoryPercent(client.system))}`" />
                </div>
              </div>
              <p v-else class="client-block__empty"><TriangleAlert :size="13" />该 client 未上报 CPU / 内存：可能是旧版客户端，或当前平台不支持采集。</p>
            </section>

            <section class="client-block">
              <div class="client-block__title">
                <span><Layers :size="13" />资源与管线</span>
                <span>{{ client.resourceCount }} 个资源 · {{ client.pipelineCount }} 条管线</span>
              </div>
              <div v-if="client.resources.length" class="client-resource-list">
                <div v-for="resource in client.resources" :key="resource.id" class="client-resource">
                  <div class="client-resource__head">
                    <div class="client-resource__identity">
                      <strong>{{ resource.name }}</strong>
                      <span>{{ providerLabel(resource.provider) }} · <code>{{ resource.id }}</code><template v-if="resource.autoPipelines"> · 自动发现</template></span>
                    </div>
                    <StatusBadge :status="resourceStatus(resource)" :label="resourceStatusLabel(resource)" />
                  </div>
                  <div v-if="resource.pipelines.length" class="tag-list">
                    <span v-for="pipeline in resource.pipelines" :key="pipeline" class="tag">{{ pipeline }}</span>
                  </div>
                  <p v-else-if="resource.autoPipelines" class="client-resource__none">等待自动发现管线</p>
                  <p v-else class="client-resource__none">未声明管线</p>
                  <p v-if="resource.statusMessage" class="client-resource__message">{{ resource.statusMessage }}</p>
                </div>
              </div>
              <p v-else class="client-block__empty">该客户端没有声明资源，只上报心跳、GPU 与主机监控。</p>
            </section>

            <p class="client-card__agent" :title="client.agentUrl">agent {{ client.agentUrl || '未上报' }}</p>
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
        description="在目标机器运行 mahoujin-client --config mahoujin-client.json。配置里的 resources 声明资源与管线；只上报 GPU 的客户端也会显示在这里。"
        :icon="MonitorSmartphone"
      />
    </section>
  </div>
</template>
