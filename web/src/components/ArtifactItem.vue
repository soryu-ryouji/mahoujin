<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { CircleAlert, Download, Eye, EyeOff, File, FileAudio, FileImage, FileVideo, LoaderCircle } from 'lucide-vue-next'
import type { Artifact } from '../types'
import { useArtifactPreview } from '../composables/useArtifactPreview'
import { formatBytes } from '../utils/format'

const props = defineProps<{ artifact: Artifact }>()
const previewOpen = ref(false)
const mediaRequested = ref(false)
watch(() => props.artifact.id, () => { previewOpen.value = mediaRequested.value = false })
const { objectUrl, loading, loadError, retry, downloading, downloadOriginal } = useArtifactPreview(
  () => props.artifact,
  () => previewOpen.value || mediaRequested.value,
)

const isImage = computed(() => props.artifact.mediaType.startsWith('image/'))
const isAudio = computed(() => props.artifact.mediaType.startsWith('audio/'))
const isVideo = computed(() => props.artifact.mediaType.startsWith('video/'))
const canPreview = computed(() => isImage.value || isAudio.value || isVideo.value)
const icon = computed(() => {
  if (isImage.value) return FileImage
  if (isAudio.value) return FileAudio
  if (isVideo.value) return FileVideo
  return File
})

function togglePreview() {
  previewOpen.value = !previewOpen.value
  // Audio and video are not in the image cache. Retain their URL when collapsed.
  if (previewOpen.value && !isImage.value) mediaRequested.value = true
}
</script>

<template>
  <article class="artifact-item">
    <div class="artifact-item__summary">
      <slot name="selection" />
      <div class="artifact-item__icon"><component :is="icon" :size="21" /></div>
      <div class="artifact-item__meta">
        <strong :title="artifact.name">{{ artifact.name }}</strong>
        <span>{{ artifact.mediaType || '未知类型' }} · {{ formatBytes(artifact.size) }}</span>
      </div>
      <div class="artifact-item__actions">
        <button
          v-if="canPreview"
          class="icon-button icon-button--small"
          type="button"
          :title="previewOpen ? '收起预览' : '查看产物'"
          :aria-label="previewOpen ? '收起预览' : '查看产物'"
          @click="togglePreview"
        >
          <EyeOff v-if="previewOpen" :size="17" />
          <Eye v-else :size="17" />
        </button>
        <button class="icon-button icon-button--small" type="button" title="下载产物" aria-label="下载产物" :disabled="!!downloading" @click="downloadOriginal">
          <LoaderCircle v-if="downloading" class="spin" :size="17" />
          <Download v-else :size="17" />
        </button>
      </div>
    </div>
    <div v-if="previewOpen" class="artifact-item__preview">
      <div v-if="loading" class="artifact-item__loading"><span class="spinner" />{{ isImage ? '正在加载原图…' : '正在加载…' }}</div>
      <div v-else-if="loadError" class="artifact-item__error">
        <CircleAlert :size="17" /><span>{{ loadError }}</span>
        <button class="text-button" type="button" @click="retry">重试</button>
      </div>
      <template v-else-if="objectUrl">
        <img v-if="isImage" :src="objectUrl" :alt="artifact.name" decoding="async" @click="previewOpen = false" />
        <audio v-else-if="isAudio" :src="objectUrl" controls preload="metadata" />
        <video v-else-if="isVideo" :src="objectUrl" controls preload="metadata" />
      </template>
    </div>
  </article>
</template>
