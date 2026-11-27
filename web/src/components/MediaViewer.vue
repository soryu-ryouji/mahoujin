<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { CircleAlert, Download, LoaderCircle, X } from 'lucide-vue-next'
import { fetchArtifact } from '../api'
import type { Artifact } from '../types'
import { errorMessage, formatBytes, saveBlob } from '../utils/format'
import { useToasts } from '../utils/toast'

const props = defineProps<{ artifact: Artifact | null; title?: string }>()
const emit = defineEmits<{ close: [] }>()
const toasts = useToasts()

const blob = ref<Blob | null>(null)
const objectUrl = ref('')
const loading = ref(false)
const loadError = ref('')
const downloading = ref(false)
let request = 0

const isImage = computed(() => props.artifact?.mediaType.startsWith('image/') ?? false)
const isVideo = computed(() => props.artifact?.mediaType.startsWith('video/') ?? false)
const open = computed(() => Boolean(props.artifact))

function release() {
  if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
  objectUrl.value = ''
  blob.value = null
}

async function load() {
  const artifact = props.artifact
  if (!artifact) {
    release()
    return
  }
  const current = ++request
  loading.value = true
  loadError.value = ''
  try {
    const content = await fetchArtifact(artifact.url)
    if (current !== request) return
    release()
    blob.value = content
    objectUrl.value = URL.createObjectURL(content)
  } catch (error) {
    if (current === request) loadError.value = errorMessage(error)
  } finally {
    if (current === request) loading.value = false
  }
}

watch(() => props.artifact?.id, load, { immediate: true })

function close() {
  emit('close')
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') close()
}

watch(
  open,
  (value) => {
    if (value) {
      document.addEventListener('keydown', onKeydown)
      document.body.classList.add('modal-open')
    } else {
      document.removeEventListener('keydown', onKeydown)
      document.body.classList.remove('modal-open')
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  request += 1
  document.removeEventListener('keydown', onKeydown)
  document.body.classList.remove('modal-open')
  release()
})

async function download() {
  if (!props.artifact) return
  downloading.value = true
  try {
    const content = blob.value ?? (await fetchArtifact(props.artifact.url))
    blob.value = content
    saveBlob(content, props.artifact.name || `artifact-${props.artifact.id}`)
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
  } finally {
    downloading.value = false
  }
}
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
            <button class="icon-button icon-button--small" type="button" title="下载产物" aria-label="下载产物" :disabled="downloading" @click="download">
              <LoaderCircle v-if="downloading" class="spin" :size="16" />
              <Download v-else :size="16" />
            </button>
            <button class="icon-button icon-button--small" type="button" title="关闭大图" aria-label="关闭大图" @click="close"><X :size="18" /></button>
          </div>
        </header>
        <div class="media-viewer__stage" @mousedown.self="close">
          <div v-if="loading" class="media-viewer__status"><span class="spinner" /><span>正在通过鉴权请求加载…</span></div>
          <div v-else-if="loadError" class="media-viewer__status media-viewer__status--error">
            <CircleAlert :size="18" /><span>{{ loadError }}</span>
            <button class="text-button" type="button" @click="load">重试</button>
          </div>
          <img v-else-if="objectUrl && isImage" :src="objectUrl" :alt="artifact.name" />
          <video v-else-if="objectUrl && isVideo" :src="objectUrl" controls autoplay playsinline />
          <div v-else class="media-viewer__status">当前产物类型不支持预览。</div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
