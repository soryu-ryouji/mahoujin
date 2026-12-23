<script setup lang="ts">
import { computed, ref } from 'vue'
import { ChevronRight, CircleAlert, Clock3, Download, FileBox, FileImage, LoaderCircle, LockKeyhole, Maximize2, Pause, Play } from 'lucide-vue-next'
import AudioProgress from './AudioProgress.vue'
import JobProgress from './JobProgress.vue'
import StatusBadge from './StatusBadge.vue'
import { useArtifactDownload } from '../composables/useArtifactDownload'
import { useArtifactThumbnail } from '../composables/useArtifactThumbnail'
import type { Artifact, Job } from '../types'
import { coverArt } from '../utils/coverArt'
import { formatDate, jobStatusLabels, jobTitle, kindLabels, providerLabels, shortId } from '../utils/format'

const props = defineProps<{ job: Job; ownerLabel?: string; monitorOnly?: boolean; selecting?: boolean; audioPlaying?: boolean; audioLoading?: boolean; audioActive?: boolean; audioCurrent?: number; audioDuration?: number }>()
const emit = defineEmits<{ open: [job: Job]; preview: [job: Job, thumbnailUrl?: string]; toggleAudio: [job: Job]; seekAudio: [seconds: number] }>()
const { downloading, download } = useArtifactDownload()

const mediaEl = ref<HTMLElement | null>(null)
const artifacts = computed(() => props.monitorOnly ? [] : props.job.artifacts)

const imageArtifact = computed<Artifact | undefined>(() =>
  artifacts.value.find((artifact) => artifact.mediaType.startsWith('image/')),
)
const videoArtifact = computed<Artifact | undefined>(() =>
  artifacts.value.find((artifact) => artifact.mediaType.startsWith('video/')),
)
const audioArtifact = computed<Artifact | undefined>(() =>
  artifacts.value.find((artifact) => artifact.mediaType.startsWith('audio/')),
)
const previewArtifact = computed(() => imageArtifact.value ?? videoArtifact.value)
const audioOnly = computed(() => Boolean(audioArtifact.value) && !previewArtifact.value)
const mediaInteractive = computed(() => !props.selecting && Boolean(previewArtifact.value || audioOnly.value))
const artifactCount = computed(() => artifacts.value.length)
const extraCount = computed(() => Math.max(0, artifactCount.value - 1))
const coverUrl = computed(() => (audioOnly.value ? coverArt(props.job.id, 512) : ''))
const displayTitle = computed(() => props.monitorOnly ? props.job.pipeline : jobTitle(props.job))
const hasCustomTitle = computed(() => displayTitle.value !== props.job.pipeline)
const primaryArtifact = computed<Artifact | undefined>(() => previewArtifact.value ?? artifacts.value[0])

const mediaLabel = computed(() => {
  if (audioOnly.value) return props.audioPlaying ? '停止播放音频' : '播放音频'
  return imageArtifact.value ? '查看图片大图' : '播放视频'
})

const statusIcon = computed(() => {
  if (props.job.status === 'failed' || props.job.status === 'cancelled') return CircleAlert
  if (props.job.status === 'queued') return Clock3
  if (props.job.status === 'running') return LoaderCircle
  return FileBox
})

const statusText = computed(() => {
  if (props.job.status === 'running') return '生成中…'
  if (props.job.status === 'queued') return '等待分配执行节点'
  if (props.job.status === 'failed') return props.job.error || '生成失败'
  if (props.job.status === 'cancelled') return '已取消'
  return '暂无产物'
})

const { objectUrl, loading: thumbnailLoading, failed: thumbnailFailed } = useArtifactThumbnail(
  () => imageArtifact.value,
  mediaEl,
  480,
)

function activateMedia() {
  if (audioOnly.value) emit('toggleAudio', props.job)
  else if (previewArtifact.value) emit('preview', props.job, objectUrl.value || undefined)
}

function downloadPrimary() {
  const artifact = primaryArtifact.value
  if (artifact) void download(artifact)
}
</script>

<template>
  <article class="job-card" :class="`job-card--${job.status}`" :title="monitorOnly ? displayTitle : job.error || displayTitle">
    <div
      ref="mediaEl"
      class="job-card__media"
      :class="{ 'job-card__media--interactive': mediaInteractive, 'job-card__media--audio': audioOnly, 'job-card__media--empty': !audioOnly && !previewArtifact }"
      :role="mediaInteractive ? 'button' : undefined"
      :tabindex="mediaInteractive ? 0 : undefined"
      :aria-label="mediaInteractive ? mediaLabel : undefined"
      @click="mediaInteractive && activateMedia()"
      @keydown.enter.self="mediaInteractive && activateMedia()"
      @keydown.space.self.prevent="mediaInteractive && activateMedia()"
    >
      <div v-if="monitorOnly" class="job-card__placeholder">
        <LockKeyhole :size="26" :stroke-width="1.5" />
        <span class="job-card__message">仅本人可查看详情</span>
        <JobProgress v-if="job.status === 'running' && job.progress" :progress="job.progress" />
      </div>
      <img v-else-if="objectUrl" :src="objectUrl" :alt="imageArtifact?.name || job.pipeline" loading="lazy" decoding="async" />
      <div v-else-if="audioOnly" class="job-card__audio">
        <img :src="coverUrl" alt="" />
        <span class="job-card__audio-shade" aria-hidden="true" />
        <span class="job-card__play">
          <span v-if="audioLoading" class="spinner" />
          <component :is="audioPlaying ? Pause : Play" v-else :size="26" />
        </span>
        <span class="job-card__audio-label">{{ audioPlaying ? '播放中 · 点击停止' : '点击播放音频' }}</span>
      </div>
      <div v-else-if="videoArtifact" class="job-card__placeholder"><Play :size="30" :stroke-width="1.5" /><span>点击播放视频</span></div>
      <div v-else-if="thumbnailLoading" class="job-card__placeholder"><span class="spinner" /><span>加载缩略图…</span></div>
      <div v-else-if="thumbnailFailed" class="job-card__placeholder"><FileImage :size="30" :stroke-width="1.5" /><span>缩略图不可用，点击查看原图</span></div>
      <div v-else-if="imageArtifact" class="job-card__placeholder"><FileImage :size="30" :stroke-width="1.5" /><span>点击查看大图</span></div>
      <div v-else class="job-card__placeholder">
        <component :is="statusIcon" :size="30" :stroke-width="1.5" :class="{ spin: job.status === 'running' }" />
        <JobProgress v-if="job.status === 'running' && job.progress" :progress="job.progress" />
        <span v-else class="job-card__message">{{ statusText }}</span>
      </div>
      <StatusBadge class="job-card__status" :status="job.status" :label="jobStatusLabels[job.status]" />
      <span v-if="extraCount" class="job-card__count">+{{ extraCount }}</span>
      <slot v-if="selecting && !monitorOnly" name="selection" />
      <span v-else-if="previewArtifact" class="job-card__zoom"><Maximize2 :size="13" /></span>
    </div>
    <div class="job-card__body">
      <AudioProgress v-if="audioArtifact && audioActive" :current="audioCurrent ?? 0" :duration="audioDuration ?? 0" @seek="emit('seekAudio', $event)" />
      <div class="job-card__title">
        <strong v-if="monitorOnly" class="job-card__name"><span>{{ displayTitle }}</span></strong>
        <button v-else class="job-card__name" type="button" aria-haspopup="dialog" :title="`查看 ${displayTitle} 任务详情`" @click="emit('open', job)">
          <span>{{ displayTitle }}</span><ChevronRight :size="16" />
        </button>
        <span><template v-if="ownerLabel">{{ ownerLabel }} · </template><template v-if="hasCustomTitle">{{ job.pipeline }} · </template>{{ kindLabels[job.kind] }} · {{ providerLabels[job.provider] }}</span>
      </div>
      <div class="job-card__meta">
        <span class="mono">{{ shortId(job.id) }}</span>
        <span>{{ formatDate(job.createdAt) }}</span>
      </div>
      <div class="job-card__actions">
        <span>{{ job.hostId || (job.status === 'queued' ? '等待调度' : '—') }}<template v-if="artifactCount"> · {{ artifactCount }} 个产物</template></span>
        <slot name="actions" />
        <button v-if="primaryArtifact" class="job-card__download" type="button" :title="`下载 ${primaryArtifact.name}`" :disabled="downloading === primaryArtifact.id" @click="downloadPrimary">
          <LoaderCircle v-if="downloading === primaryArtifact.id" class="spin" :size="13" />
          <Download v-else :size="13" />
          <span>下载</span>
        </button>
      </div>
    </div>
  </article>
</template>
