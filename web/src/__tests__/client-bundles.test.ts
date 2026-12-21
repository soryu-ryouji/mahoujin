import { createApp, nextTick } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ClientBundles from '../components/ClientBundles.vue'
import { clientsApi } from '../api'
import type { ClientInfo, Deployment } from '../types'

describe('LAN deployments', () => {
  it.each([false, true])('offers trusted online sources and posts manifest IDs (auto=%s)', async (auto) => {
    const client = { clientId: 'dest', online: true, sync: { resource: 'gpu', acceptFrom: auto ? ['source', 'mirror'] : ['source'] } } as ClientInfo
    const source = { clientId: 'source', online: true, sync: { resource: 'gpu', offers: [
      { id: 'revision', name: 'example', version: '1.0', files: [{ path: 'models/vae/x.gguf', size: 42 }], pipelines: [] },
    ] } } as unknown as ClientInfo
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, peers: [source, { ...source, clientId: 'mirror' }, { ...source, clientId: 'other' }] })
    app.mount(el)
    try {
      const select = el.querySelector('select')!
      expect(select.options).toHaveLength(auto ? 4 : 2)
      select.value = auto ? '*' : 'source'
      select.dispatchEvent(new Event('change'))
      await nextTick()
      expect(el.querySelectorAll('input')).toHaveLength(1)
      const checkbox = el.querySelector('input')!
      checkbox.checked = true
      checkbox.dispatchEvent(new Event('change'))
      await nextTick()
      expect(el.textContent).toContain('42 B')
      el.querySelector('button')!.click()
      expect(deploy).toHaveBeenCalledWith(auto ? '' : 'source', 'dest', ['revision'])
    } finally {
      app.unmount()
      deploy.mockRestore()
    }
  })
})
