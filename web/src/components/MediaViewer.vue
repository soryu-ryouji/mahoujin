<script setup lang="ts">
import { computed, watch } from 'vue'
import { CircleAlert, Download, LoaderCircle, X } from 'lucide-vue-next'
import { useArtifactPreview } from '../composables/useArtifactPreview'
import type { Artifact } from '../types'
import { formatBytes } from '../utils/format'

const props = defineProps<{ artifact: Artifact | null; title?: string; thumbnailUrl?: string }>()
const emit = defineEmits<{ close: [] }>()
const { objectUrl, loading, loadError, retry, downloading, downloadOriginal } = useArtifactPreview(() => props.artifact)
const isImage = computed(() => props.artifact?.mediaType.startsWith('image/'))
const isVideo = computed(() => props.artifact?.mediaType.startsWith('video/'))
// The triggering thumbnail owns its URL. Only the original belongs to this view.
const imageSrc = computed(() => isImage.value ? objectUrl.value || props.thumbnailUrl : undefined)

function close() {
  emit('close')
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') close()
}

watch(() => !!props.artifact, (open, _, cleanup) => {
  if (!open) return
  document.addEventListener('keydown', onKeydown)
  document.body.classList.add('modal-open')
  cleanup(() => {
    document.removeEventListener('keydown', onKeydown)
    document.body.classList.remove('modal-open')
  })
}, { immediate: true })
</script>

<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="artifact" class="media-viewer" role="dialog" aria-modal="true" :aria-label="title || artifact.name" @mousedown.self="close">
        <header class="media-viewer__header">
          <div class="media-viewer__meta">
            <strong>{{ title || artifact.name }}</strong>
            <span>{{ artifact.name }} · {{ artifact.mediaType }} · {{ formatBytes(artifact.size) }}</span>
          </div>
          <div class="media-viewer__actions">
            <button class="icon-button icon-button--small" type="button" title="下载产物" aria-label="下载产物" :disabled="!!downloading" @click="downloadOriginal">
              <LoaderCircle v-if="downloading" class="spin" :size="16" />
              <Download v-else :size="16" />
            </button>
            <button class="icon-button icon-button--small" type="button" title="关闭大图" aria-label="关闭大图" @click="close"><X :size="18" /></button>
          </div>
        </header>
        <div class="media-viewer__stage" :class="{ 'has-preview': !!imageSrc }" @mousedown.self="close">
          <img v-if="imageSrc" :key="artifact.id" :src="imageSrc" :alt="artifact.name" decoding="async" />
          <video v-else-if="objectUrl && isVideo" :src="objectUrl" controls autoplay playsinline />
          <div v-if="loading" class="media-viewer__status" role="status">
            <span class="spinner" /><span>{{ isImage ? '正在加载原图…' : '正在加载…' }}</span>
          </div>
          <div v-else-if="loadError" class="media-viewer__status media-viewer__status--error" role="alert">
            <CircleAlert :size="18" /><span>{{ loadError }}</span>
            <button class="text-button" type="button" @click="retry">重试</button>
          </div>
          <div v-else-if="!imageSrc && !isVideo" class="media-viewer__status">当前产物类型不支持预览。</div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
