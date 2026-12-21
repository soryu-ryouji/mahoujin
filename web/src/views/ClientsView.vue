<script setup lang="ts">
import { computed, ref } from 'vue'
import { Cpu, Gauge, Layers, MonitorSmartphone, Search, TriangleAlert } from 'lucide-vue-next'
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
import { formatBytes, providerLabels } from '../utils/format'

type ResourceBadge = 'busy' | 'disabled' | 'blocked' | NodeHealth

const clients = useClientsStore()
const search = ref('')
const onlineOnly = ref(false)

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

const offlineHint = '离线客户端的资源不会派单；超过 5 分钟未上报会从列表移除。'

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

useResourcePolling(clients.load)
</script>

<template>
  <div class="clients-page page">
    <section v-if="clients.items.length && !clients.onlineCount" class="inline-alert inline-alert--warning" role="status">
      <TriangleAlert :size="16" />
      <span>所有客户端均离线，资源已停止派单；恢复心跳后会自动继续。</span>
    </section>

    <section v-if="clients.catalog.profile || clients.catalog.offers.length || clients.catalog.pending?.length" class="panel" aria-label="中心缓存">
      <div v-if="clients.catalog.profile" class="filter-bar">
        <strong>Server 执行配置 · {{ clients.catalog.profile.name }}</strong>
        <span class="tag">{{ clients.catalog.profile.provider }} :{{ clients.catalog.profile.port }}</span>
        <span class="tag">{{ clients.catalog.profile.kinds.join(' / ') }}</span>
        <span class="tag">{{ clients.catalog.signsCode ? '已启用代码签名' : '未配置代码签名' }}</span>
        <span class="tag">{{ clients.catalog.profile.allowFileUpload ? '允许文件上传' : '禁止文件上传' }}</span>
      </div>
      <div class="filter-bar">
        <strong>Server 资源缓存 · 已就绪 {{ clients.catalog.offers.length }}</strong>
        <span v-for="m in clients.catalog.offers" :key="m.id" class="tag">{{ m.name }} · {{ m.version }}</span>
      </div>
      <p v-for="info in clients.catalog.pending" :key="info" class="client-block__empty">{{ info }}</p>
    </section>

    <section class="panel">
      <div class="filter-bar">
        <div class="search-input">
          <Search :size="17" />
          <input v-model="search" type="search" placeholder="搜索客户端、版本、平台、资源或管线…" aria-label="搜索客户端" />
        </div>
        <div class="filter-bar__right">
          <label class="filter-check"><input v-model="onlineOnly" type="checkbox" />仅在线</label>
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
            </div>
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
            <ClientBundles v-if="client.sync || client.deployment" :client="client" :catalog="clients.catalog" @refresh="clients.load(true)" />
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
                      <span>{{ resource.capability.label || providerLabel(resource.provider) }} · <code>{{ resource.id }}</code> · {{ resource.capability.kinds.join(' / ') }}<template v-if="resource.capability.target === 'slots'"> · 槽位 {{ resource.inUse }}/{{ resource.capacity }}</template></span>
                    </div>
                    <StatusBadge v-if="client.online" :status="resourceStatus(resource)" :label="resourceStatusLabel(resource)" />
                    <StatusBadge v-else status="disabled" label="客户端离线" />
                  </div>
                  <div v-if="resource.pipelines.length" class="tag-list" :class="{ 'tag-list--muted': !client.online || !resourceAvailable(resource) }">
                    <span v-for="pipeline in resource.pipelines" :key="pipeline" class="tag">{{ pipeline }}</span>
                  </div>
                  <p v-else class="client-resource__none">等待中心分配或验证</p>
                  <p v-if="resource.statusMessage" class="client-resource__message">{{ resource.statusMessage }}</p>
                </div>
              </div>
              <p v-else class="client-block__empty">正在监控，尚未同步执行配置。请检查中心目录与同步密钥。</p>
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
  </div>
</template>
