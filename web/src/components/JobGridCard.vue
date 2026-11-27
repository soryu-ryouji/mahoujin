<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { CircleAlert, FileAudio, FileBox, FileImage, FileVideo, LoaderCircle } from 'lucide-vue-next'
import StatusBadge from './StatusBadge.vue'
import { fetchArtifact } from '../api'
import type { Artifact, Job } from '../types'
import { formatDate, jobStatusLabels, kindLabels, providerLabels, shortId } from '../utils/format'

const props = defineProps<{ job: Job }>()
const emit = defineEmits<{ open: [job: Job] }>()

const mediaEl = ref<HTMLElement | null>(null)
const objectUrl = ref('')
const thumbnailLoading = ref(false)
const thumbnailFailed = ref(false)
let observer: IntersectionObserver | undefined
let loadedArtifactId = ''

const imageArtifact = computed<Artifact | undefined>(() =>
  props.job.artifacts.find((artifact) => artifact.mediaType.startsWith('image/')),
)
const mediaArtifact = computed<Artifact | undefined>(() => imageArtifact.value ?? props.job.artifacts[0])
const hasImage = computed(() => Boolean(imageArtifact.value))
const isAudio = computed(() => mediaArtifact.value?.mediaType.startsWith('audio/') ?? false)
const isVideo = computed(() => mediaArtifact.value?.mediaType.startsWith('video/') ?? false)
const artifactCount = computed(() => props.job.artifacts.length)
const extraCount = computed(() => Math.max(0, artifactCount.value - 1))

const statusIcon = computed(() => {
  if (props.job.status === 'failed' || props.job.status === 'cancelled') return CircleAlert
  if (props.job.status === 'running' || props.job.status === 'queued') return LoaderCircle
  return FileBox
})

const statusText = computed(() => {
  if (props.job.status === 'running') return '生成中…'
  if (props.job.status === 'queued') return '排队中'
  if (props.job.status === 'failed') return '生成失败'
  if (props.job.status === 'cancelled') return '已取消'
  return '暂无产物'
})

async function loadThumbnail() {
  const artifact = imageArtifact.value
  if (!artifact || loadedArtifactId === artifact.id) return
  thumbnailLoading.value = true
  thumbnailFailed.value = false
  try {
    const blob = await fetchArtifact(artifact.url)
    if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
    objectUrl.value = URL.createObjectURL(blob)
    loadedArtifactId = artifact.id
  } catch {
    thumbnailFailed.value = true
  } finally {
    thumbnailLoading.value = false
  }
}

function observeThumbnail() {
  if (!imageArtifact.value) return
  if (typeof IntersectionObserver === 'undefined') {
    void loadThumbnail()
    return
  }
  observer?.disconnect()
  observer = new IntersectionObserver((entries) => {
    if (!entries.some((entry) => entry.isIntersecting)) return
    observer?.disconnect()
    observer = undefined
    void loadThumbnail()
  }, { rootMargin: '250px' })
  if (mediaEl.value) observer.observe(mediaEl.value)
}

watch(
  () => imageArtifact.value?.id,
  () => {
    if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
    objectUrl.value = ''
    loadedArtifactId = ''
    thumbnailFailed.value = false
    observeThumbnail()
  },
)

onMounted(observeThumbnail)
onBeforeUnmount(() => {
  observer?.disconnect()
  if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
})
</script>

<template>
  <article
    class="job-card"
    :class="`job-card--${job.status}`"
    role="button"
    tabindex="0"
    :aria-label="`${job.pipeline} ${jobStatusLabels[job.status]}`"
    :title="job.error || job.pipeline"
    @click="emit('open', job)"
    @keydown.enter="emit('open', job)"
    @keydown.space.prevent="emit('open', job)"
  >
    <div ref="mediaEl" class="job-card__media">
      <img v-if="objectUrl" :src="objectUrl" :alt="imageArtifact?.name || job.pipeline" loading="lazy" />
      <div v-else-if="thumbnailLoading" class="job-card__placeholder"><span class="spinner" /><span>加载缩略图…</span></div>
      <div v-else-if="isAudio" class="job-card__placeholder"><FileAudio :size="30" :stroke-width="1.5" /><span>音频产物</span></div>
      <div v-else-if="isVideo" class="job-card__placeholder"><FileVideo :size="30" :stroke-width="1.5" /><span>视频产物</span></div>
      <div v-else-if="thumbnailFailed" class="job-card__placeholder"><FileImage :size="30" :stroke-width="1.5" /><span>缩略图加载失败</span></div>
      <div v-else-if="hasImage" class="job-card__placeholder"><FileImage :size="30" :stroke-width="1.5" /><span>图片产物</span></div>
      <div v-else class="job-card__placeholder">
        <component :is="statusIcon" :size="30" :stroke-width="1.5" :class="{ spin: job.status === 'running' }" />
        <span>{{ statusText }}</span>
      </div>
      <StatusBadge class="job-card__status" :status="job.status" :label="jobStatusLabels[job.status]" />
      <span v-if="extraCount" class="job-card__count">+{{ extraCount }}</span>
    </div>
    <div class="job-card__body">
      <div class="job-card__title">
        <strong>{{ job.pipeline }}</strong>
        <span>{{ kindLabels[job.kind] }} · {{ providerLabels[job.provider] }}</span>
      </div>
      <div class="job-card__meta">
        <span class="mono">{{ shortId(job.id) }}</span>
        <span>{{ formatDate(job.createdAt) }}</span>
      </div>
      <div class="job-card__meta">
        <span>{{ job.hostId || '等待调度' }}</span>
        <span>{{ artifactCount }} 个产物</span>
      </div>
    </div>
  </article>
</template>
