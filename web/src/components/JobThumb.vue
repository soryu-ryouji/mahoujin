<script setup lang="ts">
import { computed, ref } from 'vue'
import { FileBox, FileImage, FileVideo, LoaderCircle, Pause, Play } from 'lucide-vue-next'
import { useArtifactThumbnail } from '../composables/useArtifactThumbnail'
import type { Artifact, Job } from '../types'
import { coverArt } from '../utils/coverArt'

const props = defineProps<{ job: Job; playing?: boolean; loading?: boolean }>()
const emit = defineEmits<{ preview: [job: Job, thumbnailUrl?: string]; toggleAudio: [job: Job] }>()

const element = ref<HTMLButtonElement | null>(null)

const imageArtifact = computed<Artifact | undefined>(() =>
  props.job.artifacts.find((artifact) => artifact.mediaType.startsWith('image/')),
)
const videoArtifact = computed<Artifact | undefined>(() =>
  props.job.artifacts.find((artifact) => artifact.mediaType.startsWith('video/')),
)
const audioArtifact = computed<Artifact | undefined>(() =>
  props.job.artifacts.find((artifact) => artifact.mediaType.startsWith('audio/')),
)
const previewArtifact = computed(() => imageArtifact.value ?? videoArtifact.value)
const audioOnly = computed(() => Boolean(audioArtifact.value) && !previewArtifact.value)
const interactive = computed(() => Boolean(previewArtifact.value || audioArtifact.value))
const coverUrl = computed(() => (audioOnly.value ? coverArt(props.job.id, 128) : ''))
const label = computed(() => {
  if (audioOnly.value) return props.playing ? '停止播放音频' : '播放音频'
  return imageArtifact.value ? '查看图片大图' : '播放视频'
})

const { objectUrl, loading: thumbnailLoading, failed: thumbnailFailed } = useArtifactThumbnail(
  () => imageArtifact.value,
  element,
  128,
)

function activate() {
  if (audioOnly.value) emit('toggleAudio', props.job)
  else if (previewArtifact.value) emit('preview', props.job, objectUrl.value || undefined)
}
</script>

<template>
  <button
    v-if="interactive"
    ref="element"
    type="button"
    class="job-thumb"
    :class="{ 'job-thumb--audio': audioOnly, 'job-thumb--playing': playing }"
    :title="label"
    :aria-label="label"
    @click.stop="activate"
  >
    <img v-if="objectUrl || audioOnly" :src="audioOnly ? coverUrl : objectUrl" :alt="audioOnly ? '' : imageArtifact?.name || job.pipeline" decoding="async" loading="lazy" />
    <span v-if="audioOnly" class="job-thumb__audio-overlay">
      <LoaderCircle v-if="loading" class="spin" :size="14" />
      <Pause v-else-if="playing" :size="14" />
      <Play v-else :size="14" />
    </span>
    <span v-else-if="!objectUrl" class="job-thumb__icon">
      <FileVideo v-if="videoArtifact" :size="15" />
      <LoaderCircle v-else-if="thumbnailLoading" class="spin" :size="15" />
      <FileImage v-else-if="!thumbnailFailed" :size="15" />
      <FileBox v-else :size="15" />
    </span>
  </button>
  <span v-else class="job-thumb job-thumb--empty" aria-hidden="true"><FileBox :size="15" /></span>
</template>
