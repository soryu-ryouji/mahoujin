<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  Ban,
  Braces,
  Check,
  CircleAlert,
  Clock3,
  Copy,
  Download,
  FileBox,
  FileJson2,
  Hash,
  LayoutGrid,
  List,
  ListFilter,
  ListTodo,
  LoaderCircle,
  LockKeyhole,
  RefreshCw,
  Server,
  SquareCheck,
  TimerReset,
  Trash2,
  X,
} from 'lucide-vue-next'
import AppModal from '../components/AppModal.vue'
import ArtifactItem from '../components/ArtifactItem.vue'
import AudioProgress from '../components/AudioProgress.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import FilterTabs from '../components/FilterTabs.vue'
import PageHeading from '../components/PageHeading.vue'
import JobGridCard from '../components/JobGridCard.vue'
import JobProgress from '../components/JobProgress.vue'
import JobThumb from '../components/JobThumb.vue'
import LoadingState from '../components/LoadingState.vue'
import MediaViewer from '../components/MediaViewer.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { fetchArtifact, jobsApi } from '../api'
import { clearImageCache, invalidateImages } from '../api/images'
import { useArtifactDownload } from '../composables/useArtifactDownload'
import { useSelection } from '../composables/useSelection'
import { useJobsStore } from '../stores/jobs'
import { useAuthStore } from '../stores/auth'
import type { Artifact, Job, JobStatus } from '../types'
import { errorMessage, formatBytes, formatDate, jobStatusLabels, jobTitle, kindLabels, providerLabels, shortId } from '../utils/format'
import { useToasts } from '../utils/toast'

const jobs = useJobsStore()
const auth = useAuthStore()
const mine = ref(false)

// Only admins receive legacy (unowned) jobs. Global monitoring otherwise
// provides scheduling information alone, without access to another user's files.
function canInspect(job: Job) {
  return job.ownerId ? job.ownerId === auth.user?.id : auth.isAdmin
}

function ownerLabel(job: Job) {
  if (!auth.isAdmin || mine.value) return ''
  if (!job.ownerId) return '历史任务'
  return job.ownerId === auth.user?.id ? '我' : job.ownerUsername || job.ownerId
}

const listRows = computed(() => jobs.items.map(job => {
  const inspectable = canInspect(job)
  const title = inspectable ? jobTitle(job) : job.pipeline
  const metadata = [
    ownerLabel(job),
    kindLabels[job.kind],
    providerLabels[job.provider] ?? job.provider,
    title !== job.pipeline ? job.pipeline : '',
  ].filter(Boolean).join(' · ')
  return { job, inspectable, title, metadata }
}))

const route = useRoute()
const toasts = useToasts()
const { downloading: downloadingArtifact, download: downloadArtifact } = useArtifactDownload()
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
const detailOpen = ref(false)
async function releaseSlot(id: string) {
  if (!window.confirm('已在远端确认任务结束或从未接单？释放名额后会继续派单。')) return
  try {
    await jobsApi.releaseSlot(id)
    await refresh(true)
  } catch (e) {
    toasts.push(errorMessage(e), 'error')
  }
}

const cancelOpen = ref(false)
const cancelTarget = ref<Job | null>(null)
const cancelling = ref(false)
const cancellingId = ref('')
const selecting = ref(false)
const { ids: jobIds, selected: selectedJobs, all: allJobs, available: eligibleJobs } = useSelection(() => jobs.items.filter(canDelete))
const selectedFiles = computed(() => selectedJobs.value.flatMap(job => job.artifacts))
const { ids: fileIds, selected: detailFiles, all: allFiles } = useSelection(() =>
  jobs.selected && canDelete(jobs.selected) ? jobs.selected.artifacts : [],
)
const maxBatch = 500
type DeleteTarget = { kind: 'jobs'; jobs: Job[]; artifacts: Artifact[] } | { kind: 'artifacts'; artifacts: Artifact[] }
const deleteTarget = shallowRef<DeleteTarget | null>(null)
const deleting = ref(false)
const deleteBytes = computed(() => deleteTarget.value?.artifacts.reduce((sum, file) => sum + file.size, 0) ?? 0)
const pruneOpen = ref(false)
const pruneDays = ref(30)
const pruning = ref(false)
const viewerJob = ref<Job | null>(null)
const viewerArtifact = ref<Artifact | null>(null)
const viewerThumbnailUrl = ref('')
const audioJobId = ref('')
const audioLoadingId = ref('')
const audioPlaying = ref(false)
const audioJob = ref<Job | null>(null)
const audioCurrent = ref(0)
const audioDuration = ref(0)
const selectedTitle = computed(() => (jobs.selected ? jobTitle(jobs.selected) : ''))
const viewerTitle = computed(() => (viewerJob.value ? jobTitle(viewerJob.value) : undefined))
let pollTimer: number | undefined
let stopped = false
let audioEl: HTMLAudioElement | null = null
let audioObjectUrl = ''
let audioRequest = 0

const statusOptions: { value: JobStatus | ''; label: string }[] = [
  { value: '', label: '全部' },
  { value: 'queued', label: '排队中' },
  { value: 'running', label: '运行中' },
  { value: 'succeeded', label: '已完成' },
  { value: 'failed', label: '失败' },
  { value: 'cancelled', label: '已取消' },
]

function refresh(silent = false) {
  return jobs.load(statusFilter.value || undefined, silent, mine.value)
    .then(async () => {
      // load already updates the selected job when it's on the current page.
      if (jobs.selected && !jobs.items.some((job) => job.id === jobs.selected?.id)) {
        await jobs.loadDetail(jobs.selected.id)
      }
    })
    .catch(() => undefined)
}

async function poll(silent = false) {
  if (!silent || !document.hidden) await refresh(silent)
  if (stopped) return
  const busy = jobs.selected?.status === 'running' || jobs.items.some((job) => job.status === 'running' || job.status === 'queued')
  pollTimer = window.setTimeout(() => poll(true), busy ? 2000 : 5000)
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

function openPreview(job: Job, thumbnailUrl = '') {
  const artifact = job.artifacts.find((item) => item.mediaType.startsWith('image/'))
    ?? job.artifacts.find((item) => item.mediaType.startsWith('video/'))
  if (!artifact) return
  viewerJob.value = job
  viewerThumbnailUrl.value = thumbnailUrl
  viewerArtifact.value = artifact
}

function closePreview() {
  viewerJob.value = null
  viewerArtifact.value = null
  viewerThumbnailUrl.value = ''
}

function audioArtifactOf(job: Job): Artifact | undefined {
  return job.artifacts.find((artifact) => artifact.mediaType.startsWith('audio/'))
}

function ensureAudioEl(): HTMLAudioElement {
  if (audioEl) return audioEl
  const element = new Audio()
  element.preload = 'metadata'
  element.addEventListener('timeupdate', () => { audioCurrent.value = element.currentTime })
  const syncDuration = () => {
    audioDuration.value = Number.isFinite(element.duration) ? element.duration : 0
  }
  element.addEventListener('loadedmetadata', syncDuration)
  element.addEventListener('durationchange', syncDuration)
  element.addEventListener('ended', () => {
    audioPlaying.value = false
    audioCurrent.value = audioDuration.value
  })
  audioEl = element
  return element
}

function stopAudio() {
  audioRequest += 1
  audioPlaying.value = false
  audioLoadingId.value = ''
  audioJob.value = null
  audioCurrent.value = 0
  if (audioEl) {
    audioEl.pause()
    audioEl.currentTime = 0
  }
}

function closeAudio() {
  stopAudio()
  audioJobId.value = ''
  audioDuration.value = 0
  if (audioEl) {
    audioEl.removeAttribute('src')
    audioEl.load()
  }
  if (audioObjectUrl) URL.revokeObjectURL(audioObjectUrl)
  audioObjectUrl = ''
}

async function playAudio(job: Job, artifact: Artifact) {
  const request = ++audioRequest
  audioLoadingId.value = job.id
  const element = ensureAudioEl()
  try {
    if (!(audioObjectUrl && audioJobId.value === job.id)) {
      const blob = await fetchArtifact(artifact.url)
      if (request !== audioRequest) return
      if (audioObjectUrl) URL.revokeObjectURL(audioObjectUrl)
      audioObjectUrl = URL.createObjectURL(blob)
      element.src = audioObjectUrl
      audioJobId.value = job.id
      audioDuration.value = 0
    }
    if (request !== audioRequest) return
    element.currentTime = 0
    audioCurrent.value = 0
    await element.play()
    if (request !== audioRequest) return
    audioJob.value = job
    audioPlaying.value = true
    audioDuration.value = Number.isFinite(element.duration) ? element.duration : audioDuration.value
  } catch (error) {
    if (request === audioRequest) {
      stopAudio()
      toasts.push(
        error instanceof DOMException && error.name === 'NotAllowedError'
          ? '浏览器拦截了音频播放，请再点一次播放按钮。'
          : errorMessage(error),
        'error',
      )
    }
  } finally {
    if (request === audioRequest) audioLoadingId.value = ''
  }
}

function seekAudio(seconds: number) {
  const element = audioEl
  if (!element || !Number.isFinite(seconds)) return
  const value = Math.max(0, audioDuration.value > 0 ? Math.min(seconds, audioDuration.value) : seconds)
  element.currentTime = value
  audioCurrent.value = value
}

async function toggleAudio(job: Job) {
  const artifact = audioArtifactOf(job)
  if (!artifact) return
  if (audioPlaying.value && audioJobId.value === job.id) {
    stopAudio()
    return
  }
  stopAudio()
  await playAudio(job, artifact)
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

function canDelete(job: Job): boolean {
  return canInspect(job) && !job.slotHeld && (job.status === 'succeeded' || job.status === 'failed' || job.status === 'cancelled')
}

function exitSelection() {
  selecting.value = false
  jobIds.value.clear()
}

function toggleSelection() {
  if (selecting.value) exitSelection()
  else selecting.value = true
}

// Freeze exactly what was shown at confirmation, independently of polling.
function requestDelete(...targets: Job[]) {
  if (!targets.length || targets.length > maxBatch || !targets.every(canDelete)) return
  deleteTarget.value = { kind: 'jobs', jobs: targets, artifacts: targets.flatMap(job => job.artifacts) }
}

function requestDeleteFiles(files: Artifact[]) {
  if (!files.length || files.length > maxBatch) return
  deleteTarget.value = { kind: 'artifacts', artifacts: [...files] }
}

function dismissDelete() {
  if (!deleting.value) deleteTarget.value = null
}

async function confirmDelete() {
  const target = deleteTarget.value
  if (!target || deleting.value) return
  deleting.value = true
  try {
    if (target.kind === 'jobs') {
      const ids = target.jobs.map(job => job.id)
      const close = jobs.selected && ids.includes(jobs.selected.id)
      await jobs.removeJobs(ids)
      if (close) closeDetail()
      toasts.push(`已删除 ${ids.length} 个任务及 ${target.artifacts.length} 个产物`, 'success')
    } else {
      const result = await jobs.removeArtifacts(target.artifacts.map(file => file.id))
      toasts.push(`已删除 ${result.artifacts} 个产物，释放约 ${formatBytes(result.reclaimedBytes)}，任务记录已保留`, 'success')
    }
    invalidateImages(target.artifacts.map(file => file.id))
    if (target.artifacts.some(file => file.jobId === audioJobId.value || file.jobId === audioLoadingId.value)) closeAudio()
    if (target.artifacts.some(file => file.id === viewerArtifact.value?.id)) closePreview()
    if (!detailOpen.value) exitSelection()
    fileIds.value.clear()
    deleteTarget.value = null
    void refresh(true)
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
    deleteTarget.value = null
    void refresh(true)
  } finally {
    deleting.value = false
  }
}

async function pruneHistory() {
  if (pruneDays.value < 1 || pruneDays.value > 36500) {
    toasts.push('保留天数必须在 1-36500 之间', 'error')
    return
  }
  pruning.value = true
  try {
    const result = await jobsApi.prune(pruneDays.value)
    if (result.artifacts > 0) clearImageCache()
    pruneOpen.value = false
    toasts.push(`已清理 ${result.jobs} 个任务、${result.artifacts} 个产物，释放约 ${formatBytes(result.reclaimedBytes)}`, 'success')
    if (jobs.selected && !jobs.selected.slotHeld && jobs.selected.finishedAt && Date.parse(jobs.selected.finishedAt) < Date.now() - pruneDays.value * 86400000) closeDetail()
    refresh(true)
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
  } finally {
    pruning.value = false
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

function downloadFirst(job: Job) {
  const artifact = job.artifacts[0]
  if (artifact) void downloadArtifact(artifact)
}

function hasAudioArtifact(job: Job): boolean {
  return job.artifacts.some((artifact) => artifact.mediaType.startsWith('audio/'))
}

watch([statusFilter, mine], () => {
  exitSelection()
  stopAudio()
  closePreview()
  jobs.items = []
  jobs.loaded = false
  refresh()
})

watch(viewMode, (value) => {
  try {
    localStorage.setItem(JOB_VIEW_STORAGE_KEY, value)
  } catch {
    // 浏览器禁用存储时只保留当前会话的切换。
  }
})

onMounted(async () => {
  void poll()
  if (typeof route.query.id === 'string') await openJobById(route.query.id)
})

onBeforeUnmount(() => {
  stopped = true
  window.clearTimeout(pollTimer)
  closeAudio()
  jobs.clearSelected()
})
</script>

<template>
  <div class="jobs-page page">
    <PageHeading :title="auth.isAdmin ? '任务中心' : '我的任务'" :count="jobs.loaded ? `本页 ${jobs.items.length} 个任务` : undefined"
      :loading="jobs.loading" :updated-at="jobs.updatedAt" @refresh="refresh()">
      <button v-if="auth.isAdmin && !mine" type="button" class="button button--secondary" :disabled="selecting" aria-haspopup="dialog" @click="pruneOpen = true"><Trash2 :size="15" />清理全站历史</button>
    </PageHeading>
    <div class="filter-bar job-filter-bar">
      <FilterTabs v-model="statusFilter" label="按任务状态筛选" :options="statusOptions" />
      <div class="job-filter-bar__right">
        <label v-if="auth.isAdmin" class="mine-toggle"><input v-model="mine" type="checkbox" />仅看我的</label>
        <button type="button" class="button button--secondary" :aria-pressed="selecting" :disabled="!selecting && (!eligibleJobs.length || jobs.loading)" @click="toggleSelection">
          <X v-if="selecting" :size="15" /><SquareCheck v-else :size="15" />{{ selecting ? '退出多选' : '多选' }}
        </button>
        <div class="view-toggle" role="group" aria-label="切换任务视图">
          <button type="button" :aria-pressed="viewMode === 'list'" title="列表视图" aria-label="列表视图" @click="viewMode = 'list'"><List :size="15" /><span>列表</span></button>
          <button type="button" :aria-pressed="viewMode === 'grid'" title="网格视图" aria-label="网格视图" @click="viewMode = 'grid'"><LayoutGrid :size="15" /><span>网格</span></button>
        </div>
      </div>
    </div>
    <section class="jobs-panel" :class="{ panel: viewMode === 'list' || !jobs.items.length }">
      <div v-if="selecting" class="selection-bar" role="group" aria-label="批量管理任务与产物">
        <label><input v-model="allJobs" type="checkbox" :indeterminate="!!selectedJobs.length && !allJobs" :disabled="!eligibleJobs.length" />全选本页可删除任务</label>
        <span aria-live="polite">已选 {{ selectedJobs.length }} 个任务 · {{ selectedFiles.length }} 个产物</span>
        <div class="selection-actions">
          <button class="button button--danger-ghost button--small" :disabled="!selectedFiles.length || selectedFiles.length > maxBatch || deleting" @click="requestDeleteFiles(selectedFiles)">仅删除产物</button>
          <button class="button button--danger button--small" :disabled="!selectedJobs.length || selectedJobs.length > maxBatch || deleting" @click="requestDelete(...selectedJobs)"><Trash2 :size="14" />删除任务与产物</button>
        </div>
        <small v-if="selectedFiles.length > maxBatch">仅删除产物时每批最多 {{ maxBatch }} 个，请减少选择。</small>
      </div>
      <ErrorState v-if="jobs.error" :message="jobs.error" @retry="refresh()" />
      <LoadingState v-if="jobs.loading && !jobs.loaded" label="正在获取任务列表…" />
      <template v-else-if="jobs.items.length">
        <div v-if="viewMode === 'list'" class="responsive-table-wrap">
          <table class="data-table responsive-table jobs-table">
            <thead>
              <tr>
                <th scope="col">任务</th>
                <th scope="col" class="job-state">状态</th>
                <th scope="col" class="job-node">执行节点</th>
                <th scope="col" class="job-attempt">尝试</th>
                <th scope="col" class="job-created">创建时间</th>
                <th scope="col" class="job-artifacts">产物</th>
                <th scope="col" class="job-actions align-right">操作</th>
              </tr>
            </thead>
            <tbody><tr v-for="{ job, inspectable, title, metadata } in listRows" :key="job.id" class="job-row" :class="{ 'is-picked': jobIds.has(job.id) }">
              <td data-label="任务" class="job-main">
                <div class="job-cell">
                  <input v-if="selecting && inspectable" v-model="jobIds" type="checkbox" :value="job.id" :disabled="!canDelete(job)" :aria-label="`选择任务 ${title} ${shortId(job.id)}`" />
                  <JobThumb v-if="inspectable" :job="job" :playing="audioPlaying && audioJobId === job.id" :loading="audioLoadingId === job.id" @preview="openPreview" @toggle-audio="toggleAudio" />
                  <span v-else class="job-thumb job-thumb--empty"><LockKeyhole :size="15" /></span>
                  <div class="job-cell__text">
                    <button v-if="inspectable" class="job-name-link" type="button" :title="`查看 ${title} 任务详情`" @click="openJob(job)">{{ title }}</button>
                    <strong v-else :title="title">{{ title }}</strong>
                    <span class="job-meta">
                      <span :title="metadata">{{ metadata }}</span>
                      <span class="mono" :title="job.id">{{ shortId(job.id) }}</span>
                    </span>
                    <JobProgress v-if="job.status === 'running' && job.progress" :progress="job.progress" />
                    <div v-if="inspectable && hasAudioArtifact(job)" class="job-cell__progress-slot">
                      <AudioProgress v-if="audioJob?.id === job.id" :current="audioCurrent" :duration="audioDuration" @seek="seekAudio" />
                    </div>
                  </div>
                </div>
              </td>
              <td data-label="状态" class="job-state">
                <div>
                  <StatusBadge :status="job.status" :label="jobStatusLabels[job.status]" />
                  <button v-if="inspectable && job.error" class="job-error-preview" :title="job.error" @click="openJob(job)">{{ job.error }}</button>
                </div>
              </td>
              <td data-label="执行节点" class="job-node">
                <div v-if="job.nodeId || job.hostId" class="node-assignment">
                  <span class="mono" :title="job.nodeId || undefined">{{ shortId(job.nodeId) }}</span>
                  <small :title="job.hostId || undefined">{{ job.hostId || '按槽位执行' }}</small>
                </div>
                <span v-else class="subtle">等待调度</span>
              </td>
              <td data-label="尝试" class="job-attempt"><span class="attempt-count">{{ job.attempt }} <span>/ {{ job.maxAttempts }}</span></span></td>
              <td data-label="创建时间" class="job-created"><time :datetime="job.createdAt" :title="formatDate(job.createdAt, true)">{{ formatDate(job.createdAt) }}</time></td>
              <td data-label="产物" class="job-artifacts"><button v-if="inspectable && job.artifacts.length" class="artifact-count" @click="openJob(job)"><FileBox :size="14" />{{ job.artifacts.length }} 个</button><span v-else class="subtle">—</span></td>
              <td data-label="操作" class="job-actions align-right">
                <div v-if="inspectable" class="table-actions">
                  <button v-if="job.artifacts.length" class="icon-button icon-button--small" :title="`下载 ${job.artifacts[0]?.name || '首个产物'}`" aria-label="下载首个产物" :disabled="downloadingArtifact === job.artifacts[0]?.id" @click="downloadFirst(job)">
                    <LoaderCircle v-if="downloadingArtifact === job.artifacts[0]?.id" class="spin" :size="16" /><Download v-else :size="16" />
                  </button>
                  <button class="icon-button icon-button--small" title="查看任务详情" aria-label="查看任务详情" @click="openJob(job)"><FileJson2 :size="16" /></button>
                  <button v-if="job.status === 'queued' || job.status === 'running'" class="icon-button icon-button--small icon-button--danger" title="取消任务" aria-label="取消任务" :disabled="cancellingId === job.id" @click="requestCancel(job)">
                    <LoaderCircle v-if="cancellingId === job.id" class="spin" :size="16" /><Ban v-else :size="16" />
                  </button>
                  <button v-if="canDelete(job) && !selecting" class="icon-button icon-button--small icon-button--danger" title="删除任务与产物" aria-label="删除任务与产物" :disabled="deleting" @click="requestDelete(job)"><Trash2 :size="16" /></button>
                </div>
                <button v-else-if="auth.isAdmin && job.slotHeld" class="text-button" @click="releaseSlot(job.id)">释放名额</button>
                <span v-else class="subtle">仅本人可操作</span>
              </td>
            </tr></tbody>
          </table>
        </div>
        <div v-else class="job-grid">
          <JobGridCard v-for="job in jobs.items" :key="job.id" :job="job" :selecting="selecting" :class="{ 'is-picked': jobIds.has(job.id) }"
            :monitor-only="!canInspect(job)" :owner-label="ownerLabel(job)"
            :audio-playing="audioPlaying && audioJobId === job.id" :audio-loading="audioLoadingId === job.id" :audio-active="audioJob?.id === job.id" :audio-current="audioJob?.id === job.id ? audioCurrent : 0" :audio-duration="audioJob?.id === job.id ? audioDuration : 0"
            @open="openJob" @preview="openPreview" @toggle-audio="toggleAudio" @seek-audio="seekAudio">
            <template #actions>
              <button v-if="auth.isAdmin && !canInspect(job) && job.slotHeld" class="text-button" @click="releaseSlot(job.id)">释放名额</button>
            </template>
            <template #selection>
              <label class="card-pick" :class="{ locked: !canDelete(job) }" :title="canDelete(job) ? '选择任务' : '正在执行或仍保留恢复名额，不能删除'">
                <input v-model="jobIds" type="checkbox" :value="job.id" :disabled="!canDelete(job)" :aria-label="`选择任务 ${jobTitle(job)} ${shortId(job.id)}`" />
              </label>
            </template>
          </JobGridCard>
        </div>
      </template>
      <EmptyState v-else-if="!jobs.error && statusFilter" title="当前筛选下没有任务" description="任务状态可能已变化，也可以切换到其他状态查看。" :icon="ListFilter"><button class="button button--secondary button--small" @click="statusFilter = ''">查看全部任务</button></EmptyState>
      <EmptyState v-else-if="!jobs.error" title="还没有任务记录" description="通过 Mahoujin API 或 Skill 提交任务后，执行状态和生成产物会显示在这里。" :icon="ListTodo" />
    </section>

    <AppModal :open="detailOpen" title="任务详情" :description="jobs.selected?.id" width="large" @close="closeDetail">
      <LoadingState v-if="jobs.detailLoading && !jobs.selected" label="正在读取任务详情…" />
      <div v-else-if="jobs.selected" class="job-detail">
        <div class="job-detail__hero"><div><span class="job-detail__pipeline-icon"><Braces :size="24" /></span><div><h3>{{ selectedTitle }}</h3><p><template v-if="selectedTitle !== jobs.selected.pipeline">{{ jobs.selected.pipeline }} · </template>{{ kindLabels[jobs.selected.kind] }} · {{ providerLabels[jobs.selected.provider] ?? jobs.selected.provider }}</p></div></div><StatusBadge :status="jobs.selected.status" :label="jobStatusLabels[jobs.selected.status]" /></div>
        <JobProgress v-if="jobs.selected.status === 'running' && jobs.selected.progress" :progress="jobs.selected.progress" detailed />
        <div v-if="jobs.detailLoading" class="detail-updating"><span class="spinner" />正在同步最新状态…</div>
        <div v-if="jobs.selected.error" class="job-failure"><CircleAlert :size="20" /><div><strong>失败原因</strong><p>{{ jobs.selected.error }}</p></div></div>
        <button v-if="auth.isAdmin && jobs.selected.slotHeld" class="button button--secondary" @click="releaseSlot(jobs.selected.id)">确认远端状态并释放并发名额</button>
        <div class="detail-grid">
          <div><span><Hash :size="13" />管线版本</span><strong class="mono" :title="jobs.selected.pipelineRevision">{{ jobs.selected.pipelineRevision.slice(0, 12) }}</strong></div>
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
        <section class="job-artifacts">
          <div class="section-heading"><h3><FileBox :size="18" />生成产物</h3><span class="panel__header-badge">{{ jobs.selected.artifacts.length }} 个文件</span></div>
          <div v-if="jobs.selected.artifacts.length" class="artifact-list">
            <div v-if="canDelete(jobs.selected)" class="selection-bar">
              <label><input v-model="allFiles" type="checkbox" :indeterminate="!!detailFiles.length && !allFiles" />全选产物</label>
              <span>已选 {{ detailFiles.length }} 个</span>
              <button class="button button--danger-ghost button--small selection-actions" :disabled="!detailFiles.length || detailFiles.length > maxBatch || deleting" @click="requestDeleteFiles(detailFiles)">删除所选产物</button>
              <small v-if="detailFiles.length > maxBatch">每批最多 {{ maxBatch }} 个，请减少选择。</small>
            </div>
            <ArtifactItem v-for="artifact in jobs.selected.artifacts" :key="artifact.id" :artifact="artifact" :class="{ 'is-picked': fileIds.has(artifact.id) }">
              <template #selection><input v-if="canDelete(jobs.selected)" v-model="fileIds" type="checkbox" :value="artifact.id" :aria-label="`选择产物 ${artifact.name}`" /></template>
            </ArtifactItem>
          </div>
          <div v-else class="artifact-empty"><FileBox :size="24" /><strong>暂无生成产物</strong><span>{{ jobs.selected.status === 'succeeded' ? '此任务没有保留的产物。' : '任务成功完成后，产物将显示在这里。' }}</span></div>
        </section>
      </div>
      <template #footer><button v-if="jobs.selected && canDelete(jobs.selected)" class="button button--danger-ghost" :disabled="deleting || !!detailFiles.length" :title="detailFiles.length ? '请先取消已选产物，再删除整个任务' : undefined" @click="requestDelete(jobs.selected)"><Trash2 :size="16" />删除任务与产物</button><button v-if="jobs.selected && (jobs.selected.status === 'queued' || jobs.selected.status === 'running')" class="button button--danger-ghost" :disabled="cancelling" @click="requestCancel(jobs.selected)"><Ban :size="16" />取消任务</button><button class="button button--secondary" @click="closeDetail"><X :size="16" />关闭</button></template>
    </AppModal>

    <AppModal :open="cancelOpen" title="取消任务" width="small" @close="cancelOpen = false">
      <div class="confirm-content"><span class="confirm-content__icon"><Ban :size="24" /></span><p>确定取消任务 <strong class="mono">{{ shortId(cancelTarget?.id ?? '') }}</strong> 吗？</p><span>排队任务会被移出队列；运行中的任务将由服务端尝试终止。</span></div>
      <template #footer><button class="button button--secondary" @click="cancelOpen = false">保留任务</button><button class="button button--danger" :disabled="cancelling" @click="cancel"><LoaderCircle v-if="cancelling" class="spin" :size="16" />确认取消</button></template>
    </AppModal>

    <AppModal :open="!!deleteTarget" :title="deleteTarget?.kind === 'artifacts' ? '仅删除产物' : '删除任务与产物'" width="small" @close="dismissDelete">
      <div v-if="deleteTarget" class="confirm-content">
        <span class="confirm-content__icon confirm-content__icon--danger"><Trash2 :size="24" /></span>
        <template v-if="deleteTarget.kind === 'artifacts'">
          <p>确定永久删除 <strong>{{ deleteTarget.artifacts.length }} 个产物</strong>（{{ formatBytes(deleteBytes) }}）？</p>
          <ul class="delete-summary"><li v-for="file in deleteTarget.artifacts" :key="file.id">{{ file.name }} · {{ shortId(file.jobId) }}</li></ul>
          <span>保留任务记录、输入文件及未选中的产物。此操作不可撤销。</span>
        </template>
        <template v-else>
          <p>确定永久删除 <strong>{{ deleteTarget.jobs.length }} 个任务</strong>及其 <strong>{{ deleteTarget.artifacts.length }} 个产物</strong>？</p>
          <ul class="delete-summary"><li v-for="job in deleteTarget.jobs" :key="job.id">{{ jobTitle(job) }} · {{ shortId(job.id) }}</li></ul>
          <span>任务记录、全部关联产物及不再被其他任务引用的输入文件都会被删除。此操作不可撤销。</span>
        </template>
      </div>
      <template #footer><button class="button button--secondary" :disabled="deleting" @click="dismissDelete">取消</button><button class="button button--danger" :disabled="deleting" @click="confirmDelete"><LoaderCircle v-if="deleting" class="spin" :size="16" />确认删除</button></template>
    </AppModal>

    <AppModal :open="pruneOpen" title="清理所有用户的任务历史" width="small" @close="pruneOpen = false">
      <div class="confirm-content"><span class="confirm-content__icon"><Trash2 :size="24" /></span><p>清理完成时间早于指定天数的终态任务。</p><span>排队、运行中和仍保留恢复名额的任务不会删除。每次最多清理 500 个任务，可重复执行。</span><label class="prune-days">保留最近 <input v-model.number="pruneDays" class="input" type="number" min="1" max="36500" /> 天的历史</label></div>
      <template #footer><button class="button button--secondary" :disabled="pruning" @click="pruneOpen = false">取消</button><button class="button button--danger" :disabled="pruning" @click="pruneHistory"><LoaderCircle v-if="pruning" class="spin" :size="16" />确认清理</button></template>
    </AppModal>

    <MediaViewer :artifact="viewerArtifact" :thumbnail-url="viewerThumbnailUrl" :title="viewerTitle" @close="closePreview" />
  </div>
</template>

<style scoped>
/* Keep the selection actions visible when reviewing a long list of results. */
.jobs-panel.panel { overflow: clip; }
.jobs-panel:not(.panel) > .selection-bar { margin-bottom: 14px; border: 1px solid var(--border); border-radius: var(--radius); background: var(--surface); }
.jobs-panel > .selection-bar { position: sticky; top: 61px; z-index: 4; box-shadow: var(--shadow); }
@media (max-width: 860px) { .jobs-panel > .selection-bar { top: 95px; } }
.artifact-list > .selection-bar { position: sticky; top: 0; z-index: 1; border-radius: 8px; }
.job-filter-bar, .job-filter-bar__right { flex-wrap: wrap; }
.mine-toggle { display: flex; align-items: center; gap: 6px; font-size: 13px; cursor: pointer; }
.selection-bar, .selection-bar label, .selection-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.selection-bar { padding: 10px 14px; color: var(--text-2); font-size: 12px; background: var(--surface-2); border-bottom: 1px solid var(--border-soft); }
.selection-bar label { cursor: pointer; font-weight: 500; }
.selection-bar span { color: var(--muted); }
.selection-bar small { width: 100%; color: var(--red); }
.selection-actions { margin-left: auto; }
input[type=checkbox] { width: 16px; height: 16px; margin: 0; accent-color: var(--accent); flex-shrink: 0; }
input[type=checkbox]:enabled { cursor: pointer; }
.job-card.is-picked, .artifact-item.is-picked { border-color: var(--accent); box-shadow: 0 0 0 1px var(--accent); }
.jobs-table tbody .is-picked { background: var(--accent-soft); }
.card-pick { position: absolute; inset: 0; display: flex; justify-content: flex-end; padding: 12px; cursor: pointer; }
.card-pick.locked { cursor: not-allowed; background: rgb(120 120 128 / 10%); }
.card-pick input { width: 20px; height: 20px; box-shadow: 0 0 0 3px var(--surface); border-radius: 2px; }
.delete-summary { width: 100%; max-height: 140px; overflow: auto; list-style: none; margin: 10px 0; padding: 8px 12px; border-radius: 8px; background: var(--surface-2); text-align: left; font-size: 12px; overflow-wrap: anywhere; }
.prune-days { display: flex; align-items: center; justify-content: center; gap: 8px; margin-top: 18px; }
.prune-days input { width: 100px; }
</style>
