import { createApp, nextTick } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ClientBundles from '../components/ClientBundles.vue'
import { clientsApi } from '../api'
import type { ClientInfo, Deployment } from '../types'

describe('LAN deployments', () => {
  it('deploys from Server without any peers and disables unpinned runtimes', async () => {
    const client = { clientId: 'dest', online: true, sync: { resource: 'gpu', acceptServer: true } } as ClientInfo
    const catalog = { offers: ['models/vae/test.gguf', 'runtimes/test.7z'].map((path, i) => ({
      id: `file-${i}`, name: path, version: '1', pipelines: [], files: [{ path, sha256: 'test', size: 123 }],
    })) }
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, peers: [], catalog })
    app.mount(el)
    try {
      const [model, runtime] = el.querySelectorAll('input')
      expect(runtime.disabled).toBe(true)
      model.checked = true
      model.dispatchEvent(new Event('change'))
      await nextTick()
      el.querySelector('button')!.click()
      expect(deploy).toHaveBeenCalledWith('@server', 'dest', ['file-0'])
    } finally {
      app.unmount()
      deploy.mockRestore()
    }
  })

  it('previews a shared transitive dependency once, submits only roots and propagates authorization', async () => {
    const client = { clientId: 'A', online: true, sync: { resource: 'gpu', acceptServer: true, installed: ['base'] } } as ClientInfo
    const pack = (id: string, dependsOn: string[], path?: string) => ({
      id, name: id, version: '1', pipelines: [], dependsOn, files: path ? [{ path, size: 42, sha256: 'hash' }] : null,
    })
    const catalog = { offers: [pack('base', [], 'models/vae/demo.gguf'), pack('plugin', ['base']),
      pack('B', ['plugin', 'base']), pack('runtime', [], 'runtimes/gpu.7z'), pack('blocked', ['runtime'])] }
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, peers: [], catalog })
    document.body.append(el)
    app.mount(el)
    try {
      const [base, plugin, root, , blocked] = el.querySelectorAll('input')
      expect(blocked.disabled).toBe(true)
      expect(blocked.closest('label')!.textContent).toContain('runtime_sha256')
      root.click()
      await nextTick()
      expect(base.checked && plugin.checked && base.disabled && plugin.disabled).toBe(true)
      expect(el.textContent).toContain('42 B')
      root.click()
      await nextTick()
      expect(base.checked || plugin.checked || base.disabled || plugin.disabled).toBe(false)
      root.click()
      await nextTick()
      el.querySelector('button')!.click()
      expect(deploy).toHaveBeenCalledWith('@server', 'A', ['B'])
    } finally {
      app.unmount()
      el.remove()
      deploy.mockRestore()
    }
  })

  it('requires the exact plugin and wheel set pinned on the target', () => {
    const zip = 'plugins/Example/plugin.zip'
    const wheel = 'plugins/Example/demo-1-py3-none-any.whl'
    const client = { clientId: 'dest', online: true, sync: { resource: 'gpu', acceptServer: true,
      pluginPins: { [zip]: 'abc', [wheel]: 'def' } } } as unknown as ClientInfo
    const catalog = { offers: [['abc'], ['abc', 'bad'], ['abc', 'def']].map((hashes, i) => ({
      id: String(i), name: 'demo', version: String(i), pipelines: [], requiredNodes: ['ExampleNode'],
      files: hashes.map((sha256, j) => ({ path: j ? wheel : zip, sha256, size: 10 })),
    })) }
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, peers: [], catalog })
    app.mount(el)
    try {
      expect([...el.querySelectorAll('input')].map(input => input.disabled)).toEqual([true, true, false])
      expect(el.textContent).toContain('plugin_pins')
      expect(el.textContent).toContain('ExampleNode')
    } finally {
      app.unmount()
    }
  })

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
