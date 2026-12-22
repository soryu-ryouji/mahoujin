<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { CircleAlert, Download, Eye, EyeOff, File, FileAudio, FileImage, FileVideo, LoaderCircle } from 'lucide-vue-next'
import type { Artifact } from '../types'
import { fetchArtifact } from '../api'
import { errorMessage, formatBytes, saveBlob } from '../utils/format'
import { useToasts } from '../utils/toast'

const props = defineProps<{ artifact: Artifact }>()
const toasts = useToasts()
const blob = ref<Blob | null>(null)
const objectUrl = ref('')
const previewOpen = ref(false)
const previewLoading = ref(false)
const previewError = ref('')
const downloading = ref(false)
let disposed = false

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

async function loadPreview() {
  if (!canPreview.value) return
  previewOpen.value = true
  if (blob.value) return
  previewLoading.value = true
  previewError.value = ''
  try {
    const content = await fetchArtifact(props.artifact.url)
    if (disposed) return
    blob.value = content
    objectUrl.value = URL.createObjectURL(content)
  } catch (error) {
    previewError.value = errorMessage(error)
  } finally {
    previewLoading.value = false
  }
}

function togglePreview() {
  if (previewOpen.value) previewOpen.value = false
  else void loadPreview()
}

async function download() {
  downloading.value = true
  try {
    const content = blob.value ?? (await fetchArtifact(props.artifact.url))
    blob.value = content
    saveBlob(content, props.artifact.name || `artifact-${props.artifact.id}`)
    toasts.push(`已开始下载 ${props.artifact.name}`, 'success')
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
  } finally {
    downloading.value = false
  }
}

onBeforeUnmount(() => {
  disposed = true
  if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
})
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
        <button class="icon-button icon-button--small" type="button" title="下载产物" aria-label="下载产物" :disabled="downloading" @click="download">
          <LoaderCircle v-if="downloading" class="spin" :size="17" />
          <Download v-else :size="17" />
        </button>
      </div>
    </div>
    <div v-if="previewOpen" class="artifact-item__preview">
      <div v-if="previewLoading" class="artifact-item__loading"><span class="spinner" />正在通过鉴权请求加载…</div>
      <div v-else-if="previewError" class="artifact-item__error">
        <CircleAlert :size="17" /><span>{{ previewError }}</span>
        <button class="text-button" type="button" @click="loadPreview">重试</button>
      </div>
      <template v-else-if="objectUrl">
        <img v-if="isImage" :src="objectUrl" :alt="artifact.name" @click="previewOpen = !previewOpen" />
        <audio v-else-if="isAudio" :src="objectUrl" controls preload="metadata" />
        <video v-else-if="isVideo" :src="objectUrl" controls preload="metadata" />
      </template>
    </div>
  </article>
</template>
