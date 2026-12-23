import { ref, watch } from 'vue'
import { fetchArtifact } from '../api'
import { sessionSignal } from '../api/client'
import { acquireImage } from '../api/images'
import type { Artifact } from '../types'
import { errorMessage } from '../utils/format'
import { useArtifactDownload } from './useArtifactDownload'

export function useArtifactPreview(source: () => Artifact | null, enabled: () => boolean = () => true) {
  const session = sessionSignal()
  const objectUrl = ref('')
  const loading = ref(false)
  const loadError = ref('')
  const attempt = ref(0)
  const { downloading, download } = useArtifactDownload(source)
  let original: Blob | null = null

  watch([() => source()?.id, () => source()?.url, enabled, attempt], async ([,, show], _, cleanup) => {
    const artifact = source()
    objectUrl.value = loadError.value = ''
    loading.value = false
    original = null
    if (session.aborted || !artifact || !show) return
    let active = true
    let url = ''
    let image: HTMLImageElement | undefined
    let lease: ReturnType<typeof acquireImage> | undefined
    cleanup(() => {
      active = false
      lease?.release()
      image?.removeAttribute('src')
      if (url) URL.revokeObjectURL(url)
    })
    loading.value = true
    try {
      const isImage = artifact.mediaType.startsWith('image/')
      if (isImage) lease = acquireImage(artifact, 'original')
      const content = await (lease?.promise ?? fetchArtifact(artifact.url))
      if (!active || session.aborted) return
      original = content
      url = URL.createObjectURL(content)
      if (isImage) {
        // Keep the already visible thumbnail in place while decoding large
        // originals. Never publish a URL from a closed or replaced preview.
        image = new Image()
        image.src = url
        if (image.decode) await image.decode()
        image = undefined
      }
      if (active && !session.aborted) objectUrl.value = url
    } catch (error) {
      if (active && !session.aborted && !(error instanceof DOMException && error.name === 'AbortError')) {
        loadError.value = error instanceof DOMException && error.name === 'EncodingError'
          ? '无法解码原图，仍可下载文件。' : errorMessage(error)
      }
    } finally {
      if (active) {
        lease?.release()
        lease = undefined
        loading.value = false
      }
    }
  }, { immediate: true })

  function retry() { attempt.value++ }
  function downloadOriginal() {
    const artifact = source()
    if (artifact) void download(artifact, original)
  }
  return { objectUrl, loading, loadError, retry, downloading, downloadOriginal }
}
