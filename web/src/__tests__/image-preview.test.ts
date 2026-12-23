import { createApp, h, nextTick, ref, type VNode } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { resetSessionSignal, storeToken } from '../api/client'
import ArtifactItem from '../components/ArtifactItem.vue'
import JobGridCard from '../components/JobGridCard.vue'
import JobThumb from '../components/JobThumb.vue'
import MediaViewer from '../components/MediaViewer.vue'
import type { Artifact, Job } from '../types'
import * as format from '../utils/format'

function image(id: string): Artifact {
  return { id, jobId: 'job', name: id + '.png', mediaType: 'image/png', createdAt: '', size: 4, url: `/api/v1/artifacts/${id}/content` }
}

const job: Job = {
  id: 'job', pipeline: 'image', pipelineRevision: 'rev', idempotencyKey: 'key', provider: 'comfyui',
  kind: 'image', input: {}, status: 'succeeded', attempt: 1, maxAttempts: 1,
  nodeId: null, hostId: null, remoteJobId: null, error: null, createdAt: '', updatedAt: '',
  startedAt: null, finishedAt: null, artifacts: [image('a')],
}

function deferred<T>() {
  let resolve!: (result: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

const fetchMock = vi.fn<typeof fetch>()
const decode = vi.fn<() => Promise<void>>()
const revoke = vi.fn()
let number = 0
let destroy: (() => void) | undefined
let notify: (entries: { target: Element; isIntersecting: boolean }[]) => void
const observed = new Set<Element>()

function mount(render: () => VNode) {
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp({ render })
  app.mount(root)
  destroy = () => { app.unmount(); root.remove() }
  return root
}

const viewer = () => document.querySelector<HTMLImageElement>('.media-viewer img')
const show = (target: Element, isIntersecting: boolean) => notify([{ target, isIntersecting }])
const original = () => new Response('original', { headers: { 'Content-Type': 'image/png' } })

beforeEach(() => {
  storeToken('session')
  number = 0
  revoke.mockReset()
  fetchMock.mockReset()
  decode.mockReset().mockResolvedValue(undefined)
  vi.stubGlobal('fetch', fetchMock)
  vi.stubGlobal('Image', class { src = ''; decode = decode; removeAttribute() {} })
  vi.stubGlobal('URL', class extends URL {
    static createObjectURL() { return 'blob:' + ++number }
    static revokeObjectURL = revoke
  })
  vi.stubGlobal('IntersectionObserver', class {
    constructor(callback: typeof notify) { notify = callback }
    observe(el: Element) { observed.add(el) }
    unobserve(el: Element) { observed.delete(el) }
    disconnect() { observed.clear() }
  })
  vi.spyOn(format, 'saveBlob').mockImplementation(() => {})
})

afterEach(() => {
  destroy?.()
  destroy = undefined
  storeToken('')
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('loads only nearby rows and cards at their respective sizes, passes thumbnails to the viewer and releases offscreen URLs', async () => {
  const current = ref(job)
  const preview = vi.fn()
  const el = mount(() => h('div', [
    h(JobThumb, { job: current.value, onPreview: preview }),
    h(JobGridCard, { job: current.value, onPreview: preview }),
  ]))
  await nextTick()
  const row = el.querySelector<HTMLElement>('.job-thumb')!
  const grid = el.querySelector<HTMLElement>('.job-card__media')!
  expect(observed.size).toBe(2)
  expect(fetchMock).not.toHaveBeenCalled()
  for (const [target, size] of [[row, 128], [grid, 480]] as const) {
    fetchMock.mockResolvedValueOnce(new Response('thumbnail'))
    show(target, true)
    await vi.waitFor(() => expect(target.querySelector('img')).not.toBeNull())
    expect(fetchMock.mock.lastCall?.[0]).toBe(job.artifacts[0].url + '?size=' + size)
    const url = target.querySelector('img')!.src
    target.click()
    expect(preview).toHaveBeenLastCalledWith(current.value, url)
    current.value = { ...job, artifacts: [image('a')] }
    await nextTick()
    expect(target.querySelector('img')?.src).toBe(url)
    show(target, false)
    await nextTick()
    expect(target.querySelector('img')).toBeNull()
    expect(revoke).toHaveBeenCalledWith(url)
  }
  expect(fetchMock).toHaveBeenCalledTimes(2)
  show(grid, true)
  await vi.waitFor(() => expect(grid.querySelector('img')).not.toBeNull())
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

it('aborts when leaving the viewport and never fetches originals automatically for unsupported thumbnails', async () => {
  const response = deferred<Response>()
  fetchMock.mockReturnValueOnce(response.promise)
  const preview = vi.fn()
  const el = mount(() => h(JobGridCard, { job, onPreview: preview }))
  await nextTick()
  const card = el.querySelector<HTMLElement>('.job-card__media')!
  show(card, true)
  await nextTick()
  const signal = fetchMock.mock.lastCall![1]!.signal!
  show(card, false)
  await vi.waitFor(() => expect(signal.aborted).toBe(true))
  fetchMock.mockResolvedValueOnce(new Response('', { status: 415 }))
  show(card, true)
  response.resolve(original())
  await vi.waitFor(() => expect(card.textContent).toContain('点击查看原图'))
  expect(card.querySelector('img')).toBeNull()
  card.click()
  expect(preview).toHaveBeenCalledWith(job, undefined)
  expect(fetchMock).toHaveBeenCalledTimes(2)
  expect(fetchMock.mock.calls.every(([url]) => String(url).endsWith('?size=480'))).toBe(true)
})

it('keeps the thumbnail until decode, while preview, detail and download share one original', async () => {
  const response = deferred<Response>()
  const decoded = deferred<void>()
  fetchMock.mockReturnValueOnce(response.promise)
  decode.mockReturnValueOnce(decoded.promise)
  const artifact = image('a')
  const el = mount(() => h('div', [
    h(MediaViewer, { artifact, thumbnailUrl: 'blob:thumbnail' }),
    h(ArtifactItem, { artifact }),
  ]))
  expect(viewer()?.src).toBe('blob:thumbnail')
  document.querySelector<HTMLButtonElement>('.media-viewer [aria-label="下载产物"]')!.click()
  el.querySelector<HTMLButtonElement>('[aria-label="查看产物"]')!.click()
  await nextTick()
  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(fetchMock.mock.lastCall?.[0]).toBe(artifact.url)
  response.resolve(original())
  await vi.waitFor(() => expect(decode).toHaveBeenCalledTimes(2))
  expect(viewer()?.src).toBe('blob:thumbnail')
  expect(format.saveBlob).toHaveBeenCalledTimes(1)
  const [blob, filename] = vi.mocked(format.saveBlob).mock.lastCall!
  expect(await blob.text()).toBe('original')
  expect(filename).toBe(artifact.name)
  decoded.resolve()
  await vi.waitFor(() => expect(viewer()?.src).toBe('blob:1'))
  const detail = el.querySelector('img')!.src
  el.querySelector<HTMLButtonElement>('[aria-label="收起预览"]')!.click()
  await nextTick()
  expect(revoke).toHaveBeenCalledWith(detail)
  expect(revoke).not.toHaveBeenCalledWith('blob:thumbnail')
  expect(viewer()?.src).toBe('blob:1')
  el.querySelector<HTMLButtonElement>('[aria-label="查看产物"]')!.click()
  await vi.waitFor(() => expect(el.querySelector('img')).not.toBeNull())
  expect(fetchMock).toHaveBeenCalledTimes(1)
})

it('ignores stale decodes and cancels a pending preview when the artifact changes', async () => {
  const first = deferred<void>()
  const second = deferred<Response>()
  decode.mockReturnValueOnce(first.promise)
  fetchMock.mockResolvedValueOnce(original()).mockReturnValueOnce(second.promise).mockResolvedValueOnce(original())
  const artifact = ref(image('a'))
  mount(() => h(MediaViewer, { artifact: artifact.value, thumbnailUrl: 'blob:thumb-' + artifact.value.id }))
  await vi.waitFor(() => expect(decode).toHaveBeenCalledOnce())
  artifact.value = image('b')
  await nextTick()
  expect(revoke).toHaveBeenCalledWith('blob:1')
  expect(viewer()?.src).toBe('blob:thumb-b')
  const signal = fetchMock.mock.lastCall![1]!.signal!
  artifact.value = image('c')
  await vi.waitFor(() => expect(signal.aborted).toBe(true))
  second.resolve(original())
  first.resolve()
  await vi.waitFor(() => expect(viewer()?.src).toBe('blob:2'))
  expect(format.saveBlob).not.toHaveBeenCalled()
  expect(viewer()?.alt).toBe('c.png')
})

it.each(['same', 'switch', 'role'])('handles explicit downloads after closing the preview (session=%s)', async (mode) => {
  const response = deferred<Response>()
  fetchMock.mockReturnValueOnce(response.promise)
  mount(() => h(MediaViewer, { artifact: image('a'), thumbnailUrl: 'blob:thumbnail' }))
  document.querySelector<HTMLButtonElement>('.media-viewer [aria-label="下载产物"]')!.click()
  const signal = fetchMock.mock.lastCall![1]!.signal!
  destroy!()
  destroy = undefined
  await nextTick()
  expect(fetchMock).toHaveBeenCalledOnce()
  expect(signal.aborted).toBe(false)
  if (mode === 'switch') storeToken('another-session')
  if (mode === 'role') resetSessionSignal()
  response.resolve(original())
  if (mode !== 'same') {
    expect(signal.aborted).toBe(true)
    await nextTick()
    expect(format.saveBlob).not.toHaveBeenCalled()
  } else {
    await vi.waitFor(() => expect(format.saveBlob).toHaveBeenCalledOnce())
    expect(vi.mocked(format.saveBlob).mock.lastCall![1]).toBe('a.png')
  }
})

it.each(['audio', 'video'])('reuses a previously opened %s preview without any image requests', async (type) => {
  fetchMock.mockResolvedValueOnce(new Response('media'))
  const artifact = { ...image('media'), mediaType: type + '/mp4' }
  const el = mount(() => h(ArtifactItem, { artifact }))
  const toggle = () => el.querySelector<HTMLButtonElement>('.artifact-item__actions button')!.click()
  expect(fetchMock).not.toHaveBeenCalled()
  toggle()
  await vi.waitFor(() => expect(el.querySelector<HTMLMediaElement>(type)?.src).toBe('blob:1'))
  toggle()
  await nextTick()
  expect(el.querySelector(type)).toBeNull()
  toggle()
  await nextTick()
  expect(el.querySelector<HTMLMediaElement>(type)?.src).toBe('blob:1')
  expect(fetchMock).toHaveBeenCalledTimes(1)
  expect(fetchMock.mock.lastCall?.[0]).toBe(artifact.url)
  expect(decode).not.toHaveBeenCalled()
})

it('keeps the preview and offers retry on decode failure, without leaking object URLs', async () => {
  fetchMock.mockResolvedValueOnce(original())
  decode.mockRejectedValueOnce(new Error('bad image'))
  mount(() => h(MediaViewer, { artifact: image('a'), thumbnailUrl: 'blob:thumbnail' }))
  await vi.waitFor(() => expect(document.querySelector('[role="alert"]')?.textContent).toContain('bad image'))
  expect(viewer()?.src).toBe('blob:thumbnail')
  document.querySelector<HTMLButtonElement>('[role="alert"] button')!.click()
  await vi.waitFor(() => expect(viewer()?.src).toBe('blob:2'))
  expect(revoke).toHaveBeenCalledWith('blob:1')
  destroy!()
  destroy = undefined
  expect(revoke).toHaveBeenCalledWith('blob:2')
  expect(revoke).not.toHaveBeenCalledWith('blob:thumbnail')
})
