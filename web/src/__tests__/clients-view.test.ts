import { createPinia } from 'pinia'
import { createApp, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { clientsApi } from '../api'
import { useClientsStore } from '../stores/clients'
import type { ClientInfo, Deployment, ServerCatalog } from '../types'
import ClientsView from '../views/ClientsView.vue'

const catalog: ServerCatalog = {
  profile: { id: 'gpu', name: 'ComfyUI', provider: 'comfyui', port: 8188, kinds: ['image'], allowFileUpload: true },
  pending: ['other: waiting for weights'],
  offers: [{ name: 'test-models', id: 'demo', version: '1', pipelines: [], files: [{ path: 'models/vae/example.gguf', size: 100, sha256: 'abc' }] }],
}
function client(clientId: string): ClientInfo {
  return {
    clientId, hostId: clientId, workerUrl: '', peerIp: '', online: true, stale: false, lastHeartbeat: null,
    sync: { resource: 'gpu' }, system: null, gpus: [], resourceCount: 0, resources: [], runningJobs: 0, pipelineCount: 0,
  }
}

async function mount() {
  vi.spyOn(clientsApi, 'list').mockResolvedValue({ items: [client('A'), client('B')], catalog })
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp(ClientsView).use(createPinia())
  app.mount(el)
  await vi.waitFor(() => expect(el.querySelectorAll('.client-card')).toHaveLength(2))
  return { el, store: useClientsStore(), close: () => { app.unmount(); el.remove() } }
}

const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]')
afterEach(() => vi.restoreAllMocks())

describe('client monitoring and resource dialogs', () => {
  it('keeps package details and actions out of the overview and the catalog read-only', async () => {
    const { el, close } = await mount()
    try {
      expect(dialog()).toBeNull()
      expect(document.body.textContent).not.toContain('test-models')
      expect(el.textContent).not.toContain('8188')
      expect(el.textContent).not.toContain('waiting for weights')
      expect(el.querySelector('.bundles, select')).toBeNull()
      const catalogButton = el.querySelector<HTMLButtonElement>('.page-heading [aria-haspopup="dialog"]')!
      catalogButton.focus()
      catalogButton.click()
      await nextTick()
      expect(dialog()?.textContent).toContain('test-models')
      expect(dialog()?.textContent).toContain('waiting for weights')
      expect(dialog()?.querySelector('input[type="checkbox"], select')).toBeNull()
      const input = dialog()!.querySelector<HTMLInputElement>('input[type="search"]')!
      input.value = 'not-found'
      input.dispatchEvent(new Event('input'))
      await nextTick()
      expect(dialog()?.textContent).toContain('没有匹配')
      input.value = 'example.gguf'
      input.dispatchEvent(new Event('input'))
      await nextTick()
      expect(dialog()?.textContent).toContain('test-models')
      input.focus()
      document.dispatchEvent(new KeyboardEvent('keydown', { key: '/' }))
      expect(document.activeElement).toBe(input)
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
      await vi.waitFor(() => expect(dialog()).toBeNull())
      expect(document.activeElement).toBe(catalogButton)
      document.dispatchEvent(new KeyboardEvent('keydown', { key: '/' }))
      expect(document.activeElement).toBe(el.querySelector('[aria-label="搜索客户端"]'))
    } finally { close() }
  })

  it('combines connection filters with IP and GPU searches, and clears both from an empty result', async () => {
    const { el, store, close } = await mount()
    try {
      store.items[0].peerIp = '10.2.3.45'
      store.items[0].runningJobs = 1
      store.items[0].gpus = [{ index: 0, name: 'NVIDIA RTX 4090', utilization: 72, temperature: 55, memoryTotal: 100, memoryUsed: 85, memoryFree: 15 }]
      store.items[1].online = false
      await nextTick()
      const cards = () => [...el.querySelectorAll('.client-card h2')].map(card => card.textContent)
      const search = el.querySelector<HTMLInputElement>('[aria-label="搜索客户端"]')!
      const filter = (name: string) => [...el.querySelectorAll<HTMLButtonElement>('.segmented-filter button')].find(btn => btn.textContent === name)!
      search.value = '10.2.3'
      search.dispatchEvent(new Event('input'))
      await nextTick()
      expect(cards()).toEqual(['A'])
      search.value = 'rtx 4090'
      search.dispatchEvent(new Event('input'))
      await nextTick()
      expect(cards()).toEqual(['A'])
      expect(el.querySelector('.usage-bar--warn')?.getAttribute('aria-valuenow')).toBe('72')
      expect(el.querySelector('.usage-bar--hot')?.getAttribute('aria-valuenow')).toBe('85')
      expect(el.textContent).not.toContain('平均利用率')
      filter('离线').click()
      await nextTick()
      expect(cards()).toEqual([])
      el.querySelector<HTMLButtonElement>('.empty-state button')!.click()
      await nextTick()
      expect(search.value).toBe('')
      expect(cards()).toEqual(['A', 'B'])
      filter('执行中').click()
      await nextTick()
      expect(cards()).toEqual(['A'])
      filter('离线').click()
      await nextTick()
      expect(cards()).toEqual(['B'])
    } finally { close() }
  })

  it('deduplicates the resource name without hiding distinct IDs or unavailable states', async () => {
    const { el, store, close } = await mount()
    try {
      store.items[0].resources = [{
        name: 'ComfyUI', provider: 'comfyui', id: 'comfyui', capacity: 1, inUse: 0,
        capability: { id: 'comfyui', label: 'ComfyUI', target: 'host', kinds: ['image'], fileUpload: true },
        pipelines: [], enabled: true, blocked: true, health: 'online', busy: false, runningPipeline: '', statusMessage: '',
      }]
      await nextTick()
      const resource = el.querySelector('.client-resource')!
      expect(resource.textContent?.match(/comfyui/gi)).toHaveLength(1)
      expect(resource.textContent).toContain('图像生成')
      expect(resource.textContent).toContain('主机锁定')
      store.items[0].resources[0].id = 'gpu-a'
      await nextTick()
      expect(el.querySelector('.client-resource')?.textContent).toContain('gpu-a')
    } finally { close() }
  })

  it('refreshes on demand and does not mark a failed request as a new update', async () => {
    const { el, store, close } = await mount()
    try {
      const updatedAt = store.updatedAt
      vi.mocked(clientsApi.list).mockRejectedValueOnce(new Error('offline'))
      el.querySelector<HTMLButtonElement>('[aria-label="刷新客户端监控"]')!.click()
      await vi.waitFor(() => expect(store.error).toBe('offline'))
      expect(store.updatedAt).toBe(updatedAt)
      expect(el.querySelectorAll('.client-card')).toHaveLength(2)
    } finally { close() }
  })

  it('shows progress outside the dialog but keeps details and cancellation inside', async () => {
    const { el, store, close } = await mount()
    try {
      store.items[0].deployment = {
        id: 'active', target: 'A', state: 'downloading', done: 15, total: 20, reused: 0, names: ['test-models@1'],
      }
      await nextTick()
      expect(el.textContent).toContain('下载中 75%')
      expect(el.querySelector<HTMLProgressElement>('progress[aria-label="部署下载进度"]')?.position).toBe(0.75)
      expect(el.textContent).not.toContain('test-models')
      expect(el.textContent).not.toContain('取消部署')
      el.querySelector<HTMLButtonElement>('button[aria-label="部署管理 · A"]')!.click()
      await nextTick()
      expect(dialog()?.textContent).toContain('取消部署')
      expect(dialog()?.textContent).toContain('test-models@1')
      store.items[0].deployment.state = 'activating'
      await nextTick()
      expect(dialog()?.textContent).not.toContain('取消部署')
      expect(el.textContent).toContain('启用中')
    } finally { close() }
  })

  it('keeps the target pinned during polling, resets drafts and closes on removal', async () => {
    const { el, store, close } = await mount()
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const open = (id: string) => el.querySelector<HTMLButtonElement>(`button[aria-label="部署管理 · ${id}"]`)!.click()
    const choice = () => dialog()!.querySelector<HTMLInputElement>('input[value="demo"]')!
    try {
      open('B')
      await nextTick()
      choice().click()
      store.items = [client('B'), client('A')]
      await nextTick()
      expect(dialog()?.getAttribute('aria-label')).toContain('B')
      expect(choice().checked).toBe(true)
      dialog()!.querySelector<HTMLButtonElement>('.button--primary')!.click()
      expect(deploy).toHaveBeenCalledWith('B', ['demo'], false)
      await nextTick()
      dialog()!.querySelector<HTMLButtonElement>('.icon-button')!.click()
      await vi.waitFor(() => expect(dialog()).toBeNull())
      open('A')
      await nextTick()
      choice().click()
      await nextTick()
      expect(choice().checked).toBe(true)
      dialog()!.querySelector<HTMLButtonElement>('.icon-button')!.click()
      await vi.waitFor(() => expect(dialog()).toBeNull())
      open('A')
      await nextTick()
      expect(choice().checked).toBe(false)
      store.items = [client('B')]
      await vi.waitFor(() => expect(dialog()).toBeNull())
    } finally { close() }
  })
})
