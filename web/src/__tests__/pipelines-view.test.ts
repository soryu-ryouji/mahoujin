import { createPinia } from 'pinia'
import { createApp, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { pipelinesApi } from '../api'
import type { PipelineCatalogEntry } from '../types'
import { pipelineStatus } from '../utils/resourceStatus'
import { usePipelinesStore } from '../stores/pipelines'
import PipelinesView from '../views/PipelinesView.vue'

const audio: PipelineCatalogEntry = {
  revision: 'abc123', name: 'sfx', provider: 'comfyui', kind: 'audio', description: '输入提示词，返回 MP3', inputSchema: { required: ['prompt'] }, outputs: [{ mediaType: 'audio/mpeg' }],
  resources: [], onlineResources: 0, uploadResources: 0, updatedAt: '2026-01-01T00:00:00Z',
}

async function mountView(resources: PipelineCatalogEntry['resources']) {
  vi.spyOn(pipelinesApi, 'catalog').mockResolvedValue([{ ...audio, resources }])
  const container = document.createElement('div')
  document.body.appendChild(container)
  const app = createApp(PipelinesView).use(createPinia())
  app.mount(container)
  await nextTick()
  await vi.waitFor(() => expect(container.querySelector('.loading-state')).toBeNull())
  await nextTick()
  return { container, unmount: () => { app.unmount(); container.remove() } }
}

afterEach(() => vi.restoreAllMocks())

describe('pipeline resources', () => {
  const offline = { clientId: 'a', name: 'A', status: 'client_offline' } as const
  const online = { clientId: 'b', name: 'B', status: 'online' } as const

  it('greys out the last offline resource and recovers without downloading the workflow again', async () => {
    const { container, unmount } = await mountView([offline])
    try {
      const row = container.querySelector('tbody tr')!
      expect(row.textContent).toContain('客户端离线')
      expect(row.classList.contains('pipeline-unavailable')).toBe(true)
      expect(row.textContent).toContain(audio.description)
      expect(row.querySelectorAll('button')).toHaveLength(1)
      vi.mocked(pipelinesApi.catalog).mockResolvedValue([{ ...audio, resources: [offline, online], onlineResources: 1, uploadResources: 1 }])
      await usePipelinesStore().load()
      await nextTick()
      expect(row.classList.contains('pipeline-unavailable')).toBe(false)
      expect(row.textContent).toContain('1/2 在线')
      expect(row.textContent).toContain('b / B')
      row.querySelector('button')!.click()
      await nextTick()
      expect(document.body.textContent).toContain('audio/mpeg')
      expect(document.body.textContent).toContain('prompt')
      expect(document.querySelector('textarea')).toBeNull()
    } finally {
      unmount()
    }
  })

  it('distinguishes queueing, missing resources and missing data', () => {
    const entry = { ...audio, onlineResources: 0, uploadResources: 0, resources: [] }
    expect(pipelineStatus(entry).label).toBe('无匹配资源')
    expect(pipelineStatus().label).toBe('状态未知')
    expect(pipelineStatus({ ...entry, onlineResources: 1, resources: [{ ...online, status: 'busy' }] }).label).toBe('忙碌 · 可排队')
  })
})
