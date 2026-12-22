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
import FilterTabs from '../components/FilterTabs.vue'
import PageHeading from '../components/PageHeading.vue'
import PageSearch from '../components/PageSearch.vue'
import HostUnblockControl from '../components/HostUnblockControl.vue'
import LoadingState from '../components/LoadingState.vue'
import NodeDetailsModal from '../components/NodeDetailsModal.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { useResourcePolling } from '../composables/useResourcePolling'
import { useNodesStore } from '../stores/nodes'
import type { ClusterNode, NodeHealth } from '../types'
import { errorMessage, formatDate, nodeHealthLabels } from '../utils/format'
import { useToasts } from '../utils/toast'
import { resourceAvailable, resourceDescription } from '../utils/resourceStatus'

const nodes = useNodesStore()
const toasts = useToasts()
const search = ref('')
const healthFilter = ref<NodeHealth | ''>('')
const healthOptions = [
  { value: '', label: '全部' },
  { value: 'online', label: '在线' },
  { value: 'offline', label: '离线' },
  { value: 'unknown', label: '未检查' },
] as const
const detailNode = ref<ClusterNode | null>(null)
const detailOpen = ref(false)
const checkingId = ref('')

const filteredNodes = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return nodes.items.filter((node) => {
    const matchesHealth = !healthFilter.value || node.health === healthFilter.value
    const matchesSearch = !keyword || [node.name, node.id, node.hostId, node.clientId, node.resourceId, node.workerUrl, node.provider, resourceDescription(node), ...node.capability.kinds, ...node.pipelines, ...(node.publicationConflicts ?? [])]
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

const refresh = useResourcePolling(async () => {
  if (!checkingId.value) await nodes.load()
})
watch(() => nodes.items, () => {
  if (detailOpen.value && !nodes.items.some(node => node.id === detailNode.value?.id)) detailOpen.value = false
})
</script>

<template>
  <div class="nodes-page page">
    <PageHeading title="资源节点" :count="nodes.loaded ? `${filteredNodes.length} 个节点` : undefined"
      :loading="nodes.loading || !!checkingId" :updated-at="nodes.updatedAt" @refresh="refresh()" />
    <section v-if="nodes.items.some(node => node.blocked)" class="host-lock-banner" role="alert">
      <span><LockKeyhole :size="20" /></span><div><strong>主机锁定 / 需确认 GPU 空闲</strong><p>远端任务停止状态尚未确认，同 hostId 的所有资源均已暂停派单。实际检查该主机的所有生成服务均空闲后，再使用对应资源的解锁操作。</p></div>
    </section>

    <div class="filter-bar">
      <FilterTabs v-model="healthFilter" label="按健康状态筛选" :options="healthOptions" />
      <PageSearch v-model="search" label="搜索资源" placeholder="搜索名称、客户端、主机或管线…" />
    </div>
    <section class="panel">
      <ErrorState v-if="nodes.error" :message="nodes.error" @retry="refresh()" />
      <LoadingState v-if="nodes.loading && !nodes.loaded" label="正在获取资源列表…" />
      <div v-else-if="filteredNodes.length" class="responsive-table-wrap">
        <table class="data-table responsive-table node-table">
          <thead><tr><th>资源 / 执行后端</th><th>主机 / 并发</th><th>支持管线</th><th>健康状态</th><th>最后心跳</th><th class="align-right">操作</th></tr></thead>
          <tbody><tr v-for="node in filteredNodes" :key="node.id" :class="{ 'row-muted': !node.enabled, 'row-blocked': node.blocked }">
            <td data-label="资源">
              <div class="node-identity">
                <span class="node-identity__icon"><Server :size="16" /></span>
                <div>
                  <strong :title="node.resourceId || node.id">{{ node.name }}</strong>
                  <span class="table-subline" :title="node.workerUrl">{{ resourceDescription(node) }}</span>
                  <span v-if="!node.enabled" class="table-subline">已停用</span>
                </div>
              </div>
            </td>
            <td data-label="主机 / 并发">
              <div>
                <span class="host-chip">{{ node.capability.target === 'slots' ? '槽位 · ' + node.inUse + ' / ' + node.capacity : node.hostId }}</span>
                <span v-if="node.blocked" class="node-lock-icon" title="主机锁定，需确认 GPU 空闲"><LockKeyhole :size="13" /></span>
                <span v-if="node.clientId && (node.clientId !== node.hostId || node.capability.target === 'slots')" class="table-subline mono">{{ node.clientId }}</span>
              </div>
            </td>
            <td data-label="支持管线">
              <div v-if="node.pipelines.length" class="tag-list" :class="{ 'tag-list--muted': !resourceAvailable(node) }">
                <span v-for="pipeline in node.pipelines.slice(0, 2)" :key="pipeline" class="tag" :title="pipeline">{{ pipeline }}</span>
                <button v-if="node.pipelines.length > 2" type="button" class="tag tag--accent" aria-haspopup="dialog"
                  :aria-label="`查看 ${node.name} 的全部 ${node.pipelines.length} 条管线`" @click="openDetails(node)">+{{ node.pipelines.length - 2 }}</button>
              </div>
              <span v-else-if="node.publicationConflicts?.length" class="subtle">无可用管线</span>
              <span v-else class="subtle">等待分配或验证</span>
              <p v-if="node.publicationConflicts?.length" class="status-message" :title="node.publicationConflicts.join('、')">管线版本冲突 · {{ node.publicationConflicts.join('、') }}</p>
            </td>
            <td data-label="健康状态"><div><StatusBadge :status="node.health" :label="nodeHealthLabels[node.health]" /><p v-if="node.statusMessage" class="status-message" :title="node.statusMessage">{{ node.statusMessage }}</p></div></td>
            <td data-label="最后心跳"><div>{{ formatDate(node.lastHeartbeatAt) }}<small class="table-subline">检查 {{ formatDate(node.lastCheckedAt) }}</small></div></td>
            <td data-label="操作" class="align-right"><div class="table-actions">
              <HostUnblockControl v-if="node.blocked" :host-id="node.hostId" compact />
              <button class="icon-button icon-button--small" type="button" title="查看资源详情" aria-label="查看资源详情" @click="openDetails(node)"><Info :size="15" /></button>
              <button class="icon-button icon-button--small" type="button" title="手动健康检查" aria-label="手动健康检查" :disabled="!!checkingId || nodes.loading" @click="check(node)"><LoaderCircle v-if="checkingId === node.id" class="spin" :size="15" /><HeartPulse v-else :size="15" /></button>
            </div></td>
          </tr></tbody>
        </table>
      </div>
      <EmptyState v-else-if="!nodes.error && nodes.items.length" title="没有匹配的资源" description="尝试调整搜索关键词或健康状态筛选。" :icon="Search"><button class="button button--secondary button--small" @click="search = ''; healthFilter = ''">清除筛选</button></EmptyState>
      <EmptyState v-else-if="!nodes.error" title="等待 Client 接入" description="在 Server 配置运行时，启动 Client，再到「客户端」分配管线。" :icon="Server" />
    </section>

    <NodeDetailsModal :open="detailOpen" :node="detailNode" @close="detailOpen = false" />
  </div>
</template>
