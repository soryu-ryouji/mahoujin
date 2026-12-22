<script setup lang="ts">
import { computed } from 'vue'
import { Activity, Cpu, Gauge, Layers, Monitor, Package, Thermometer, Trash2, TriangleAlert } from 'lucide-vue-next'
import type { ClientInfo, ClientResourceStatus } from '../types'
import { formatDate, formatTime } from '../utils/format'
import { resourceAvailable, resourceDescription } from '../utils/resourceStatus'
import ClientVersion from './ClientVersion.vue'
import StatusBadge from './StatusBadge.vue'
import UsageBar from './UsageBar.vue'

const props = defineProps<{ client: ClientInfo; address: string }>()
defineEmits<{ manage: []; remove: [] }>()

const deploymentStatus = computed(() => {
  const plan = props.client.deployment
  if (!plan || plan.state === 'complete' || plan.state === 'cancelled') return ''
  if (plan.state === 'failed') return '部署失败'
  if (!props.client.online) return '等待上线'
  if (plan.state === 'downloading' && plan.total) return `下载中 ${Math.floor(plan.done / plan.total * 100)}%`
  if (plan.state === 'verifying') return '校验中'
  if (plan.state === 'draining') return '等待任务结束'
  if (plan.state === 'activating') return '启用中'
  return '部署中'
})

const averageGPU = computed(() => {
  const values = props.client.gpus.map(gpu => gpu.utilization).filter((value): value is number => value !== null)
  return values.length ? `${Math.round(values.reduce((sum, value) => sum + value, 0) / values.length)}%` : '—'
})

function resourceStatus(resource: ClientResourceStatus) {
  if (!props.client.online) return { status: 'disabled', label: '客户端离线' } as const
  if (!resource.enabled) return { status: 'disabled' } as const
  if (resource.blocked) return { status: 'blocked' } as const
  if (resource.busy) return { status: 'busy', label: resource.runningPipeline ? `执行 ${resource.runningPipeline}` : '占用中' } as const
  return { status: resource.health, label: resource.health === 'online' ? '健康' : undefined }
}

const heartbeat = computed(() => {
  const { lastHeartbeat, online } = props.client
  if (!lastHeartbeat) return ''
  return online ? formatTime(lastHeartbeat) : formatDate(lastHeartbeat, true)
})
</script>

<template>
  <article class="client-card panel" :class="{ 'client-card--offline': !client.online }" :aria-label="`${client.clientId} · ${client.hostId || '未指定主机'}`">
    <header class="client-card__head">
      <span class="client-card__icon"><Monitor :size="21" /></span>
      <div class="identity">
        <div class="identity__title">
          <h2>{{ client.clientId }}</h2>
          <StatusBadge :status="client.online ? 'online' : 'offline'" />
          <StatusBadge v-if="client.runningJobs" status="busy" :label="`${client.runningJobs} 个任务`" />
        </div>
        <span class="address">{{ address }}</span>
      </div>
      <button v-if="client.sync || client.deployment" type="button" class="button button--small manage-client" aria-haspopup="dialog"
        :aria-label="`部署管理 · ${client.clientId}`" @click="$emit('manage')">
        <Package :size="16" />部署管理
      </button>
      <button v-if="!client.online" type="button" class="icon-button icon-button--danger delete-client" title="删除离线客户端" aria-haspopup="dialog"
        :aria-label="`删除离线客户端 · ${client.clientId}`" @click="$emit('remove')">
        <Trash2 :size="16" />
      </button>
    </header>
    <div v-if="deploymentStatus" class="deployment-state" :class="{ failed: client.deployment?.state === 'failed' }">
      <Package :size="14" />{{ deploymentStatus }}
      <progress v-if="client.online && client.deployment?.state === 'downloading' && client.deployment.total"
        :value="client.deployment.done" :max="client.deployment.total" aria-label="部署下载进度" />
    </div>
    <div v-if="!client.online" class="offline-note" title="仅监控的客户端离线约 5 分钟后自动移除；有部署记录的客户端需要手动删除。">
      已暂停派单，以下为最近一次上报的数据。
    </div>

    <div class="hardware">
      <section class="block">
        <div v-if="client.gpus.length > 1" class="block-title">
          <h3><Cpu :size="16" />GPU · {{ client.gpus.length }} 张</h3>
          <span>平均利用率 {{ averageGPU }}</span>
        </div>
        <div v-for="gpu in client.gpus" :key="gpu.index" class="block">
          <div class="block-title">
            <h3><Cpu v-if="client.gpus.length === 1" :size="16" /><template v-else>GPU {{ gpu.index }} · </template>{{ gpu.name || 'GPU' }}</h3>
            <span v-if="gpu.temperature !== null"><Thermometer :size="14" />{{ gpu.temperature }}°C</span>
          </div>
          <div class="meters">
            <UsageBar label="GPU 利用率" :value="gpu.utilization" />
            <UsageBar label="显存" :value="gpu.memoryUsed" :total="gpu.memoryTotal" />
          </div>
        </div>
        <p v-if="!client.gpus.length" class="empty-note"><TriangleAlert :size="15" />未收到 GPU 数据，请检查 NVIDIA 显卡和 nvidia-smi。</p>
      </section>
      <section class="block">
        <div class="block-title">
          <h3><Gauge :size="16" />主机负载<template v-if="client.hostId && client.hostId !== client.clientId"> · {{ client.hostId }}</template></h3>
          <span v-if="heartbeat" :title="formatDate(client.lastHeartbeat, true)"><Activity :size="14" />最后心跳 {{ heartbeat }}</span>
        </div>
        <div v-if="client.system" class="meters">
          <UsageBar label="CPU 使用率" :value="client.system.cpuUtilization" />
          <UsageBar label="内存" :value="client.system.memoryUsed" :total="client.system.memoryTotal" />
        </div>
        <p v-else class="empty-note">暂无 CPU 和内存数据。</p>
      </section>
    </div>

    <section class="block inventory">
      <div class="block-title">
        <h3><Layers :size="16" />资源与管线</h3>
        <span>{{ client.resourceCount }} 个资源 · {{ client.pipelineCount }} 条管线</span>
      </div>
      <div v-if="client.resources.length" class="resources">
        <div v-for="resource in client.resources" :key="resource.id" class="client-resource">
          <div class="resource-heading">
            <div>
              <strong :title="resource.id">{{ resource.name }}</strong> {{ resourceDescription(resource) }}
              <template v-if="resource.capability.target === 'slots'"> · 槽位 {{ resource.inUse }}/{{ resource.capacity }}</template>
            </div>
            <StatusBadge v-bind="resourceStatus(resource)" />
          </div>
          <div v-if="resource.pipelines.length" class="tag-list" :class="{ 'tag-list--muted': !client.online || !resourceAvailable(resource) }">
            <span v-for="pipeline in resource.pipelines" :key="pipeline" class="tag">{{ pipeline }}</span>
          </div>
          <p v-else class="empty-note">等待中心分配或验证</p>
          <details v-if="resource.statusMessage && !resourceAvailable(resource)">
            <summary>状态详情</summary>
            {{ resource.statusMessage }}
          </details>
        </div>
      </div>
      <p v-else class="empty-note">尚未同步执行配置，请检查服务器的 runtime_file 和客户端日志。</p>
    </section>
    <ClientVersion v-if="client.software" :software="client.software" :latest="client.latestVersion" :online="client.online" />
  </article>
</template>

<style scoped>
.client-card { --card-padding: 20px; min-width: 0; display: flex; flex-direction: column; container-type: inline-size; overflow-wrap: anywhere; }
.client-card__head { display: flex; align-items: center; gap: 12px; padding: 16px var(--card-padding); border-bottom: 1px solid var(--border-soft); }
.client-card__icon { flex: none; display: grid; place-items: center; width: 42px; height: 42px; color: var(--accent); background: var(--accent-soft); border-radius: 11px; }
.identity { min-width: 0; flex: 1; }
.identity__title { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; }
h2 { font-size: 16px; line-height: 1.45; font-weight: 650; }
.address { font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }
.manage-client { color: var(--accent-strong); background: var(--accent-soft); border-color: #daddff; }
.manage-client:hover { background: #e3e6ff; border-color: #b9c1ff; }
.delete-client { flex-shrink: 0; }
.deployment-state, .offline-note { display: flex; align-items: center; gap: 8px; padding: 9px var(--card-padding); font-size: 12px; color: var(--accent-strong); background: var(--accent-soft); }
.deployment-state.failed { color: var(--red); background: var(--red-soft); }
.deployment-state progress { flex: 1; min-width: 0; height: 6px; accent-color: var(--accent); }
.offline-note { color: var(--amber); background: var(--amber-soft); }
.client-card--offline .client-card__icon { color: var(--muted); background: var(--surface-2); }
.client-card--offline .hardware { filter: grayscale(1); }
.hardware, .inventory { padding: 18px var(--card-padding); }
.hardware { display: grid; gap: 20px 32px; }
.block { min-width: 0; display: flex; flex-direction: column; gap: 11px; }
.block-title, h3, .block-title span { display: flex; align-items: center; }
.block-title { justify-content: space-between; flex-wrap: wrap; gap: 5px 12px; color: var(--muted); font-size: 12px; }
h3 { gap: 7px; color: var(--text); font-size: 14px; font-weight: 600; }
h3 svg { color: var(--accent); }
.block-title span { gap: 4px; font-variant-numeric: tabular-nums; }
.meters { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px 24px; }
.empty-note { display: flex; gap: 6px; color: var(--muted); font-size: 12px; }
.empty-note svg { margin-top: 2px; color: var(--amber); }
.inventory { border-top: 1px solid var(--border-soft); }
.resources { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 420px), 1fr)); gap: 16px; }
.client-resource { min-width: 0; display: flex; flex-direction: column; gap: 9px; font-size: 12px; color: var(--muted); }
.resource-heading { display: flex; align-items: center; gap: 6px 10px; flex-wrap: wrap; justify-content: space-between; }
.resource-heading strong { font-size: 13px; font-weight: 600; color: var(--text-2); margin-right: 6px; }
.resource-heading .status-badge, .tag { white-space: normal; max-width: 100%; }
.tag-list { gap: 6px; }
.tag { font-size: 12px; }
@container (min-width: 840px) {
  .hardware { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@container (max-width: 510px) {
  .hardware, .inventory, .client-card__head { padding: 14px; }
  .offline-note, .deployment-state { padding-inline: 14px; }
  .client-card__head { gap: 8px; }
  .client-card__icon { width: 36px; height: 36px; }
  .manage-client { min-height: 36px; padding-inline: 9px; }
  .meters { grid-template-columns: minmax(0, 1fr); }
  .hardware { row-gap: 16px; }
}
@container (max-width: 390px) {
  .client-card__icon { display: none; }
  .identity__title { column-gap: 5px; }
}
</style>
