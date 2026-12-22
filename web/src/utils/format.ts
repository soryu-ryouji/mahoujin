import type { Job, JobStatus, NodeHealth, PipelineKind, Provider } from '../types'

const dateFormatter = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
})

const fullDateFormatter = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})

const timeFormatter = new Intl.DateTimeFormat('zh-CN', { timeStyle: 'medium', hour12: false })

export function formatTime(value: string | Date): string {
  const date = typeof value === 'string' ? new Date(value) : value
  return Number.isNaN(date.getTime()) ? '—' : timeFormatter.format(date)
}

export function formatDate(value: string | null, full = false): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return (full ? fullDateFormatter : dateFormatter).format(date)
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes < 1024) return `${bytes} B`
  const units = ['KB', 'MB', 'GB']
  let value = bytes / 1024
  let unit = units[0]
  for (let index = 1; value >= 1024 && index < units.length; index += 1) {
    value /= 1024
    unit = units[index]
  }
  return `${value.toFixed(value >= 10 ? 1 : 2)} ${unit}`
}

export function formatDuration(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds) || seconds < 0) return '--:--'
  const total = Math.floor(seconds)
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  const rest = total % 60
  const pad = (value: number) => String(value).padStart(2, '0')
  return hours > 0 ? `${hours}:${pad(minutes)}:${pad(rest)}` : `${minutes}:${pad(rest)}`
}

export function shortId(value: string | null, length = 8): string {
  if (!value) return '—'
  return value.length > length ? value.slice(0, length) : value
}

export const jobStatusLabels: Record<JobStatus, string> = {
  queued: '排队中',
  running: '运行中',
  succeeded: '已完成',
  failed: '失败',
  cancelled: '已取消',
}

export const nodeHealthLabels: Record<NodeHealth, string> = {
  unknown: '未检查',
  online: '在线',
  offline: '离线',
}

export const providerLabels: Record<Provider, string> = {
  comfyui: 'ComfyUI',
  'http-job': 'HTTP Job',
}

export const kindLabels: Record<PipelineKind, string> = {
  image: '图像生成',
  audio: '音频生成',
  video: '视频生成',
  '3d': '3D 生成',
}

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : '操作失败，请稍后重试。'
}

// 任务没有独立的 name 字段；input.title 是显式展示名，图片任务还可以用 prompt 兜底。
const IMAGE_PROMPT_TITLE_LENGTH = 48

function promptTitle(value: unknown): string {
  if (typeof value !== 'string') return ''
  const text = value.replace(/\s+/g, ' ').trim()
  const characters = Array.from(text)
  if (!characters.length) return ''
  return characters.length > IMAGE_PROMPT_TITLE_LENGTH
    ? `${characters.slice(0, IMAGE_PROMPT_TITLE_LENGTH).join('')}…`
    : text
}

export function jobTitle(job: Pick<Job, 'input' | 'pipeline' | 'kind'>): string {
  const title = job.input?.title
  if (typeof title === 'string' && title.trim()) return title.trim()
  if (job.kind === 'image') {
    const prompt = promptTitle(job.input?.prompt)
    if (prompt) return prompt
  }
  return job.pipeline
}

export function saveBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}
