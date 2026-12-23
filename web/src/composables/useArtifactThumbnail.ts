import { ref, watch, type Ref } from 'vue'
import { sessionSignal } from '../api/client'
import { acquireImage } from '../api/images'
import type { Artifact } from '../types'

// One observer for the entire list. Keep a short runway for scrolling in both
// directions, then release the object URL and let the bounded Blob cache take over.
const targets = new Map<Element, Ref<boolean>>()
let observer: IntersectionObserver | undefined

export function useArtifactThumbnail(source: () => Artifact | undefined, target: Ref<HTMLElement | null>, size: 128 | 480) {
  const session = sessionSignal()
  const objectUrl = ref('')
  const loading = ref(false)
  const failed = ref(false)
  const near = ref(false)

  watch([target, () => !!source()], ([element, hasImage], _, cleanup) => {
    near.value = false
    if (!element || !hasImage) return
    if (typeof IntersectionObserver === 'undefined') {
      near.value = true
      return
    }
    observer ??= new IntersectionObserver(entries => {
      for (const entry of entries) {
        const visible = targets.get(entry.target)
        if (visible) visible.value = entry.isIntersecting
      }
    }, { rootMargin: '250px' })
    targets.set(element, near)
    observer.observe(element)
    cleanup(() => {
      targets.delete(element)
      observer?.unobserve(element)
      if (!targets.size) {
        observer?.disconnect()
        observer = undefined
      }
    })
  }, { immediate: true })

  // Polling replaces job objects frequently. Only identity changes or a viewport
  // boundary crossing should interrupt a request or replace a displayed image.
  watch([near, () => source()?.id, () => source()?.url], async ([visible], _, cleanup) => {
    const artifact = source()
    failed.value = loading.value = false
    objectUrl.value = ''
    if (session.aborted || !visible || !artifact) return
    let active = true
    let lease: ReturnType<typeof acquireImage> | undefined
    cleanup(() => {
      active = false
      lease?.release()
      if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
    })
    loading.value = true
    try {
      lease = acquireImage(artifact, size)
      const blob = await lease.promise
      if (active && !session.aborted) objectUrl.value = URL.createObjectURL(blob)
    } catch (error) {
      if (active && !(error instanceof DOMException && error.name === 'AbortError')) failed.value = true
    } finally {
      if (active) {
        lease?.release()
        lease = undefined
        loading.value = false
      }
    }
  }, { immediate: true })

  return { objectUrl, loading, failed }
}
