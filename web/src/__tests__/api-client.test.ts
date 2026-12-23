import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchArtifact, request, storeToken, TOKEN_STORAGE_KEY } from '../api/client'
import { clientsApi, hostsApi, jobsApi } from '../api'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('API client', () => {
  const fetchMock = vi.fn()

  beforeEach(() => {
    localStorage.clear()
    vi.stubGlobal('fetch', fetchMock)
    fetchMock.mockReset()
  })

  it('sends Bearer token and returns parsed JSON', async () => {
    storeToken('secret-token')
    fetchMock.mockResolvedValue(jsonResponse({ items: [] }))

    await expect(request('/nodes')).resolves.toEqual({ items: [] })

    expect(fetchMock).toHaveBeenCalledWith('/api/v1/nodes', expect.objectContaining({
      headers: expect.any(Headers),
    }))
    const headers = fetchMock.mock.calls[0][1]?.headers as Headers
    expect(headers.get('Authorization')).toBe('Bearer secret-token')
  })

  it('preserves structured API error code, message and status', async () => {
    fetchMock.mockResolvedValue(jsonResponse({
      error: { code: 'VALIDATION_ERROR', message: '管线配置无效' },
    }, 422))

    const promise = request('/pipelines', { method: 'POST' })
    await expect(promise).rejects.toMatchObject({
      name: 'ApiError',
      code: 'VALIDATION_ERROR',
      message: '管线配置无效',
      status: 422,
    })
  })

  it('falls back to HTTP information for non-JSON errors', async () => {
    fetchMock.mockResolvedValue(new Response('bad gateway', { status: 502, statusText: 'Bad Gateway' }))

    await expect(request('/summary')).rejects.toMatchObject({
      code: 'HTTP_502',
      message: 'Bad Gateway',
      status: 502,
    })
  })

  it('normalizes network failures to a readable ApiError', async () => {
    fetchMock.mockRejectedValue(new TypeError('fetch failed'))

    await expect(request('/jobs')).rejects.toEqual(expect.objectContaining({
      code: 'NETWORK_ERROR',
      status: 0,
    }))
  })

  it('does not send Authorization to the public health endpoint', async () => {
    storeToken('secret-token')
    fetchMock.mockResolvedValue(jsonResponse({ status: 'ok' }))

    await request('/health', { auth: false })

    const headers = fetchMock.mock.calls[0][1]?.headers as Headers
    expect(headers.has('Authorization')).toBe(false)
  })

  it('clears credentials and emits an event after an authenticated 401', async () => {
    storeToken('expired-token')
    fetchMock.mockResolvedValue(jsonResponse({ error: { code: 'UNAUTHORIZED', message: 'token 已过期' } }, 401))
    const listener = vi.fn()
    window.addEventListener('mahoujin:unauthorized', listener, { once: true })

    await expect(request('/summary')).rejects.toMatchObject({ code: 'UNAUTHORIZED' })

    expect(localStorage.getItem(TOKEN_STORAGE_KEY)).toBeNull()
    expect(listener).toHaveBeenCalledOnce()
  })

  it('unblocks a host with an authenticated POST and parses updated nodes', async () => {
    storeToken('admin-token')
    fetchMock.mockResolvedValue(jsonResponse({ items: [] }))

    await expect(hostsApi.unblock('gpu host/01')).resolves.toEqual([])

    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/hosts/gpu%20host%2F01/unblock')
    expect(fetchMock.mock.calls[0][1]?.method).toBe('POST')
    const headers = fetchMock.mock.calls[0][1]?.headers as Headers
    expect(headers.get('Authorization')).toBe('Bearer admin-token')
  })

  it('loads relative artifact paths with authentication', async () => {
    storeToken('artifact-token')
    fetchMock.mockResolvedValue(new Response(new Blob(['image']), { status: 200 }))

    const blob = await fetchArtifact('/api/v1/artifacts/a-1/content')

    expect(blob.size).toBeGreaterThan(0)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/artifacts/a-1/content')
    const headers = fetchMock.mock.calls[0][1]?.headers as Headers
    expect(headers.get('Authorization')).toBe('Bearer artifact-token')
  })

  it('rejects cross-origin artifact URLs before attaching a credential', async () => {
    storeToken('artifact-token')
    await expect(fetchArtifact('//example.com/content')).rejects.toMatchObject({ code: 'INVALID_ARTIFACT_URL' })
    await expect(fetchArtifact('https://example.com/content')).rejects.toMatchObject({ code: 'INVALID_ARTIFACT_URL' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('does not clear a new login if an old request returns 401 late', async () => {
    storeToken('first')
    fetchMock.mockResolvedValue(jsonResponse({}, 401))
    const pending = request('/jobs')
    storeToken('second')
    await expect(pending).rejects.toMatchObject({ status: 401 })
    expect(localStorage.getItem(TOKEN_STORAGE_KEY)).toBe('second')
  })

  it('requests only the current owner before applying job limits', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ items: [] }))
    await jobsApi.list('running', 100, true)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/jobs?limit=100&status=running&mine=true')
  })

  it('keeps job and artifact batch deletions on distinct authenticated routes', async () => {
    storeToken('admin-token')
    fetchMock.mockImplementation(async () => jsonResponse({ jobs: 0, artifacts: 2, inputFiles: 0, reclaimedBytes: 80 }))
    await jobsApi.removeArtifacts(['a', 'b'])
    await jobsApi.removeMany(['one', 'two'])
    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/v1/artifacts/batch-delete', expect.objectContaining({ method: 'POST', body: '{"ids":["a","b"]}' }))
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/v1/jobs/batch-delete', expect.objectContaining({ method: 'POST', body: '{"ids":["one","two"]}' }))
    expect(fetchMock.mock.calls[0][1].headers.get('Authorization')).toBe('Bearer admin-token')
  })

  it('encodes cleanup endpoint identities and prune options', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }))
    await clientsApi.remove('client/a')
    await jobsApi.remove('job/a')
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/clients/client%2Fa')
    expect(fetchMock.mock.calls[0][1]?.method).toBe('DELETE')
    expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/jobs/job%2Fa')
    expect(fetchMock.mock.calls[1][1]?.method).toBe('DELETE')

    fetchMock.mockResolvedValue(jsonResponse({ jobs: 2, artifacts: 3, inputFiles: 1, reclaimedBytes: 4096 }))
    await expect(jobsApi.prune(30)).resolves.toMatchObject({ jobs: 2, artifacts: 3 })
    expect(fetchMock.mock.calls[2][0]).toBe('/api/v1/jobs/prune')
    expect(fetchMock.mock.calls[2][1]?.method).toBe('POST')
    expect(fetchMock.mock.calls[2][1]?.body).toBe(JSON.stringify({ olderThanDays: 30 }))
  })
})
