import { computed, reactive } from 'vue'
import { fetchArtifact } from '../api'
import { sessionSignal } from '../api/client'
import { acquireImage } from '../api/images'
import type { Artifact } from '../types'
import { errorMessage, saveBlob } from '../utils/format'
import { useToasts } from '../utils/toast'

// An explicit download survives closing its preview. It holds its own lease
// on the original and must not pick up another file name or another session.
export function useArtifactDownload(source?: () => Artifact | null) {
  const toasts = useToasts()
  const session = sessionSignal()
  const pending = reactive(new Set<string>())
  const downloading = computed(() => {
    const id = source?.()?.id
    if (id) return pending.has(id) ? id : ''
    return pending.values().next().value ?? ''
  })

  async function download(artifact: Artifact, original?: Blob | null) {
    if (session.aborted || downloading.value) return
    const { id, url } = artifact
    const name = artifact.name || `artifact-${id}`
    pending.add(id)
    let lease: ReturnType<typeof acquireImage> | undefined
    try {
      if (!original && artifact.mediaType.startsWith('image/')) lease = acquireImage(artifact, 'original')
      const blob = original ?? await (lease?.promise ?? fetchArtifact(url))
      if (session.aborted) return
      saveBlob(blob, name)
      toasts.push(`已开始下载 ${name}`, 'success')
    } catch (error) {
      if (!session.aborted && !(error instanceof DOMException && error.name === 'AbortError')) {
        toasts.push(errorMessage(error), 'error')
      }
    } finally {
      lease?.release()
      pending.delete(id)
    }
  }

  return { downloading, download }
}
