<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Activity, Cpu, Layers, TriangleAlert } from 'lucide-vue-next'
import AppModal from './AppModal.vue'
import StatusBadge from './StatusBadge.vue'
import { nodesApi } from '../api'
import { useNodesStore } from '../stores/nodes'
import { resourceAvailable } from '../utils/resourceStatus'
import type { ClusterNode, ClientMonitor } from '../types'
import { errorMessage, formatBytes, formatDate, nodeHealthLabels } from '../utils/format'

const props = defineProps<{ open: boolean; node: ClusterNode | null }>()
const emit = defineEmits<{ close: [] }>()
const nodes = useNodesStore()
const current = computed(() => nodes.items.find(n => n.id === props.node?.id) ?? props.node)
const monitor = ref<ClientMonitor | null>(null)
const error = ref('')

// A details view is read-only. Never scan a worker or change its assignment.
watch(() => props.open && props.node?.id, (id, _, onCleanup) => {
  monitor.value = null
  error.value = ''
  if (!id) return
  let active = true
  let timer: ReturnType<typeof setTimeout> | undefined
  async function poll(nodeId: string) {
    try {
      const result = await nodesApi.monitor(nodeId)
      if (!active) return
      monitor.value = result.monitor
      error.value = ''
    } catch (cause) {
      if (active) error.value = errorMessage(cause)
    }
    if (active) timer = setTimeout(() => void poll(nodeId), 5000)
  }
  onCleanup(() => { active = false; clearTimeout(timer) })
  void poll(id)
}, { immediate: true })
</script>

<template>
  <AppModal :open="open" :title="current?.name ?? '节点详情'" :description="current ? `${current.clientId} · ${current.resourceId}` : ''" width="large" @close="emit('close')">
    <div v-if="current" class="node-details">
      <div class="detail-summary">
        <StatusBadge :status="current.health" :label="nodeHealthLabels[current.health]" />
        <span>{{ current.id }}</span>
        <span>占用 {{ current.inUse }} / {{ current.capacity }}</span>
      </div>
      <div class="environment-line">
        <span>{{ current.capability.label }} · {{ current.capability.kinds.join(' / ') }}</span>
        <span>{{ current.capability.target === 'slots' ? '按槽位并发' : '主机独占' }}</span>
        <span>文件上传 {{ current.capability.fileUpload ? '开' : '关' }}</span>
        <span>执行地址 {{ current.workerUrl }}</span>
        <span>最后心跳 {{ formatDate(current.lastHeartbeatAt, true) }}</span>
      </div>
      <section class="detail-section">
        <div class="detail-section__heading"><h3><Layers :size="16" />中心分配的管线</h3><span>{{ current.pipelines.length }} 条</span></div>
        <div v-if="current.pipelines.length" class="tag-list" :class="{ 'tag-list--muted': !resourceAvailable(current) }">
          <span v-for="name in current.pipelines" :key="name" class="tag">{{ name }}</span>
        </div>
        <p v-else class="subtle">暂无已确认管线，请在「客户端」查看分配和部署进度。</p>
        <div v-if="current.publicationConflicts?.length" class="inline-alert inline-alert--warning"><TriangleAlert :size="16" />版本冲突：{{ current.publicationConflicts.join('、') }}</div>
      </section>
      <section class="detail-section">
        <div class="detail-section__heading"><h3><Activity :size="16" />Client 监控</h3><span v-if="monitor">接收于 {{ formatDate(monitor.receivedAt, true) }}</span></div>
        <p v-if="error" role="alert">{{ error }}</p>
        <div v-if="monitor" class="monitor-content">
          <div v-if="monitor.stale" class="inline-alert inline-alert--warning"><TriangleAlert :size="16" />监控数据已过期</div>
          <div v-if="monitor.system" class="environment-line">
            <span>CPU {{ monitor.system.cpuUtilization == null ? '—' : `${monitor.system.cpuUtilization}%` }}</span>
            <span>内存 {{ formatBytes(monitor.system.memoryUsed) }} / {{ formatBytes(monitor.system.memoryTotal) }}</span>
          </div>
          <div class="hardware-grid">
            <article v-for="gpu in monitor.gpus" :key="gpu.index" class="hardware-card">
              <div class="hardware-card__title"><Cpu :size="17" /><strong>GPU {{ gpu.index }} · {{ gpu.name }}</strong></div>
              <div class="hardware-metrics">
                <div><span>利用率</span><strong>{{ gpu.utilization == null ? '—' : `${gpu.utilization}%` }}</strong></div>
                <div><span>温度</span><strong>{{ gpu.temperature == null ? '—' : `${gpu.temperature}°C` }}</strong></div>
              </div>
              <div class="memory-line"><span>显存 {{ formatBytes(gpu.memoryUsed) }} / {{ formatBytes(gpu.memoryTotal) }}</span></div>
              <div class="progress"><span class="progress__bar" :style="{ width: `${Math.min(100, 100 * gpu.memoryUsed / Math.max(1, gpu.memoryTotal))}%` }" /></div>
              <small>可用 {{ formatBytes(gpu.memoryFree) }}</small>
            </article>
          </div>
        </div>
        <p v-else-if="!error" class="subtle">等待 Client 上报监控</p>
      </section>
    </div>
    <template #footer><button class="button button--secondary" type="button" @click="emit('close')">关闭</button></template>
  </AppModal>
</template>
