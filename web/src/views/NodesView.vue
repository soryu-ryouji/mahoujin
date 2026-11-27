<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  Check,
  CircleAlert,
  Edit3,
  ExternalLink,
  HeartPulse,
  Info,
  LoaderCircle,
  LockKeyhole,
  Plus,
  RefreshCw,
  Search,
  Server,
  ServerCog,
  Trash2,
} from 'lucide-vue-next'
import AppModal from '../components/AppModal.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import HostUnblockControl from '../components/HostUnblockControl.vue'
import LoadingState from '../components/LoadingState.vue'
import NodeDetailsModal from '../components/NodeDetailsModal.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { useNodesStore } from '../stores/nodes'
import type { ClusterNode, NodeHealth, NodeInput, Provider } from '../types'
import { errorMessage, formatDate, nodeHealthLabels, providerLabels } from '../utils/format'
import { useToasts } from '../utils/toast'

const nodes = useNodesStore()
const toasts = useToasts()
const search = ref('')
const healthFilter = ref<NodeHealth | ''>('')
const modalOpen = ref(false)
const deleteOpen = ref(false)
const editing = ref<ClusterNode | null>(null)
const deleting = ref<ClusterNode | null>(null)
const detailNode = ref<ClusterNode | null>(null)
const detailOpen = ref(false)
const saving = ref(false)
const deleteSaving = ref(false)
const checkingId = ref('')
const formError = ref('')
const pipelineText = ref('')
const form = reactive<NodeInput>({ name: '', provider: 'comfyui', baseUrl: '', hostId: '', pipelines: [], enabled: true })

const filteredNodes = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return nodes.items.filter((node) => {
    const matchesHealth = !healthFilter.value || node.health === healthFilter.value
    const matchesSearch = !keyword || [node.name, node.id, node.hostId, node.baseUrl, ...node.pipelines]
      .some((value) => value.toLowerCase().includes(keyword))
    return matchesHealth && matchesSearch
  })
})

function resetForm() {
  editing.value = null
  Object.assign(form, { name: '', provider: 'comfyui' as Provider, baseUrl: 'http://127.0.0.1:8188', hostId: '', pipelines: [], enabled: true })
  pipelineText.value = ''
  formError.value = ''
}

function openCreate() {
  resetForm()
  modalOpen.value = true
}

function openEdit(node: ClusterNode) {
  editing.value = node
  Object.assign(form, {
    name: node.name,
    provider: node.provider,
    baseUrl: node.baseUrl,
    hostId: node.hostId,
    pipelines: [...node.pipelines],
    enabled: node.enabled,
  })
  pipelineText.value = node.pipelines.join(', ')
  formError.value = ''
  modalOpen.value = true
}

function validate(): boolean {
  if (!form.name.trim() || !form.baseUrl.trim() || !form.hostId.trim()) {
    formError.value = '请填写节点名称、Base URL 和 hostId。'
    return false
  }
  try {
    const url = new URL(form.baseUrl)
    if (!['http:', 'https:'].includes(url.protocol)) throw new Error()
  } catch {
    formError.value = 'Base URL 必须是有效的 http:// 或 https:// 地址。'
    return false
  }
  return true
}

async function save() {
  if (!validate()) return
  saving.value = true
  formError.value = ''
  const input: NodeInput = {
    name: form.name.trim(),
    provider: form.provider,
    baseUrl: form.baseUrl.trim().replace(/\/$/, ''),
    hostId: form.hostId.trim(),
    pipelines: [...new Set(pipelineText.value.split(/[,，\n]/).map((item) => item.trim()).filter(Boolean))],
    enabled: form.enabled,
  }
  try {
    if (editing.value) await nodes.update(editing.value.id, input)
    else await nodes.create(input)
    toasts.push(editing.value ? '节点配置已更新' : '节点已添加到集群', 'success')
    modalOpen.value = false
  } catch (error) {
    formError.value = errorMessage(error)
  } finally {
    saving.value = false
  }
}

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

function confirmDelete(node: ClusterNode) {
  deleting.value = node
  deleteOpen.value = true
}

async function remove() {
  if (!deleting.value) return
  deleteSaving.value = true
  try {
    await nodes.remove(deleting.value.id)
    toasts.push(`节点 ${deleting.value.name} 已删除`, 'success')
    deleteOpen.value = false
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
  } finally {
    deleteSaving.value = false
  }
}

onMounted(() => void nodes.load())
</script>

<template>
  <div class="nodes-page">
    <section class="page-toolbar">
      <div class="page-toolbar__summary"><span class="summary-icon"><ServerCog :size="20" /></span><div><strong>{{ nodes.items.length }} 个生成节点</strong><span>{{ nodes.items.filter(n => n.health === 'online').length }} 在线 · {{ nodes.items.filter(n => !n.enabled).length }} 停用 · {{ nodes.items.filter(n => n.blocked).length }} 主机锁定</span></div></div>
      <button class="button button--primary" type="button" @click="openCreate"><Plus :size="17" />添加节点</button>
    </section>

    <section v-if="nodes.items.some(node => node.blocked)" class="host-lock-banner" role="alert">
      <span><LockKeyhole :size="20" /></span><div><strong>主机锁定 / 需确认 GPU 空闲</strong><p>远端任务停止状态尚未确认，同 hostId 的所有节点均已暂停派单。实际检查 ComfyUI / YuE2 均空闲后，再使用对应节点的解锁操作。</p></div>
    </section>

    <section class="panel">
      <div class="filter-bar">
        <div class="search-input"><Search :size="17" /><input v-model="search" type="search" placeholder="搜索名称、hostId 或管线…" aria-label="搜索节点" /></div>
        <div class="filter-bar__right">
          <select v-model="healthFilter" class="select select--compact" aria-label="按健康状态筛选">
            <option value="">全部健康状态</option><option value="online">在线</option><option value="offline">离线</option><option value="unknown">未检查</option>
          </select>
          <button class="icon-button" type="button" title="刷新节点" aria-label="刷新节点" :disabled="nodes.loading" @click="nodes.load"><RefreshCw :size="17" :class="{ spin: nodes.loading }" /></button>
        </div>
      </div>

      <ErrorState v-if="nodes.error" :message="nodes.error" @retry="nodes.load" />
      <LoadingState v-if="nodes.loading && !nodes.loaded" label="正在获取节点列表…" />
      <div v-else-if="filteredNodes.length" class="responsive-table-wrap">
        <table class="data-table responsive-table node-table">
          <thead><tr><th>节点</th><th>提供者 / 地址</th><th>物理主机</th><th>支持管线</th><th>健康状态</th><th>最后检查</th><th class="align-right">操作</th></tr></thead>
          <tbody><tr v-for="node in filteredNodes" :key="node.id" :class="{ 'row-muted': !node.enabled, 'row-blocked': node.blocked }">
            <td data-label="节点"><div class="node-identity"><span class="node-identity__icon"><Server :size="18" /></span><div><strong>{{ node.name }}</strong><span class="mono">{{ node.id }}</span></div></div><span v-if="!node.enabled" class="disabled-caption">已停用</span></td>
            <td data-label="提供者 / 地址"><div class="node-endpoint"><strong>{{ providerLabels[node.provider] }}</strong><span :title="node.baseUrl">{{ node.baseUrl }}<ExternalLink :size="11" /></span></div></td>
            <td data-label="物理主机"><span class="host-chip">{{ node.hostId }}</span><span v-if="node.blocked" class="node-lock-label"><LockKeyhole :size="12" />主机锁定 · 需确认 GPU 空闲</span></td>
            <td data-label="支持管线"><div v-if="node.pipelines.length" class="tag-list"><span v-for="pipeline in node.pipelines.slice(0, 2)" :key="pipeline" class="tag">{{ pipeline }}</span><span v-if="node.pipelines.length > 2" class="tag">+{{ node.pipelines.length - 2 }}</span></div><span v-else class="subtle">未限制</span></td>
            <td data-label="健康状态"><StatusBadge :status="node.health" :label="nodeHealthLabels[node.health]" /><p v-if="node.statusMessage" class="status-message" :title="node.statusMessage">{{ node.statusMessage }}</p></td>
            <td data-label="最后检查"><span>{{ formatDate(node.lastCheckedAt) }}</span><small v-if="node.lastAssignedAt" class="table-subline">分配 {{ formatDate(node.lastAssignedAt) }}</small></td>
            <td data-label="操作" class="align-right"><div class="table-actions">
              <HostUnblockControl v-if="node.blocked" :host-id="node.hostId" compact />
              <button class="icon-button icon-button--small" type="button" title="查看节点详情" aria-label="查看节点详情" @click="openDetails(node)"><Info :size="16" /></button>
              <button class="icon-button icon-button--small" type="button" title="手动健康检查" aria-label="手动健康检查" :disabled="checkingId === node.id" @click="check(node)"><LoaderCircle v-if="checkingId === node.id" class="spin" :size="16" /><HeartPulse v-else :size="16" /></button>
              <button class="icon-button icon-button--small" type="button" title="编辑节点" aria-label="编辑节点" @click="openEdit(node)"><Edit3 :size="16" /></button>
              <button class="icon-button icon-button--small icon-button--danger" type="button" title="删除节点" aria-label="删除节点" @click="confirmDelete(node)"><Trash2 :size="16" /></button>
            </div></td>
          </tr></tbody>
        </table>
      </div>
      <EmptyState v-else-if="!nodes.error && nodes.items.length" title="没有匹配的节点" description="尝试调整搜索关键词或健康状态筛选。" :icon="Search"><button class="button button--secondary button--small" @click="search = ''; healthFilter = ''">清除筛选</button></EmptyState>
      <EmptyState v-else-if="!nodes.error" title="从第一个节点开始" description="连接 ComfyUI 或 YuE2 服务，为生成任务提供算力。" :icon="Server"><button class="button button--primary button--small" @click="openCreate"><Plus :size="15" />添加节点</button></EmptyState>
    </section>

    <AppModal :open="modalOpen" :title="editing ? '编辑节点' : '添加生成节点'" :description="editing ? `更新 ${editing.name} 的连接与调度配置` : '接入一个 ComfyUI 或 YuE2 生成服务'" @close="modalOpen = false">
      <form id="node-form" class="form-grid" @submit.prevent="save">
        <label class="field"><span class="field__label">节点名称 <b>*</b></span><input v-model="form.name" class="input" placeholder="例如：ComfyUI 主力机" required /></label>
        <label class="field"><span class="field__label">提供者 <b>*</b></span><select v-model="form.provider" class="select"><option value="comfyui">ComfyUI</option><option value="yue2">YuE2</option></select></label>
        <label class="field field--full"><span class="field__label">Base URL <b>*</b></span><input v-model="form.baseUrl" class="input mono" type="url" placeholder="http://127.0.0.1:8188" required /><span class="field__hint">节点服务的根地址，不要附加 API 路径。</span></label>
        <label class="field"><span class="field__label">物理主机 hostId <b>*</b></span><input v-model="form.hostId" class="input mono" placeholder="例如：gpu-workstation-01" required /><span class="field__hint">同一 hostId 的任务互斥执行。</span></label>
        <label class="field"><span class="field__label">支持的管线</span><input v-model="pipelineText" class="input" placeholder="image-sdxl, image-flux" /><span class="field__hint">使用逗号分隔，留空表示不限制。</span></label>
        <label class="switch-field field--full"><div><strong>启用节点</strong><span>停用后调度器不会再向此节点分配新任务</span></div><input v-model="form.enabled" class="switch-input" type="checkbox" /><span class="switch-control"><span><Check :size="12" /></span></span></label>
        <div v-if="formError" class="inline-alert inline-alert--error field--full" role="alert"><CircleAlert :size="17" />{{ formError }}</div>
      </form>
      <template #footer><button class="button button--secondary" type="button" @click="modalOpen = false">取消</button><button class="button button--primary" type="submit" form="node-form" :disabled="saving"><LoaderCircle v-if="saving" class="spin" :size="16" />{{ saving ? '保存中…' : editing ? '保存更改' : '添加节点' }}</button></template>
    </AppModal>

    <NodeDetailsModal :open="detailOpen" :node="detailNode" @close="detailOpen = false" />

    <AppModal :open="deleteOpen" title="删除节点" width="small" @close="deleteOpen = false">
      <div class="confirm-content"><span class="confirm-content__icon confirm-content__icon--danger"><Trash2 :size="24" /></span><p>确定删除节点 <strong>{{ deleting?.name }}</strong> 吗？</p><span>删除后将无法向该节点分配任务，已有任务记录不受影响。</span></div>
      <template #footer><button class="button button--secondary" @click="deleteOpen = false">取消</button><button class="button button--danger" :disabled="deleteSaving" @click="remove"><LoaderCircle v-if="deleteSaving" class="spin" :size="16" />确认删除</button></template>
    </AppModal>
  </div>
</template>
