<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  HeartPulse,
  Info,
  LoaderCircle,
  LockKeyhole,
  Search,
  Server,
} from 'lucide-vue-next'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import HostUnblockControl from '../components/HostUnblockControl.vue'
import LoadingState from '../components/LoadingState.vue'
import NodeDetailsModal from '../components/NodeDetailsModal.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { useResourcePolling } from '../composables/useResourcePolling'
import { useNodesStore } from '../stores/nodes'
import type { ClusterNode, NodeHealth } from '../types'
import { errorMessage, formatDate, nodeHealthLabels, providerLabels } from '../utils/format'
import { useToasts } from '../utils/toast'
import { resourceAvailable } from '../utils/resourceStatus'

const nodes = useNodesStore()
const toasts = useToasts()
const search = ref('')
const healthFilter = ref<NodeHealth | ''>('')
const detailNode = ref<ClusterNode | null>(null)
const detailOpen = ref(false)
const checkingId = ref('')

const filteredNodes = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return nodes.items.filter((node) => {
    const matchesHealth = !healthFilter.value || node.health === healthFilter.value
    const matchesSearch = !keyword || [node.name, node.id, node.hostId, node.clientId, node.resourceId, node.workerUrl, node.provider, ...node.capability.kinds, ...node.pipelines, ...(node.publicationConflicts ?? [])]
      .some((value) => (value ?? '').toLowerCase().includes(keyword))
    return matchesHealth && matchesSearch
  })
})

async function check(node: ClusterNode) {
  checkingId.value = node.id
  try {
    const checked = await nodes.check(node.id)
    toasts.push(checked.health === 'online' ? `${node.name} 健康检查通过` : `${node.name} 当前不可用`, checked.health === 'online' ? 'success' : 'error')
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
  } finally {
    checkingId.value = ''
  }
}

function openDetails(node: ClusterNode) {
  detailNode.value = node
  detailOpen.value = true
}

function providerLabel(node: ClusterNode): string {
  return node.capability.label || providerLabels[node.provider] || node.provider
}

useResourcePolling(async () => {
  if (!checkingId.value) await nodes.load()
})
watch(() => nodes.items, () => {
  if (detailOpen.value && !nodes.items.some(node => node.id === detailNode.value?.id)) detailOpen.value = false
})
</script>

<template>
  <div class="nodes-page page">
    <section v-if="nodes.items.some(node => node.blocked)" class="host-lock-banner" role="alert">
      <span><LockKeyhole :size="20" /></span><div><strong>主机锁定 / 需确认 GPU 空闲</strong><p>远端任务停止状态尚未确认，同 hostId 的所有资源均已暂停派单。实际检查该主机的所有生成服务均空闲后，再使用对应资源的解锁操作。</p></div>
    </section>

    <section class="panel">
      <div class="filter-bar">
        <div class="search-input"><Search :size="17" /><input v-model="search" type="search" placeholder="搜索名称、client、hostId 或管线…" aria-label="搜索资源" /></div>
        <div class="filter-bar__right">
          <select v-model="healthFilter" class="select select--compact" aria-label="按健康状态筛选">
            <option value="">全部健康状态</option><option value="online">在线</option><option value="offline">离线</option><option value="unknown">未检查</option>
          </select>
        </div>
      </div>

      <ErrorState v-if="nodes.error" :message="nodes.error" @retry="nodes.load" />
      <LoadingState v-if="nodes.loading && !nodes.loaded" label="正在获取资源列表…" />
      <div v-else-if="filteredNodes.length" class="responsive-table-wrap">
        <table class="data-table responsive-table node-table">
          <thead><tr><th>资源</th><th>执行后端 / 类型</th><th>主机 / 并发</th><th>支持管线</th><th>健康状态</th><th>最后心跳</th><th class="align-right">操作</th></tr></thead>
          <tbody><tr v-for="node in filteredNodes" :key="node.id" :class="{ 'row-muted': !node.enabled, 'row-blocked': node.blocked }">
            <td data-label="资源"><div class="node-identity"><span class="node-identity__icon"><Server :size="16" /></span><div><strong>{{ node.name }}</strong><span class="mono">{{ node.resourceId || node.id }}</span></div></div><span v-if="!node.enabled" class="disabled-caption">已停用</span></td>
            <td data-label="执行后端 / 类型"><div class="node-endpoint"><strong>{{ providerLabel(node) }}</strong><span :title="node.workerUrl">{{ node.capability.kinds.join(' · ') }}</span></div></td>
            <td data-label="主机 / 并发"><span class="host-chip">{{ node.capability.target === 'slots' ? '槽位 · ' + node.inUse + ' / ' + node.capacity : node.hostId }}</span><span v-if="node.blocked" class="node-lock-icon" title="主机锁定，需确认 GPU 空闲"><LockKeyhole :size="13" /></span><span v-if="node.clientId && node.clientId !== node.hostId" class="table-subline mono">{{ node.clientId }}</span></td>
            <td data-label="支持管线">
              <div v-if="node.pipelines.length" class="tag-list" :class="{ 'tag-list--muted': !resourceAvailable(node) }">
                <span v-if="node.autoPipelines" class="tag tag--accent" title="由 Client 从工作流自动发现">自动</span>
                <span v-for="pipeline in node.pipelines.slice(0, 2)" :key="pipeline" class="tag">{{ pipeline }}</span>
                <span v-if="node.pipelines.length > 2" class="tag">+{{ node.pipelines.length - 2 }}</span>
              </div>
              <span v-else-if="node.publicationConflicts?.length" class="subtle">无可用管线</span>
              <span v-else-if="node.autoPipelines" class="subtle">等待自动发现</span>
              <span v-else class="subtle">未声明</span>
              <p v-if="node.publicationConflicts?.length" class="status-message" :title="node.publicationConflicts.join('、')">发布冲突 · {{ node.publicationConflicts.join('、') }}</p>
              <p v-if="node.discoveryError" class="status-message" :title="node.discoveryError">{{ node.discoveryError }}</p>
            </td>
            <td data-label="健康状态"><StatusBadge :status="node.health" :label="nodeHealthLabels[node.health]" /><p v-if="node.statusMessage" class="status-message" :title="node.statusMessage">{{ node.statusMessage }}</p></td>
            <td data-label="最后心跳"><span>{{ formatDate(node.lastHeartbeatAt) }}</span><small class="table-subline">检查 {{ formatDate(node.lastCheckedAt) }}</small><small v-if="node.autoPipelines" class="table-subline">发现 {{ formatDate(node.lastDiscoveredAt) }}</small></td>
            <td data-label="操作" class="align-right"><div class="table-actions">
              <HostUnblockControl v-if="node.blocked" :host-id="node.hostId" compact />
              <button class="icon-button icon-button--small" type="button" title="查看资源详情" aria-label="查看资源详情" @click="openDetails(node)"><Info :size="15" /></button>
              <button class="icon-button icon-button--small" type="button" title="手动健康检查" aria-label="手动健康检查" :disabled="checkingId === node.id" @click="check(node)"><LoaderCircle v-if="checkingId === node.id" class="spin" :size="15" /><HeartPulse v-else :size="15" /></button>
            </div></td>
          </tr></tbody>
        </table>
      </div>
      <EmptyState v-else-if="!nodes.error && nodes.items.length" title="没有匹配的资源" description="尝试调整搜索关键词或健康状态筛选。" :icon="Search"><button class="button button--secondary button--small" @click="search = ''; healthFilter = ''">清除筛选</button></EmptyState>
      <EmptyState v-else-if="!nodes.error" title="等待 client 上报资源" description="在目标机器的 mahoujin-client 配置中声明 resources 并启动；停止 client 后，对应资源会自动从列表移除。" :icon="Server" />
    </section>

    <NodeDetailsModal :open="detailOpen" :node="detailNode" @close="detailOpen = false" />
  </div>
</template>
