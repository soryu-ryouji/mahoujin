import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { request, storeToken } from '../api/client'
import { acquireImage, clearImageCache, clearImages, invalidateImages } from '../api/images'
import { useAuthStore } from '../stores/auth'
import type { Artifact } from '../types'

function image(id: string): Artifact {
  return { id, jobId: 'job', name: id + '.png', mediaType: 'image/png', size: 42,
    url: `/api/v1/artifacts/${id}/content`, createdAt: '' }
}

const fetchMock = vi.fn<typeof fetch>()

// Let cancelled requests complete late to check that they cannot repopulate
// the cache or replace a new request for the same artifact.
function controlFetch() {
  const requests: { url: string; signal: AbortSignal; finish: (body: string) => void }[] = []
  fetchMock.mockImplementation((url, options) => new Promise(resolve => {
    requests.push({ url: String(url), signal: options!.signal!, finish: body => resolve(new Response(body)) })
  }))
  return requests
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.stubGlobal('fetch', fetchMock.mockReset())
  storeToken('first')
})

afterEach(() => {
  storeToken('')
  vi.restoreAllMocks()
})

it('shares an authenticated request between viewers and separates thumbnail variants', async () => {
  const requests = controlFetch()
  const asset = image('a')
  const first = acquireImage(asset, 'original')
  const second = acquireImage({ ...asset }, 'original')
  const list = acquireImage(asset, 128)
  const grid = acquireImage(asset, 480)
  expect(requests.map(r => r.url)).toEqual([asset.url, asset.url + '?size=128', asset.url + '?size=480'])
  expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Authorization')).toBe('Bearer first')
  first.release()
  first.release()
  await Promise.resolve()
  expect(requests[0].signal.aborted).toBe(false)
  requests.forEach(r => r.finish(r.url))
  await Promise.all([list.promise, grid.promise])
  expect(await second.promise).toBe(await first.promise)
  second.release()
  expect(await acquireImage(asset, 'original').promise).toBe(await first.promise)
  expect(await acquireImage(asset, 480).promise).toBe(await grid.promise)
  expect(fetchMock).toHaveBeenCalledTimes(3)
})

it('limits background transfers, skips abandoned queue entries and gives originals immediate priority', async () => {
  const requests = controlFetch()
  const thumbs = ['a', 'b', 'c', 'd', 'e'].map(id => acquireImage(image(id), 480))
  expect(requests).toHaveLength(3)
  const view = acquireImage(image('e'), 'original')
  expect(requests[3].url).toBe(image('e').url)
  const cancelled = expect(thumbs[3].promise).rejects.toMatchObject({ name: 'AbortError' })
  thumbs[3].release()
  await cancelled
  requests[0].finish('a')
  await thumbs[0].promise
  expect(requests[4].url).toBe(image('e').url + '?size=480')
  requests.slice(1).forEach(r => r.finish(r.url))
  await Promise.all([view.promise, thumbs[1].promise, thumbs[2].promise, thumbs[4].promise])
  expect(requests).toHaveLength(5)
})

it('allows a same-turn takeover and cancels immediately after the last subscriber leaves', async () => {
  const requests = controlFetch()
  const first = acquireImage(image('a'), 128)
  first.release()
  const next = acquireImage(image('a'), 128)
  await Promise.resolve()
  expect(requests).toHaveLength(1)
  expect(requests[0].signal.aborted).toBe(false)
  const cancelled = expect(next.promise).rejects.toMatchObject({ name: 'AbortError' })
  next.release()
  await cancelled
  expect(requests[0].signal.aborted).toBe(true)
  const replacement = acquireImage(image('a'), 128)
  requests[0].finish('late')
  requests[1].finish('fresh')
  expect(await (await replacement.promise).text()).toBe('fresh')
  expect(await acquireImage(image('a'), 128).promise).toBe(await replacement.promise)
})

it('invalidates all sizes of deleted artifacts while global prune keeps visible requests alive', async () => {
  const requests = controlFetch()
  const old = acquireImage(image('a'), 480)
  const original = acquireImage(image('a'), 'original')
  const visible = acquireImage(image('b'), 128)
  requests[0].finish('old')
  await old.promise
  const cancelled = expect(original.promise).rejects.toMatchObject({ name: 'AbortError' })
  invalidateImages(['a'])
  await cancelled
  expect(requests[1].signal.aborted).toBe(true)
  const fresh = acquireImage(image('a'), 480)
  requests[3].finish('fresh')
  await fresh.promise
  clearImageCache()
  expect(requests[2].signal.aborted).toBe(false)
  requests[2].finish('visible')
  await visible.promise
  const reload = acquireImage(image('a'), 480)
  requests[4].finish('reloaded')
  await reload.promise
  expect(await acquireImage(image('b'), 128).promise).toBe(await visible.promise)
})

it('discards pending and completed results on token changes and unauthorized responses', async () => {
  const requests = controlFetch()
  const old = acquireImage(image('a'), 128)
  requests[0].finish('first')
  await old.promise
  const pending = acquireImage(image('b'), 'original')
  const cancelled = expect(pending.promise).rejects.toMatchObject({ name: 'AbortError' })
  storeToken('second')
  await cancelled
  expect(requests[1].signal.aborted).toBe(true)
  const fresh = acquireImage(image('a'), 128)
  requests[2].finish('second')
  expect(await (await fresh.promise).text()).toBe('second')
  fetchMock.mockResolvedValueOnce(Response.json({}, { status: 401 }))
  await expect(request('/me')).rejects.toMatchObject({ status: 401 })
  const after = acquireImage(image('a'), 128)
  requests[3].finish('new')
  expect(await (await after.promise).text()).toBe('new')
})

it('drops cached images on a role change without a token change', async () => {
  const auth = useAuthStore()
  const profile = { id: 'alice', role: 'admin', enabled: true }
  fetchMock.mockResolvedValueOnce(Response.json(profile))
  await auth.refresh()
  fetchMock.mockResolvedValueOnce(new Response('admin'))
  await acquireImage(image('a'), 'original').promise
  fetchMock.mockResolvedValueOnce(Response.json({ ...profile, role: 'user' }))
  await auth.refresh()
  fetchMock.mockResolvedValueOnce(new Response('user'))
  const after = await acquireImage(image('a'), 'original').promise
  expect(await after.text()).toBe('user')
})

it('evicts the least recently used original by count and enforces independent byte budgets', async () => {
  let bytes = 1
  fetchMock.mockImplementation(async () => {
    const response = new Response()
    const blob = new Blob(['test'])
    Object.defineProperty(blob, 'size', { value: bytes })
    vi.spyOn(response, 'blob').mockResolvedValue(blob)
    return response
  })
  const read = (id: string, size: 480 | 'original' = 'original') => acquireImage(image(id), size).promise
  const first = await read('1')
  const second = await read('2')
  for (const id of ['3', '4', '5', '6']) await read(id)
  expect(await read('1')).toBe(first)
  await read('7')
  expect(await read('1')).toBe(first)
  expect(await read('2')).not.toBe(second)

  clearImages()
  bytes = 20 * 1024 * 1024
  const large = await read('large')
  await read('another')
  expect(await read('large')).not.toBe(large)
  const tooBig = await read('large', 480)
  expect(await read('large', 480)).not.toBe(tooBig)
})

it('does not cache API errors or send credentials to external image origins', async () => {
  fetchMock.mockResolvedValueOnce(Response.json({}, { status: 404 }))
  await expect(acquireImage(image('a'), 480).promise).rejects.toMatchObject({ status: 404 })
  fetchMock.mockResolvedValueOnce(new Response('retry'))
  await acquireImage(image('a'), 480).promise
  const external = { ...image('bad'), url: '//example.com/content' }
  await expect(acquireImage(external, 480).promise).rejects.toMatchObject({ code: 'INVALID_ARTIFACT_URL' })
  expect(fetchMock).toHaveBeenCalledTimes(2)
})
