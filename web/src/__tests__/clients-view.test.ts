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
      el.querySelector<HTMLButtonElement>('.filter-bar button')!.click()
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
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
      await vi.waitFor(() => expect(dialog()).toBeNull())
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
