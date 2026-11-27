<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import {
  Ban,
  Braces,
  Check,
  CircleAlert,
  Clock3,
  Copy,
  FileBox,
  FileJson2,
  Hash,
  KeyRound,
  LayoutGrid,
  List,
  ListFilter,
  ListTodo,
  LoaderCircle,
  Plus,
  RefreshCw,
  RotateCcw,
  Send,
  Server,
  TimerReset,
  X,
} from 'lucide-vue-next'
import AppModal from '../components/AppModal.vue'
import ArtifactItem from '../components/ArtifactItem.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import JobGridCard from '../components/JobGridCard.vue'
import JsonEditor from '../components/JsonEditor.vue'
import LoadingState from '../components/LoadingState.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { useJobsStore } from '../stores/jobs'
import { usePipelinesStore } from '../stores/pipelines'
import type { Job, JobStatus } from '../types'
import { createIdempotencyKey, errorMessage, formatDate, jobStatusLabels, kindLabels, providerLabels, shortId } from '../utils/format'
import { useToasts } from '../utils/toast'

const jobs = useJobsStore()
const pipelines = usePipelinesStore()
const route = useRoute()
const toasts = useToasts()
const JOB_VIEW_STORAGE_KEY = 'mahoujin.jobs.view'
type JobViewMode = 'list' | 'grid'
function storedViewMode(): JobViewMode {
  try {
    return localStorage.getItem(JOB_VIEW_STORAGE_KEY) === 'list' ? 'list' : 'grid'
  } catch {
    return 'grid'
  }
}
const statusFilter = ref<JobStatus | ''>('')
const viewMode = ref<JobViewMode>(storedViewMode())
const submitOpen = ref(false)
const detailOpen = ref(false)
const cancelOpen = ref(false)
const cancelTarget = ref<Job | null>(null)
const submitting = ref(false)
const cancelling = ref(false)
const cancellingId = ref('')
const submitError = ref('')
const idempotencyKey = ref('')
const inputText = ref('{\n  "prompt": ""\n}')
const inputValid = ref(true)
const inputParsed = ref<Record<string, unknown> | null>({ prompt: '' })
const submitForm = reactive({ pipeline: '', maxAttempts: 1 })
let pollTimer: number | undefined

const statusOptions: { value: JobStatus | ''; label: string }[] = [
  { value: '', label: '全部' },
  { value: 'queued', label: '排队中' },
  { value: 'running', label: '运行中' },
  { value: 'succeeded', label: '已完成' },
  { value: 'failed', label: '失败' },
  { value: 'cancelled', label: '已取消' },
]

const selectedPipeline = computed(() => pipelines.items.find((pipeline) => pipeline.name === submitForm.pipeline))
const activeJobs = computed(() => jobs.items.filter((job) => job.status === 'queued' || job.status === 'running').length)

function refresh(silent = false) {
  void jobs.load(statusFilter.value || undefined, silent)
    .then(async () => {
      if (jobs.selected) await jobs.loadDetail(jobs.selected.id)
    })
    .catch(() => undefined)
}

function openSubmit() {
  submitForm.pipeline = pipelines.items[0]?.name ?? ''
  submitForm.maxAttempts = 1
  inputText.value = '{\n  "prompt": ""\n}'
  idempotencyKey.value = createIdempotencyKey()
  submitError.value = ''
  submitOpen.value = true
}

async function submit() {
  submitError.value = ''
  if (!submitForm.pipeline) {
    submitError.value = '请选择一条命名管线。'
    return
  }
  if (!inputValid.value || !inputParsed.value) {
    submitError.value = '请先修正任务 JSON input。'
    return
  }
  if (!Number.isInteger(submitForm.maxAttempts) || submitForm.maxAttempts < 1) {
    submitError.value = '最大尝试次数必须是大于等于 1 的整数。'
    return
  }
  submitting.value = true
  try {
    const job = await jobs.create({
      pipeline: submitForm.pipeline,
      input: inputParsed.value,
      maxAttempts: submitForm.maxAttempts,
    }, idempotencyKey.value)
    toasts.push(`任务 ${shortId(job.id)} 已提交`, 'success')
    submitOpen.value = false
    refresh(true)
  } catch (error) {
    submitError.value = errorMessage(error)
  } finally {
    submitting.value = false
  }
}

async function openJob(job: Job) {
  jobs.selected = job
  detailOpen.value = true
  try {
    await jobs.loadDetail(job.id)
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
  }
}

async function openJobById(id: string) {
  detailOpen.value = true
  try {
    await jobs.loadDetail(id)
  } catch (error) {
    detailOpen.value = false
    toasts.push(errorMessage(error), 'error')
  }
}

function closeDetail() {
  detailOpen.value = false
  jobs.clearSelected()
}

function requestCancel(job: Job) {
  cancelTarget.value = job
  cancelOpen.value = true
}

async function cancel() {
  if (!cancelTarget.value) return
  cancelling.value = true
  cancellingId.value = cancelTarget.value.id
  try {
    await jobs.cancel(cancelTarget.value.id)
    toasts.push('取消请求已提交', 'success')
    cancelOpen.value = false
    refresh(true)
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
    cancelOpen.value = false
    refresh(true)
  } finally {
    cancelling.value = false
    cancellingId.value = ''
  }
}

async function copyKey(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    toasts.push('Idempotency-Key 已复制', 'success')
  } catch {
    toasts.push('浏览器未允许剪贴板访问，请手动复制。', 'error')
  }
}

watch(statusFilter, () => refresh())
watch(viewMode, (value) => {
  try {
    localStorage.setItem(JOB_VIEW_STORAGE_KEY, value)
  } catch {
    // 浏览器禁用存储时只保留当前会话的切换。
  }
})

onMounted(async () => {
  void pipelines.load()
  refresh()
  pollTimer = window.setInterval(() => refresh(true), 5000)
  if (typeof route.query.id === 'string') await openJobById(route.query.id)
})
onBeforeUnmount(() => window.clearInterval(pollTimer))
</script>

<template>
  <div class="jobs-page">
    <header class="page-head">
      <div>
        <h1>任务中心</h1>
        <p>{{ activeJobs }} 个活跃任务 · 每 5 秒自动刷新 · 最多显示 100 条</p>
      </div>
      <div class="page-head__actions">
        <button class="button button--primary button--small" @click="openSubmit"><Plus :size="15" />提交任务</button>
      </div>
    </header>

    <section class="panel jobs-panel">
      <div class="job-filter-bar">
        <div class="segmented-filter" aria-label="按任务状态筛选">
          <button v-for="option in statusOptions" :key="option.value" type="button" :class="{ active: statusFilter === option.value }" :aria-pressed="statusFilter === option.value" @click="statusFilter = option.value">{{ option.label }}</button>
        </div>
        <div class="job-filter-bar__right">
          <div class="view-toggle" role="group" aria-label="切换任务视图">
            <button type="button" :class="{ active: viewMode === 'list' }" :aria-pressed="viewMode === 'list'" title="列表视图" @click="viewMode = 'list'"><List :size="15" /><span>列表</span></button>
            <button type="button" :class="{ active: viewMode === 'grid' }" :aria-pressed="viewMode === 'grid'" title="网格视图" @click="viewMode = 'grid'"><LayoutGrid :size="15" /><span>网格</span></button>
          </div>
          <div class="polling-indicator"><span class="live-dot" /><span>自动刷新</span><button class="icon-button icon-button--small" type="button" title="立即刷新" aria-label="立即刷新" :disabled="jobs.loading" @click="refresh()"><RefreshCw :size="16" :class="{ spin: jobs.loading }" /></button></div>
        </div>
      </div>
      <ErrorState v-if="jobs.error" :message="jobs.error" @retry="refresh()" />
      <LoadingState v-if="jobs.loading && !jobs.loaded" label="正在获取任务列表…" />
      <template v-else-if="jobs.items.length">
        <div v-if="viewMode === 'list'" class="responsive-table-wrap">
          <table class="data-table responsive-table jobs-table">
            <thead><tr><th>任务</th><th>管线</th><th>状态</th><th>执行节点</th><th>尝试</th><th>创建时间</th><th>产物</th><th class="align-right">操作</th></tr></thead>
            <tbody><tr v-for="job in jobs.items" :key="job.id" class="job-row" @dblclick="openJob(job)">
              <td data-label="任务"><button class="job-id-link" @click="openJob(job)">{{ shortId(job.id) }}</button></td>
              <td data-label="管线"><div class="pipeline-cell"><div><strong>{{ job.pipeline }}</strong><span>{{ kindLabels[job.kind] }} · {{ providerLabels[job.provider] }}</span></div></div></td>
              <td data-label="状态"><StatusBadge :status="job.status" :label="jobStatusLabels[job.status]" /><button v-if="job.error" class="job-error-preview" :title="job.error" @click="openJob(job)">{{ job.error }}</button></td>
              <td data-label="执行节点"><div v-if="job.nodeId || job.hostId" class="node-assignment"><span class="mono">{{ shortId(job.nodeId) }}</span><small>{{ job.hostId || '未分配主机' }}</small></div><span v-else class="subtle">等待调度</span></td>
              <td data-label="尝试"><span class="attempt-count">{{ job.attempt }} <span>/ {{ job.maxAttempts }}</span></span></td>
              <td data-label="创建时间"><span>{{ formatDate(job.createdAt) }}</span></td>
              <td data-label="产物"><button v-if="job.artifacts.length" class="artifact-count" @click="openJob(job)"><FileBox :size="14" />{{ job.artifacts.length }} 个</button><span v-else class="subtle">—</span></td>
              <td data-label="操作" class="align-right"><div class="table-actions"><button class="icon-button icon-button--small" title="查看任务详情" aria-label="查看任务详情" @click="openJob(job)"><FileJson2 :size="16" /></button><button v-if="job.status === 'queued' || job.status === 'running'" class="icon-button icon-button--small icon-button--danger" title="取消任务" aria-label="取消任务" :disabled="cancellingId === job.id" @click="requestCancel(job)"><LoaderCircle v-if="cancellingId === job.id" class="spin" :size="16" /><Ban v-else :size="16" /></button></div></td>
            </tr></tbody>
          </table>
        </div>
        <div v-else class="job-grid">
          <JobGridCard v-for="job in jobs.items" :key="job.id" :job="job" @open="openJob" />
        </div>
      </template>
      <EmptyState v-else-if="!jobs.error && statusFilter" title="当前筛选下没有任务" description="任务状态可能已变化，也可以切换到其他状态查看。" :icon="ListFilter"><button class="button button--secondary button--small" @click="statusFilter = ''">查看全部任务</button></EmptyState>
      <EmptyState v-else-if="!jobs.error" title="任务队列静候指令" description="选择命名管线，填写 JSON input，即可提交一个幂等生成任务。" :icon="ListTodo"><button class="button button--primary button--small" @click="openSubmit"><Plus :size="15" />提交第一个任务</button></EmptyState>
    </section>

    <AppModal :open="submitOpen" title="提交生成任务" description="通过命名管线创建任务，输入会在调度时注入管线配置" width="large" @close="submitOpen = false">
      <form id="job-form" class="job-submit-form" @submit.prevent="submit">
        <div v-if="pipelines.error" class="inline-alert inline-alert--error"><CircleAlert :size="17" />{{ pipelines.error }}</div>
        <div v-else-if="!pipelines.items.length && !pipelines.loading" class="inline-alert inline-alert--warning"><CircleAlert :size="17" /><span>还没有可用管线。请先到<RouterLink to="/pipelines" @click="submitOpen = false">管线管理</RouterLink>创建配置。</span></div>
        <div class="form-grid">
          <label class="field"><span class="field__label">命名 Pipeline <b>*</b></span><select v-model="submitForm.pipeline" class="select" required><option value="" disabled>请选择管线</option><option v-for="pipeline in pipelines.items" :key="pipeline.name" :value="pipeline.name">{{ pipeline.name }}</option></select><span v-if="selectedPipeline" class="field__hint">{{ kindLabels[selectedPipeline.kind] }} · {{ providerLabels[selectedPipeline.provider] }} · {{ selectedPipeline.description || '无描述' }}</span></label>
          <label class="field"><span class="field__label">最大尝试次数 <b>*</b></span><input v-model.number="submitForm.maxAttempts" class="input" type="number" min="1" step="1" required /><span class="field__hint">仅重试确定未被远端接受的临时错误；响应丢失不会重复生成。</span></label>
        </div>
        <JsonEditor v-model="inputText" v-model:valid="inputValid" v-model:parsed="inputParsed" label="任务 input" description="顶层必须是 JSON 对象；字段可通过 {{field}} 注入管线模板。" :rows="12" />
        <div class="idempotency-field"><div class="idempotency-field__label"><KeyRound :size="16" /><div><strong>Idempotency-Key</strong><span>已自动生成，本次提交将使用此请求头避免重复创建</span></div></div><div class="idempotency-field__value"><code>{{ idempotencyKey }}</code><button class="icon-button icon-button--small" type="button" title="复制 Idempotency-Key" aria-label="复制 Idempotency-Key" @click="copyKey(idempotencyKey)"><Copy :size="15" /></button><button class="icon-button icon-button--small" type="button" title="重新生成" aria-label="重新生成 Idempotency-Key" @click="idempotencyKey = createIdempotencyKey()"><RotateCcw :size="15" /></button></div></div>
        <div v-if="submitError" class="inline-alert inline-alert--error" role="alert"><CircleAlert :size="17" />{{ submitError }}</div>
      </form>
      <template #footer><button class="button button--secondary" @click="submitOpen = false">取消</button><button class="button button--primary" type="submit" form="job-form" :disabled="submitting || !inputValid || !submitForm.pipeline"><LoaderCircle v-if="submitting" class="spin" :size="16" /><Send v-else :size="16" />{{ submitting ? '正在提交…' : '提交任务' }}</button></template>
    </AppModal>

    <AppModal :open="detailOpen" title="任务详情" :description="jobs.selected?.id" width="large" @close="closeDetail">
      <LoadingState v-if="jobs.detailLoading && !jobs.selected" label="正在读取任务详情…" />
      <div v-else-if="jobs.selected" class="job-detail">
        <div class="job-detail__hero"><div><span class="job-detail__pipeline-icon"><Braces :size="24" /></span><div><h3>{{ jobs.selected.pipeline }}</h3><p>{{ kindLabels[jobs.selected.kind] }} · {{ providerLabels[jobs.selected.provider] }}</p></div></div><StatusBadge :status="jobs.selected.status" :label="jobStatusLabels[jobs.selected.status]" /></div>
        <div v-if="jobs.detailLoading" class="detail-updating"><span class="spinner" />正在同步最新状态…</div>
        <div v-if="jobs.selected.error" class="job-failure"><CircleAlert :size="20" /><div><strong>失败原因</strong><p>{{ jobs.selected.error }}</p></div></div>
        <div class="detail-grid">
          <div><span><Hash :size="13" />任务 ID</span><strong class="mono">{{ jobs.selected.id }}</strong></div>
          <div><span><Server :size="13" />节点 / 主机</span><strong class="mono">{{ jobs.selected.nodeId || '未分配' }} / {{ jobs.selected.hostId || '—' }}</strong></div>
          <div><span><TimerReset :size="13" />尝试次数</span><strong>{{ jobs.selected.attempt }} / {{ jobs.selected.maxAttempts }}</strong></div>
          <div><span><Check :size="13" />远端任务 ID</span><strong class="mono">{{ jobs.selected.remoteJobId || '—' }}</strong></div>
          <div><span><Clock3 :size="13" />创建时间</span><strong>{{ formatDate(jobs.selected.createdAt, true) }}</strong></div>
          <div><span><Clock3 :size="13" />开始时间</span><strong>{{ formatDate(jobs.selected.startedAt, true) }}</strong></div>
          <div><span><Clock3 :size="13" />完成时间</span><strong>{{ formatDate(jobs.selected.finishedAt, true) }}</strong></div>
          <div><span><RefreshCw :size="13" />更新时间</span><strong>{{ formatDate(jobs.selected.updatedAt, true) }}</strong></div>
        </div>
        <div class="detail-key"><span>Idempotency-Key</span><div><code>{{ jobs.selected.idempotencyKey }}</code><button class="icon-button icon-button--small" aria-label="复制任务幂等键" @click="copyKey(jobs.selected.idempotencyKey)"><Copy :size="15" /></button></div></div>
        <details class="job-input-detail" open><summary><span><FileJson2 :size="15" />任务 input</span><span>JSON object</span></summary><pre>{{ JSON.stringify(jobs.selected.input, null, 2) }}</pre></details>
        <section class="job-artifacts"><div class="section-heading"><div><h3><FileBox :size="18" />生成产物</h3><p>预览与下载均通过 Bearer 鉴权请求</p></div><span class="panel__header-badge">{{ jobs.selected.artifacts.length }} 个文件</span></div><div v-if="jobs.selected.artifacts.length" class="artifact-list"><ArtifactItem v-for="artifact in jobs.selected.artifacts" :key="artifact.id" :artifact="artifact" /></div><div v-else class="artifact-empty"><FileBox :size="24" /><strong>暂无生成产物</strong><span>{{ jobs.selected.status === 'succeeded' ? '任务已完成，但服务端未返回产物。' : '任务成功完成后，产物将显示在这里。' }}</span></div></section>
      </div>
      <template #footer><button v-if="jobs.selected && (jobs.selected.status === 'queued' || jobs.selected.status === 'running')" class="button button--danger-ghost" :disabled="cancelling" @click="requestCancel(jobs.selected)"><Ban :size="16" />取消任务</button><button class="button button--secondary" @click="closeDetail"><X :size="16" />关闭</button></template>
    </AppModal>

    <AppModal :open="cancelOpen" title="取消任务" width="small" @close="cancelOpen = false">
      <div class="confirm-content"><span class="confirm-content__icon"><Ban :size="24" /></span><p>确定取消任务 <strong class="mono">{{ shortId(cancelTarget?.id ?? '') }}</strong> 吗？</p><span>排队任务会被移出队列；运行中的任务将由服务端尝试终止。</span></div>
      <template #footer><button class="button button--secondary" @click="cancelOpen = false">保留任务</button><button class="button button--danger" :disabled="cancelling" @click="cancel"><LoaderCircle v-if="cancelling" class="spin" :size="16" />确认取消</button></template>
    </AppModal>
  </div>
</template>
