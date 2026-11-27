<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowRight, HardDrive, ListTodo, MonitorSmartphone, RefreshCw, ServerOff } from 'lucide-vue-next'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import HostUnblockControl from '../components/HostUnblockControl.vue'
import LoadingState from '../components/LoadingState.vue'
import StatusBadge from '../components/StatusBadge.vue'
import UsageBar from '../components/UsageBar.vue'
import { useClientsStore } from '../stores/clients'
import { useJobsStore } from '../stores/jobs'
import { useNodesStore } from '../stores/nodes'
import { useSummaryStore } from '../stores/summary'
import type { GPUMetrics } from '../types'
import { jobStatusLabels, formatBytes, formatDate, shortId } from '../utils/format'

const summary = useSummaryStore()
const nodes = useNodesStore()
const jobs = useJobsStore()
const clients = useClientsStore()
const refreshing = ref(false)
let pollTimer: number | undefined

const stats = computed(() => {
  const data = summary.data
  return [
    { label: '客户端在线', value: data?.clients.online ?? 0, dot: 'green' },
    { label: '资源', value: data?.nodes.total ?? 0, dot: 'violet' },
    { label: '在线', value: data?.nodes.online ?? 0, dot: 'green' },
    { label: '离线', value: data?.nodes.offline ?? 0, dot: 'red' },
    { label: '忙碌', value: data?.nodes.busy ?? 0, dot: 'amber' },
    { label: '排队任务', value: data?.jobs.queued ?? 0, dot: 'blue' },
    { label: '运行任务', value: data?.jobs.running ?? 0, dot: 'violet' },
  ]
})

const runningJobs = computed(() => jobs.items.filter((job) => job.status === 'running'))
const recentJobs = computed(() => jobs.items.slice(0, 6))

function gpuUtilization(gpus: GPUMetrics[]): number | null {
  const values = gpus.map((gpu) => gpu.utilization).filter((value): value is number => value !== null)
  if (!values.length) return null
  return values.reduce((sum, value) => sum + value, 0) / values.length
}

function gpuMemory(gpus: GPUMetrics[]): string {
  const used = gpus.reduce((sum, gpu) => sum + gpu.memoryUsed, 0)
  const total = gpus.reduce((sum, gpu) => sum + gpu.memoryTotal, 0)
  return total > 0 ? `${formatBytes(used)} / ${formatBytes(total)}` : '未上报 GPU'
}

function gpuUtilizationLabel(gpus: GPUMetrics[]): string {
  const value = gpuUtilization(gpus)
  return value === null ? '—' : `${Math.round(value)}%`
}

const hosts = computed(() => {
  const groups = new Map<string, { hostId: string; nodes: typeof nodes.items; running: typeof jobs.items; blocked: boolean }>()
  for (const node of nodes.items) {
    const key = node.hostId || '未指定主机'
    if (!groups.has(key)) groups.set(key, { hostId: key, nodes: [], running: [], blocked: false })
    const group = groups.get(key)!
    group.nodes.push(node)
    if (node.blocked) group.blocked = true
  }
  for (const group of groups.values()) {
    const nodeIds = new Set(group.nodes.map((node) => node.id))
    group.running = runningJobs.value.filter((job) => job.hostId === group.hostId || (job.nodeId !== null && nodeIds.has(job.nodeId)))
  }
  return [...groups.values()].sort((a, b) => Number(b.blocked) - Number(a.blocked) || Number(Boolean(b.running.length)) - Number(Boolean(a.running.length)))
})

async function loadAll(silent = false) {
  if (!silent) refreshing.value = true
  await Promise.allSettled([summary.load(silent), clients.load(silent), nodes.load(), jobs.load(undefined, silent)])
  if (!silent) refreshing.value = false
}

onMounted(() => {
  void loadAll()
  pollTimer = window.setInterval(() => void loadAll(true), 30000)
})
onBeforeUnmount(() => window.clearInterval(pollTimer))
</script>

<template>
  <div class="page overview-page">
    <header class="page-head">
      <div>
        <h1>集群总览</h1>
        <p>资源、物理主机与任务流转的实时状态</p>
      </div>
      <div class="page-head__actions">
        <button class="icon-button" type="button" title="刷新数据" aria-label="刷新数据" :disabled="refreshing" @click="loadAll()">
          <RefreshCw :size="15" :class="{ spin: refreshing }" />
        </button>
        <RouterLink class="button button--primary button--small" :to="{ name: 'jobs' }">提交任务</RouterLink>
      </div>
    </header>

    <ErrorState v-if="summary.error && !summary.data" :message="summary.error" @retry="loadAll()" />
    <LoadingState v-if="summary.loading && !summary.data" label="正在汇总集群状态…" />

    <section v-if="nodes.items.some(node => node.blocked)" class="host-lock-banner" role="alert">
      <span><ServerOff :size="17" /></span>
      <div>
        <strong>主机锁定 / 需确认 GPU 空闲</strong>
        <p>{{ nodes.items.filter(node => node.blocked).length }} 个资源受远端任务停止状态影响，同 hostId 的任务已暂停派单。</p>
      </div>
    </section>

    <template v-if="summary.data">
      <section class="stat-strip" aria-label="集群统计">
        <div v-for="stat in stats" :key="stat.label" class="stat">
          <span class="stat__label"><span class="stat__dot" :class="`is-${stat.dot}`" />{{ stat.label }}</span>
          <strong class="stat__value">{{ stat.value }}</strong>
        </div>
      </section>

      <div class="overview-grid">
        <section class="panel">
          <header class="panel__header">
            <div><h3><HardDrive :size="15" />物理主机</h3><p>相同 hostId 的任务串行执行</p></div>
            <span class="panel__header-badge">{{ summary.data.hosts.busy }} / {{ summary.data.hosts.total }} 忙碌</span>
          </header>
          <ErrorState v-if="nodes.error" :message="nodes.error" @retry="nodes.load" />
          <div v-if="hosts.length" class="host-list">
            <article v-for="host in hosts" :key="host.hostId" class="host-row" :class="{ 'host-row--blocked': host.blocked }">
              <span class="host-row__icon"><HardDrive :size="15" /></span>
              <div class="host-row__identity">
                <strong>{{ host.hostId }}</strong>
                <span>{{ host.nodes.length }} 个资源 · {{ host.nodes.filter(n => n.health === 'online').length }} 在线</span>
              </div>
              <div class="host-row__nodes">
                <span v-for="node in host.nodes.slice(0, 4)" :key="node.id" class="host-node-dot" :class="`is-${node.health}`" :title="`${node.name} · ${node.health}`" />
                <span v-if="host.nodes.length > 4">+{{ host.nodes.length - 4 }}</span>
              </div>
              <div class="host-row__job">
                <template v-if="host.running.length">{{ host.running[0].pipeline }} · {{ shortId(host.running[0].id) }}</template>
                <template v-else>空闲</template>
              </div>
              <template v-if="host.blocked">
                <StatusBadge status="blocked" />
                <HostUnblockControl :host-id="host.hostId" compact />
              </template>
              <StatusBadge v-else-if="host.running.length" status="busy" />
            </article>
          </div>
          <EmptyState v-else-if="!nodes.loading && !nodes.error" title="还没有生成资源" description="启动配置了 resources 的 mahoujin-client 后，资源和主机状态会自动出现。" :icon="HardDrive" />
          <LoadingState v-else-if="nodes.loading" compact />
        </section>

        <section class="panel">
          <header class="panel__header">
            <div><h3><ListTodo :size="15" />最近任务</h3><p>最新提交的生成请求</p></div>
            <RouterLink class="text-link" :to="{ name: 'jobs' }">全部<ArrowRight :size="13" /></RouterLink>
          </header>
          <ErrorState v-if="jobs.error" :message="jobs.error" @retry="loadAll()" />
          <div v-if="recentJobs.length" class="recent-list">
            <RouterLink v-for="job in recentJobs" :key="job.id" class="recent-job" :to="{ name: 'jobs', query: { id: job.id } }">
              <div class="recent-job__main">
                <strong>{{ job.pipeline }}</strong>
                <span class="mono">{{ shortId(job.id) }} · {{ job.hostId || '等待调度' }}</span>
              </div>
              <StatusBadge :status="job.status" :label="jobStatusLabels[job.status]" />
              <span class="recent-job__time">{{ formatDate(job.createdAt) }}</span>
            </RouterLink>
          </div>
          <EmptyState v-else-if="!jobs.loading && !jobs.error" title="还没有生成任务" description="选择一条命名管线并提交 JSON input，开始第一次生成。" :icon="ListTodo">
            <RouterLink class="button button--primary button--small" :to="{ name: 'jobs' }">提交任务</RouterLink>
          </EmptyState>
          <LoadingState v-else-if="jobs.loading" compact />
        </section>
      </div>

      <section class="panel">
        <header class="panel__header">
          <div><h3><MonitorSmartphone :size="15" />客户端</h3><p>心跳、资源管线与 GPU 占用</p></div>
          <div class="panel__header-actions">
            <span class="panel__header-badge">{{ clients.onlineCount }} / {{ clients.items.length }} 在线</span>
            <RouterLink class="text-link" :to="{ name: 'clients' }">详情<ArrowRight :size="13" /></RouterLink>
          </div>
        </header>
        <ErrorState v-if="clients.error" :message="clients.error" @retry="clients.load()" />
        <div v-if="clients.items.length" class="overview-client-list">
          <RouterLink v-for="client in clients.items" :key="client.clientId" class="overview-client" :class="{ 'overview-client--offline': !client.online }" :to="{ name: 'clients' }">
            <span class="live-dot" :class="{ 'live-dot--error': !client.online }" />
            <div class="overview-client__identity">
              <strong>{{ client.clientId }}</strong>
              <span>主机 {{ client.hostId || '未指定' }} · {{ client.resourceCount }} 个资源 · {{ client.pipelineCount }} 条管线</span>
            </div>
            <div class="overview-client__gpu">
              <div class="overview-client__gpu-head">
                <span>{{ gpuMemory(client.gpus) }}</span>
                <strong>{{ gpuUtilizationLabel(client.gpus) }}</strong>
              </div>
              <UsageBar :value="gpuUtilization(client.gpus)" :title="`GPU 平均利用率 ${gpuUtilizationLabel(client.gpus)}`" />
            </div>
            <StatusBadge :status="client.online ? 'online' : 'offline'" :label="client.online ? '在线' : '离线'" />
          </RouterLink>
        </div>
        <EmptyState v-else-if="!clients.loading && !clients.error" title="还没有客户端连接" description="运行 mahoujin-client --config mahoujin-client.json 后，这里会显示在线数、资源管线和 GPU 占用。" :icon="MonitorSmartphone" />
        <LoadingState v-else-if="clients.loading" compact />
      </section>
    </template>
  </div>
</template>
