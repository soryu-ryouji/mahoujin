<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Activity, Cpu, Database, FileJson, Info, Layers, RefreshCw, Server, TriangleAlert } from 'lucide-vue-next'
import AppModal from './AppModal.vue'
import ErrorState from './ErrorState.vue'
import LoadingState from './LoadingState.vue'
import StatusBadge from './StatusBadge.vue'
import { nodesApi } from '../api'
import { useNodesStore } from '../stores/nodes'
import { resourceAvailable } from '../utils/resourceStatus'
import type { ClusterNode, NodeDiscoveryResponse } from '../types'
import { errorMessage, formatBytes, formatDate, nodeHealthLabels } from '../utils/format'

const props = defineProps<{ open: boolean; node: ClusterNode | null }>()
const emit = defineEmits<{ close: [] }>()
const nodes = useNodesStore()
const discovery = ref<NodeDiscoveryResponse | null>(null)
const monitor = ref<NodeDiscoveryResponse['monitor']>(null)
const loading = ref(false)
const error = ref('')
let pollTimer: ReturnType<typeof setInterval> | undefined
let requestSerial = 0

const currentNode = computed(() => {
  if (!props.node) return null
  return nodes.items.find((item) => item.id === props.node?.id) ?? props.node
})

const pipelineTags = computed(() => {
  const node = currentNode.value
  if (!node) return []
  const manual = new Set(node.manualPipelines ?? [])
  const discovered = new Set(node.discoveredPipelines ?? [])
  return node.pipelines.map((name) => ({ name, auto: !manual.has(name) && discovered.has(name) }))
})

const canDiscover = computed(() => currentNode.value?.enabled && currentNode.value.capability.discovery)

const workflowStatusLabels: Record<string, string> = {
  imported: '已导入', updated: '已更新', existing: '已同步', conflict: '名称冲突', unsupported: '不可执行', pending: '待导入',
}

function usedBytes(total: number, free: number): number {
  return Math.max(0, total - free)
}

function usagePercent(used: number, total: number): number {
  return total > 0 ? Math.min(100, Math.max(0, used / total * 100)) : 0
}

function stopPolling() {
  if (pollTimer) clearInterval(pollTimer)
  pollTimer = undefined
}

async function refreshMonitor() {
  if (!props.open || !props.node) return
  try {
    const response = await nodesApi.monitor(props.node.id)
    monitor.value = response.monitor
  } catch {
    // 保留最后一次监控数据，资源同步错误由主请求展示。
  }
}

async function discover() {
  if (!props.node || !canDiscover.value) return
  const serial = ++requestSerial
  loading.value = true
  error.value = ''
  discovery.value = null
  try {
    const result = await nodes.discover(props.node.id)
    if (serial !== requestSerial) return
    discovery.value = result
    monitor.value = result.monitor
    stopPolling()
    pollTimer = setInterval(() => void refreshMonitor(), 5000)
  } catch (cause) {
    if (serial === requestSerial) error.value = errorMessage(cause)
  } finally {
    if (serial === requestSerial) loading.value = false
  }
}

watch(
  () => [props.open, props.node?.id] as const,
  ([open]) => {
    stopPolling()
    requestSerial++
    discovery.value = null
    monitor.value = null
    error.value = ''
    loading.value = false
    if (open) void discover()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  requestSerial++
  stopPolling()
})
</script>

<template>
  <AppModal :open="open" :title="currentNode?.name ?? '节点详情'" :description="currentNode ? `${currentNode.clientId} · ${currentNode.resourceId}` : ''" width="large" @close="emit('close')">
    <div v-if="currentNode" class="node-details">
      <div class="detail-summary">
        <StatusBadge :status="currentNode.health" :label="nodeHealthLabels[currentNode.health]" />
        <span>{{ currentNode.id }}</span>
        <span v-if="discovery">导入 {{ discovery.imported }} · 更新 {{ discovery.updated }} · 未变化 {{ discovery.existing }}</span>
      </div>
      <div class="environment-line">
        <span>{{ currentNode.capability.label }} · {{ currentNode.capability.kinds.join(' / ') }}</span>
        <span>{{ currentNode.capability.target === 'slots' ? '按槽位并发' : '主机独占' }}</span>
        <span>文件上传 {{ currentNode.capability.fileUpload ? '开' : '关' }}</span>
      </div>
      <div v-if="currentNode.publicationConflicts?.length" class="inline-alert inline-alert--warning">
        <TriangleAlert :size="16" />{{ currentNode.publicationConflicts.join('、') }} 与已发布内容冲突。此资源暂不接收这些管线的任务。
      </div>
      <LoadingState v-if="loading" label="正在读取节点资源并同步 API Format 管线…" class="loading-state--compact" />
      <ErrorState v-else-if="error" :message="error" @retry="discover" />

      <section v-else-if="!canDiscover" class="detail-section">
        <div class="detail-section__heading"><h3><Server :size="16" />Client 执行资源</h3><span>占用 {{ currentNode.inUse }} / {{ currentNode.capacity }}</span></div>
        <p class="subtle">Client 未开放自动发现。占用数包含运行中和上游状态未确认的任务。</p>
        <div class="tag-list" :class="{ 'tag-list--muted': !resourceAvailable(currentNode) }"><span v-for="name in currentNode.pipelines" :key="name" class="tag">{{ name }}</span></div>
      </section>
      <template v-else-if="discovery">
        <section class="detail-section">
          <div class="detail-section__heading"><h3><Server :size="16" />资源来源</h3><span>由 mahoujin-client 上报</span></div>
          <div class="environment-line">
            <span>client {{ currentNode.clientId || '—' }}</span>
            <span>资源 {{ currentNode.resourceId || '—' }}</span>
            <span>执行地址 {{ currentNode.workerUrl || '—' }}</span>
            <span>自动发现 {{ currentNode.autoPipelines ? '开' : '关' }}</span>
            <span>最后发现 {{ formatDate(currentNode.lastDiscoveredAt, true) }}</span>
            <span>最后心跳 {{ formatDate(currentNode.lastHeartbeatAt, true) }}</span>
          </div>
          <p class="subtle">Client 从本地服务发现可执行工作流并发布管线。</p>
          <div v-if="currentNode.discoveryError" class="inline-alert inline-alert--warning"><TriangleAlert :size="16" />{{ currentNode.discoveryError }}</div>
        </section>

        <section class="detail-section">
          <div class="detail-section__heading"><h3><Activity :size="16" />mahoujin-client 实时监控</h3><span v-if="monitor">接收于 {{ formatDate(monitor.receivedAt, true) }}</span></div>
          <div v-if="monitor" class="monitor-content">
            <div v-if="monitor.stale" class="inline-alert inline-alert--warning"><TriangleAlert :size="16" />监控数据已超过 15 秒未更新，请检查 mahoujin-client。</div>
            <div v-if="monitor.gpus.length" class="hardware-grid">
              <article v-for="gpu in monitor.gpus" :key="gpu.index" class="hardware-card">
                <div class="hardware-card__title"><Cpu :size="17" /><div><strong>GPU {{ gpu.index }}</strong><span>{{ gpu.name }}</span></div></div>
                <div class="hardware-metrics">
                  <div><span>核心利用率</span><strong>{{ gpu.utilization === null ? '暂无数据' : `${gpu.utilization}%` }}</strong></div>
                  <div><span>温度</span><strong>{{ gpu.temperature === null ? '—' : `${gpu.temperature}°C` }}</strong></div>
                </div>
                <div class="memory-line"><span>显存 {{ formatBytes(gpu.memoryUsed) }} / {{ formatBytes(gpu.memoryTotal) }}</span><strong>{{ usagePercent(gpu.memoryUsed, gpu.memoryTotal).toFixed(1) }}%</strong></div>
                <div class="progress"><span class="progress__bar" :style="{ width: `${usagePercent(gpu.memoryUsed, gpu.memoryTotal)}%` }" /></div>
                <small>可用 {{ formatBytes(gpu.memoryFree) }}</small>
              </article>
            </div>
            <p v-else class="subtle">client 已连接，但没有上报 NVIDIA GPU。</p>
          </div>
          <div v-else class="inline-alert"><Info :size="16" />尚未收到该 hostId 的 client 心跳。运行 mahoujin-client 后可查看真实 GPU 核心利用率和整卡显存。</div>
        </section>

        <section v-if="discovery.system" class="detail-section">
          <div class="detail-section__heading"><h3><Cpu :size="16" />ComfyUI 硬件与运行环境</h3><span>采集于 {{ formatDate(discovery.system.collectedAt, true) }}</span></div>
          <div v-if="discovery.system.devices.length" class="hardware-grid">
            <article v-for="device in discovery.system.devices" :key="`${device.type}-${device.index}`" class="hardware-card">
              <div class="hardware-card__title"><Cpu :size="17" /><div><strong>{{ device.type }}:{{ device.index }}</strong><span>{{ device.name }}</span></div></div>
              <div class="hardware-metrics">
                <div><span>核心利用率</span><strong>{{ device.gpuUtilization === null ? '暂无数据' : `${device.gpuUtilization}%` }}</strong></div>
                <div><span>系统内存可用</span><strong>{{ formatBytes(discovery.system.system.ramFree) }}</strong></div>
              </div>
              <div class="memory-line"><span>显存 {{ formatBytes(usedBytes(device.vramTotal, device.vramFree)) }} / {{ formatBytes(device.vramTotal) }}</span><strong>{{ usagePercent(usedBytes(device.vramTotal, device.vramFree), device.vramTotal).toFixed(1) }}%</strong></div>
              <div class="progress"><span class="progress__bar" :style="{ width: `${usagePercent(usedBytes(device.vramTotal, device.vramFree), device.vramTotal)}%` }" /></div>
              <small>PyTorch {{ formatBytes(usedBytes(device.torchVramTotal, device.torchVramFree)) }} / {{ formatBytes(device.torchVramTotal) }}</small>
            </article>
          </div>
          <div class="environment-line">
            <span>ComfyUI {{ discovery.system.system.comfyuiVersion || '未知版本' }}</span>
            <span>PyTorch {{ discovery.system.system.pytorchVersion || '未知版本' }}</span>
            <span>系统内存 {{ formatBytes(usedBytes(discovery.system.system.ramTotal, discovery.system.system.ramFree)) }} / {{ formatBytes(discovery.system.system.ramTotal) }}</span>
          </div>
        </section>

        <section class="detail-section">
          <div class="detail-section__heading"><h3><Layers :size="16" />已关联管线</h3><span>{{ currentNode.pipelines.length }} 个 · 自动 {{ currentNode.discoveredPipelines?.length ?? 0 }}</span></div>
          <div v-if="pipelineTags.length" class="tag-list detail-pipelines" :class="{ 'tag-list--muted': !resourceAvailable(currentNode) }">
            <span v-for="tag in pipelineTags" :key="tag.name" class="tag" :class="{ 'tag--accent': tag.auto }" :title="tag.auto ? '自动发现' : 'client 手动声明'">{{ tag.name }}</span>
          </div>
          <p v-else-if="currentNode.autoPipelines" class="subtle">尚未发现可执行的 API Format workflow；Server 会在下次自动发现时重试。</p>
          <p v-else class="subtle">该资源没有通过 pipeline_files 发布管线，也未启用自动发现。</p>
        </section>

        <section class="detail-section">
          <div class="detail-section__heading"><h3><Database :size="16" />可用模型</h3><span>{{ discovery.models.length }} 类</span></div>
          <div v-if="discovery.models.length" class="model-grid">
            <article v-for="model in discovery.models" :key="model.kind" class="model-card">
              <div><strong>{{ model.kind }}</strong><span>{{ model.names.length }} 个 · {{ model.inputNames.join(', ') }}</span></div>
              <div class="model-card__names"><code v-for="name in model.names.slice(0, 60)" :key="name" :title="`${model.nodeTypes.join(', ')}\n${name}`">{{ name }}</code><span v-if="model.names.length > 60">另 {{ model.names.length - 60 }} 个…</span></div>
            </article>
          </div>
          <p v-else class="subtle">ComfyUI 未返回可识别的模型选项。</p>
        </section>

        <section class="detail-section">
          <div class="detail-section__heading"><h3><FileJson :size="16" />远端 workflow</h3><span>{{ discovery.workflows.length }} 个</span></div>
          <div v-if="discovery.workflows.length" class="responsive-table-wrap">
            <table class="data-table detail-table"><thead><tr><th>文件</th><th>格式</th><th>状态</th><th>Mahoujin 管线</th></tr></thead>
              <tbody><tr v-for="workflow in discovery.workflows" :key="workflow.path">
                <td><code>{{ workflow.path }}</code><small v-if="workflow.message" class="table-subline">{{ workflow.message }}</small></td>
                <td>{{ workflow.format.toUpperCase() }}</td><td>{{ workflowStatusLabels[workflow.importStatus] ?? workflow.importStatus }}</td>
                <td><code>{{ workflow.pipeline || '—' }}</code></td>
              </tr></tbody>
            </table>
          </div>
          <p v-else class="subtle">没有发现已保存的 workflow。</p>
        </section>

        <div v-for="warning in discovery.warnings" :key="warning" class="inline-alert inline-alert--warning"><TriangleAlert :size="16" />{{ warning }}</div>
      </template>
    </div>
    <template #footer>
      <button class="button button--secondary" type="button" @click="emit('close')">关闭</button>
      <button class="button button--primary" type="button" v-if="canDiscover" :disabled="loading" @click="discover"><RefreshCw :size="16" :class="{ spin: loading }" />重新发现并同步</button>
    </template>
  </AppModal>
</template>
