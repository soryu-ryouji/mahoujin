import { onBeforeUnmount, ref, watch, type Ref } from 'vue'
import { fetchArtifact } from '../api'
import type { Artifact } from '../types'

// 产物需要 Bearer 鉴权，无法直接作为 <img src>；这里拉取 Blob 并转为对象 URL。
// 同时按视口懒加载缩略图，避免任务列表一次请求上百张图。
export function useArtifactThumbnail(source: () => Artifact | undefined, target: Ref<HTMLElement | null>) {
  const objectUrl = ref('')
  const loading = ref(false)
  const failed = ref(false)
  let observer: IntersectionObserver | undefined
  let loadedArtifactId = ''
  let disposed = false

  async function load() {
    const artifact = source()
    if (!artifact || loadedArtifactId === artifact.id) return
    loading.value = true
    failed.value = false
    try {
      const blob = await fetchArtifact(artifact.url)
      if (disposed || source()?.id !== artifact.id) return
      if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
      objectUrl.value = URL.createObjectURL(blob)
      loadedArtifactId = artifact.id
    } catch {
      if (!disposed) failed.value = true
    } finally {
      if (!disposed) loading.value = false
    }
  }

  function observe() {
    if (disposed || !source()) return
    if (typeof IntersectionObserver === 'undefined') {
      void load()
      return
    }
    observer?.disconnect()
    observer = new IntersectionObserver((entries) => {
      if (!entries.some((entry) => entry.isIntersecting)) return
      observer?.disconnect()
      observer = undefined
      void load()
    }, { rootMargin: '250px' })
    if (target.value) observer.observe(target.value)
  }

  watch(
    () => source()?.id,
    () => {
      if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
      objectUrl.value = ''
      loadedArtifactId = ''
      failed.value = false
      loading.value = false
      observe()
    },
    { flush: 'post' },
  )

  onBeforeUnmount(() => {
    disposed = true
    observer?.disconnect()
    if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
  })

  return { objectUrl, loading, failed, observe }
}
