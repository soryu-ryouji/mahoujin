import { ref } from 'vue'
import { fetchArtifact } from '../api'
import type { Artifact } from '../types'
import { errorMessage, saveBlob } from '../utils/format'
import { useToasts } from '../utils/toast'

// 产物需要 Bearer 鉴权，不能直接用 <a download>；拉取 Blob 后交给浏览器保存。
export function useArtifactDownload() {
  const toasts = useToasts()
  const downloading = ref('')

  async function download(artifact: Artifact) {
    if (downloading.value) return
    downloading.value = artifact.id
    try {
      const blob = await fetchArtifact(artifact.url)
      const name = artifact.name || `artifact-${artifact.id}`
      saveBlob(blob, name)
      toasts.push(`已开始下载 ${name}`, 'success')
    } catch (error) {
      toasts.push(errorMessage(error), 'error')
    } finally {
      if (downloading.value === artifact.id) downloading.value = ''
    }
  }

  return { downloading, download }
}
