<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import {
  Activity,
  ArrowRight,
  Box,
  CircleCheckBig,
  CircleX,
  Clock3,
  Cpu,
  HardDrive,
  Image,
  ListTodo,
  Plus,
  RefreshCw,
  Server,
  ServerOff,
  Sparkles,
  Workflow,
  Zap,
} from 'lucide-vue-next'
import BrandMark from '../components/BrandMark.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import HostUnblockControl from '../components/HostUnblockControl.vue'
import LoadingState from '../components/LoadingState.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { useJobsStore } from '../stores/jobs'
import { useNodesStore } from '../stores/nodes'
import { useSummaryStore } from '../stores/summary'
import { formatDate, jobStatusLabels, kindLabels, shortId } from '../utils/format'

const summary = useSummaryStore()
const nodes = useNodesStore()
const jobs = useJobsStore()
const refreshing = ref(false)
let pollTimer: number | undefined

const nodeStats = computed(() => [
  { label: '节点总数', value: summary.data?.nodes.total ?? 0, icon: Server, tone: 'violet' },
  { label: '在线节点', value: summary.data?.nodes.online ?? 0, icon: Activity, tone: 'green' },
  { label: '离线节点', value: summary.data?.nodes.offline ?? 0, icon: ServerOff, tone: 'red' },
  { label: '忙碌节点', value: summary.data?.nodes.busy ?? 0, icon: Cpu, tone: 'amber' },
])

const jobStats = computed(() => [
  { label: '排队任务', value: summary.data?.jobs.queued ?? 0, icon: Clock3, tone: 'blue' },
  { label: '运行任务', value: summary.data?.jobs.running ?? 0, icon: Zap, tone: 'violet' },
  { label: '累计完成', value: summary.data?.jobs.succeeded ?? 0, icon: CircleCheckBig, tone: 'green' },
  { label: '失败 / 取消', value: (summary.data?.jobs.failed ?? 0) + (summary.data?.jobs.cancelled ?? 0), icon: CircleX, tone: 'red' },
])

const runningJobs = computed(() => jobs.items.filter((job) => job.status === 'running'))
const recentJobs = computed(() => jobs.items.slice(0, 6))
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

const donutStyle = computed(() => {
  const data = summary.data?.nodes
  if (!data?.total) return { background: 'var(--surface-3)' }
  const busyCount = Math.min(data.busy, data.online)
  const idle = ((data.online - busyCount) / data.total) * 360
  const busy = (busyCount / data.total) * 360
  const offlineStart = idle + busy
  const offlineEnd = Math.min(offlineStart + (data.offline / data.total) * 360, 360)
  return { background: `conic-gradient(var(--green) 0deg ${idle}deg, var(--amber) ${idle}deg ${offlineStart}deg, var(--red) ${offlineStart}deg ${offlineEnd}deg, var(--surface-3) ${offlineEnd}deg 360deg)` }
})

async function loadAll(silent = false) {
  if (!silent) refreshing.value = true
  await Promise.allSettled([
    summary.load(silent),
    nodes.load(),
    jobs.load(undefined, silent),
  ])
  if (!silent) refreshing.value = false
}

onMounted(() => {
  void loadAll()
  pollTimer = window.setInterval(() => void loadAll(true), 30000)
})
onBeforeUnmount(() => window.clearInterval(pollTimer))
</script>

<template>
  <div class="overview-page">
    <section class="welcome-banner">
      <div class="welcome-banner__content">
        <span class="eyebrow"><Sparkles :size="14" />MAHOUJIN ORCHESTRATION</span>
        <h2>生成集群，<em>此刻有序。</em></h2>
        <p>从节点健康到任务产物，在一个控制台中掌握完整生成链路。</p>
        <div class="welcome-banner__actions">
          <RouterLink class="button button--primary" :to="{ name: 'jobs' }"><Plus :size="17" />提交生成任务</RouterLink>
          <RouterLink class="button button--secondary" :to="{ name: 'pipelines' }"><Workflow :size="17" />管理管线</RouterLink>
        </div>
      </div>
      <div class="welcome-banner__visual" aria-hidden="true"><div class="banner-grid" /><BrandMark /></div>
      <button class="icon-button welcome-banner__refresh" type="button" title="刷新数据" aria-label="刷新数据" :disabled="refreshing" @click="loadAll()">
        <RefreshCw :size="18" :class="{ spin: refreshing }" />
      </button>
    </section>

    <ErrorState v-if="summary.error && !summary.data" :message="summary.error" @retry="loadAll()" />
    <LoadingState v-if="summary.loading && !summary.data" label="正在汇总集群状态…" />

    <section v-if="nodes.items.some(node => node.blocked)" class="host-lock-banner" role="alert">
      <span><ServerOff :size="20" /></span><div><strong>主机锁定 / 需确认 GPU 空闲</strong><p>{{ nodes.items.filter(node => node.blocked).length }} 个节点受远端任务停止状态未确认影响，同 hostId 节点已暂停派单。</p></div>
    </section>

    <template v-if="summary.data">
      <section class="metric-section">
        <div class="section-heading"><div><h3>节点状态</h3><p>计算资源的实时可用情况</p></div><RouterLink :to="{ name: 'nodes' }" class="text-link">查看节点<ArrowRight :size="14" /></RouterLink></div>
        <div class="metric-grid">
          <article v-for="stat in nodeStats" :key="stat.label" class="metric-card">
            <div class="metric-card__icon" :class="`tone-${stat.tone}`"><component :is="stat.icon" :size="21" /></div>
            <div class="metric-card__value">{{ stat.value }}</div>
            <div class="metric-card__label">{{ stat.label }}</div>
            <div class="metric-card__line" :class="`bg-${stat.tone}`" />
          </article>
        </div>
      </section>

      <section class="metric-section">
        <div class="section-heading"><div><h3>任务流转</h3><p>集群任务的生命周期统计</p></div><RouterLink :to="{ name: 'jobs' }" class="text-link">任务中心<ArrowRight :size="14" /></RouterLink></div>
        <div class="metric-grid">
          <article v-for="stat in jobStats" :key="stat.label" class="metric-card">
            <div class="metric-card__icon" :class="`tone-${stat.tone}`"><component :is="stat.icon" :size="21" /></div>
            <div class="metric-card__value">{{ stat.value }}</div>
            <div class="metric-card__label">{{ stat.label }}</div>
            <div class="metric-card__line" :class="`bg-${stat.tone}`" />
          </article>
        </div>
      </section>
    </template>

    <div class="overview-columns">
      <section class="panel host-panel">
        <div class="panel__header">
          <div><h3><HardDrive :size="18" />物理主机互斥</h3><p>相同 hostId 的生成任务串行执行</p></div>
          <span class="panel__header-badge">{{ summary.data?.hosts.busy ?? 0 }} / {{ summary.data?.hosts.total ?? hosts.length }} 忙碌</span>
        </div>
        <ErrorState v-if="nodes.error" :message="nodes.error" @retry="nodes.load" />
        <div v-if="hosts.length" class="host-list">
          <article v-for="host in hosts" :key="host.hostId" class="host-row" :class="{ 'host-row--blocked': host.blocked }">
            <div class="host-row__icon"><HardDrive :size="20" /></div>
            <div class="host-row__identity"><strong>{{ host.hostId }}</strong><span>{{ host.nodes.length }} 个节点 · {{ host.nodes.filter(n => n.health === 'online').length }} 在线</span></div>
            <div class="host-row__nodes">
              <span v-for="node in host.nodes.slice(0, 3)" :key="node.id" :title="node.name" class="host-node-dot" :class="`is-${node.health}`" />
              <span v-if="host.nodes.length > 3">+{{ host.nodes.length - 3 }}</span>
            </div>
            <div v-if="host.blocked" class="host-row__lock"><strong>主机锁定</strong><span>需确认 GPU 空闲</span></div>
            <div v-else class="host-row__job">
              <span v-if="host.running.length">{{ host.running[0].pipeline }} · {{ shortId(host.running[0].id) }}</span>
              <span v-else>等待任务分配</span>
            </div>
            <template v-if="host.blocked"><StatusBadge status="blocked" /><HostUnblockControl :host-id="host.hostId" compact /></template>
            <StatusBadge v-else :status="host.running.length ? 'busy' : 'idle'" />
          </article>
        </div>
        <EmptyState v-else-if="!nodes.loading && !nodes.error" title="尚未发现物理主机" description="启动 mahoujin-client 并配置 resources 后，资源与主机互斥状态会自动出现。" :icon="HardDrive">
          <RouterLink class="button button--secondary button--small" :to="{ name: 'nodes' }">查看资源</RouterLink>
        </EmptyState>
        <LoadingState v-else-if="nodes.loading" compact />
      </section>

      <section class="panel health-panel">
        <div class="panel__header"><div><h3><Box :size="18" />资源概况</h3><p>节点与主机容量一览</p></div></div>
        <div class="resource-donut-wrap">
          <div class="resource-donut" :style="donutStyle"><div><strong>{{ summary.data?.nodes.total ?? 0 }}</strong><span>节点总数</span></div></div>
          <div class="resource-legend">
            <div><span class="legend-dot bg-green" /><span>空闲在线</span><strong>{{ Math.max((summary.data?.nodes.online ?? 0) - (summary.data?.nodes.busy ?? 0), 0) }}</strong></div>
            <div><span class="legend-dot bg-amber" /><span>忙碌</span><strong>{{ summary.data?.nodes.busy ?? 0 }}</strong></div>
            <div><span class="legend-dot bg-red" /><span>离线</span><strong>{{ summary.data?.nodes.offline ?? 0 }}</strong></div>
          </div>
        </div>
        <div class="resource-footer"><span>物理主机</span><strong>{{ summary.data?.hosts.total ?? 0 }}</strong><span class="resource-footer__divider" /><span>可用节点</span><strong>{{ Math.max((summary.data?.nodes.online ?? 0) - (summary.data?.nodes.busy ?? 0), 0) }}</strong></div>
      </section>
    </div>

    <section class="panel recent-jobs">
      <div class="panel__header"><div><h3><ListTodo :size="18" />最近任务</h3><p>最新提交的生成请求</p></div><RouterLink class="text-link" :to="{ name: 'jobs' }">全部任务<ArrowRight :size="14" /></RouterLink></div>
      <ErrorState v-if="jobs.error" :message="jobs.error" @retry="loadAll()" />
      <div v-if="recentJobs.length" class="responsive-table-wrap">
        <table class="data-table responsive-table">
          <thead><tr><th>任务</th><th>管线</th><th>状态</th><th>节点 / 主机</th><th>产物</th><th>创建时间</th></tr></thead>
          <tbody><tr v-for="job in recentJobs" :key="job.id">
            <td data-label="任务"><RouterLink class="job-id-link" :to="{ name: 'jobs', query: { id: job.id } }">{{ shortId(job.id) }}</RouterLink></td>
            <td data-label="管线"><div class="pipeline-cell"><span class="pipeline-cell__icon"><Image v-if="job.kind === 'image'" :size="16" /><Activity v-else :size="16" /></span><div><strong>{{ job.pipeline }}</strong><span>{{ kindLabels[job.kind] }}</span></div></div></td>
            <td data-label="状态"><StatusBadge :status="job.status" :label="jobStatusLabels[job.status]" /></td>
            <td data-label="节点 / 主机"><span class="mono subtle">{{ shortId(job.nodeId) }} / {{ job.hostId || '—' }}</span></td>
            <td data-label="产物">{{ job.artifacts.length }} 个文件</td>
            <td data-label="创建时间">{{ formatDate(job.createdAt) }}</td>
          </tr></tbody>
        </table>
      </div>
      <EmptyState v-else-if="!jobs.loading && !jobs.error" title="还没有生成任务" description="选择一条命名管线并提交 JSON 输入，开始第一次生成。" :icon="ListTodo">
        <RouterLink class="button button--primary button--small" :to="{ name: 'jobs' }"><Plus :size="15" />提交任务</RouterLink>
      </EmptyState>
      <LoadingState v-else-if="jobs.loading" compact />
    </section>
  </div>
</template>
