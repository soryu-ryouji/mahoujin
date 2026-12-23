import type { Artifact } from '../types'
import { apiFetch, resolveArtifactUrl, sessionSignal } from './client'

type ImageSize = 128 | 480 | 'original'
type ImageLease = { promise: Promise<Blob>; release: () => void }

// Keep compressed bytes only. Components own their object URLs and revoke
// them independently, so evicting a cache entry never breaks an open viewer.
class BlobCache {
  private entries = new Map<string, { id: string; blob: Blob }>()
  private bytes = 0

  constructor(private maxEntries: number, private maxBytes: number) {}

  get(key: string) {
    const hit = this.entries.get(key)
    if (!hit) return
    this.entries.delete(key)
    this.entries.set(key, hit)
    return hit.blob
  }

  add(key: string, id: string, blob: Blob) {
    if (blob.size > this.maxBytes) return
    this.entries.set(key, { id, blob })
    this.bytes += blob.size
    for (const [oldest, value] of this.entries) {
      if (this.entries.size <= this.maxEntries && this.bytes <= this.maxBytes) break
      this.entries.delete(oldest)
      this.bytes -= value.blob.size
    }
  }

  remove(ids?: Set<string>) {
    for (const [key, entry] of this.entries) {
      if (ids && !ids.has(entry.id)) continue
      this.entries.delete(key)
      this.bytes -= entry.blob.size
    }
  }
}

const thumbnails = new BlobCache(96, 8 * 1024 * 1024)
const originals = new BlobCache(6, 32 * 1024 * 1024)
const maxThumbnails = 3
let boundSession: AbortSignal | undefined

interface PendingImage {
  id: string
  key: string
  url: string
  size: ImageSize
  refs: number
  controller?: AbortController
  promise: Promise<Blob>
  resolve: (blob: Blob) => void
  reject: (reason: unknown) => void
}

// Insertion order doubles as the thumbnail queue. User-initiated originals
// can start immediately, including while all background slots are occupied.
const pending = new Map<string, PendingImage>()
const activeThumbnails = new Set<PendingImage>()

function pump() {
  for (const item of pending.values()) {
    if (activeThumbnails.size >= maxThumbnails) break
    if (item.controller || !item.refs || item.size === 'original') continue
    activeThumbnails.add(item)
    void start(item)
  }
}

async function start(item: PendingImage) {
  const controller = new AbortController()
  item.controller = controller
  try {
    const path = resolveArtifactUrl(item.url)
    const original = item.size === 'original'
    const url = original ? path : `${path}${path.includes('?') ? '&' : '?'}size=${item.size}`
    const response = await apiFetch(url, {
      rawPath: true, signal: controller.signal, priority: original ? 'high' : 'low',
    })
    if (controller.signal.aborted) return
    const blob = await response.blob()
    if (controller.signal.aborted) return
    const cache = original ? originals : thumbnails
    cache.add(item.key, item.id, blob)
    item.resolve(blob)
  } catch (error) {
    item.reject(error)
  } finally {
    // A cancelled request may have already been replaced under the same key.
    if (pending.get(item.key) === item) {
      activeThumbnails.delete(item)
      pending.delete(item.key)
      pump()
    }
  }
}

function cancel(item: PendingImage) {
  activeThumbnails.delete(item)
  pending.delete(item.key)
  item.controller?.abort()
  item.reject(new DOMException('图片请求已取消', 'AbortError'))
}

function cancelPending(ids?: Set<string>) {
  for (const item of pending.values()) {
    if (!ids || ids.has(item.id)) cancel(item)
  }
  pump()
}

export function clearImageCache() {
  thumbnails.remove()
  originals.remove()
}

export function clearImages() {
  clearImageCache()
  cancelPending()
}

export function invalidateImages(ids: string[]) {
  const removed = new Set(ids)
  thumbnails.remove(removed)
  originals.remove(removed)
  cancelPending(removed)
}

export function acquireImage(artifact: Artifact, size: ImageSize): ImageLease {
  const session = sessionSignal()
  if (session !== boundSession) {
    boundSession = session
    session.addEventListener('abort', clearImages, { once: true })
  }
  const key = `${size}:${artifact.id}`
  const cached = (size === 'original' ? originals : thumbnails).get(key)
  if (cached) return { promise: Promise.resolve(cached), release() {} }

  let item = pending.get(key)
  if (!item) {
    let resolve!: PendingImage['resolve']
    let reject!: PendingImage['reject']
    const promise = new Promise<Blob>((yes, no) => { resolve = yes; reject = no })
    item = { id: artifact.id, url: artifact.url, key, size, refs: 0, promise, resolve, reject }
    pending.set(key, item)
  }
  item.refs++
  if (!item.controller) {
    if (size === 'original') void start(item)
    else pump()
  }

  let released = false
  return {
    promise: item.promise,
    release() {
      if (released) return
      released = true
      if (--item.refs || pending.get(key) !== item) return
      // A new component can take over during the same Vue render pass.
      queueMicrotask(() => {
        if (item.refs || pending.get(key) !== item) return
        cancel(item)
        pump()
      })
    },
  }
}
