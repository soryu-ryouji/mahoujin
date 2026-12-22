import { createApp, nextTick } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ClientBundles from '../components/ClientBundles.vue'
import ServerCatalogPanel from '../components/ServerCatalogPanel.vue'
import { clientsApi } from '../api'
import type { ClientInfo, Deployment } from '../types'

describe('Server assignments', () => {
  it('queues an uncached root or prefetches it separately without claiming an estimated size', async () => {
    const client = { clientId: 'dest', online: true, sync: { resource: 'gpu' } } as ClientInfo
    const catalog = { offers: [], uncached: [
      { id: 'cache:base', name: 'base', version: '1', pipelines: [], files: [{ path: 'models/vae/a.gguf', size: 0, sha256: 'hash' }] },
      { id: 'cache:root', name: 'root', version: '1', pipelines: [], files: null, dependsOn: ['cache:base'] },
    ] }
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const cache = vi.spyOn(clientsApi, 'cache').mockResolvedValue(catalog)
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, catalog })
    const panel = createApp(ServerCatalogPanel, { catalog })
    const info = document.createElement('div')
    document.body.append(el, info)
    app.mount(el)
    panel.mount(info)
    try {
      el.querySelector<HTMLInputElement>('input[value="cache:root"]')!.click()
      await nextTick()
      expect(el.textContent).toContain('总大小待缓存后确定')
      expect(el.textContent).toContain('自动包含：base')
      el.querySelector('button')!.click()
      expect(deploy).toHaveBeenCalledWith('dest', ['cache:root'], false)
      expect(cache).not.toHaveBeenCalled()
      info.querySelectorAll('button')[1].click()
      expect(cache).toHaveBeenCalledWith(['cache:root'])
    } finally {
      app.unmount()
      panel.unmount()
      el.remove()
      info.remove()
      cache.mockRestore()
      deploy.mockRestore()
    }
  })

  it('deploys models and runtimes without peers or extra credentials', async () => {
    const client = { clientId: 'dest', online: true, sync: { resource: 'gpu' } } as ClientInfo
    const catalog = { offers: ['models/vae/test.gguf', 'runtimes/test.7z'].map((path, i) => ({
      id: `file-${i}`, name: path, version: '1', pipelines: [], files: [{ path, sha256: 'test', size: 123 }],
    })) }
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, catalog })
    document.body.append(el)
    app.mount(el)
    try {
      const [model, runtime] = el.querySelectorAll('input')
      expect(runtime.disabled).toBe(false)
      model.click()
      runtime.click()
      await nextTick()
      el.querySelector('button')!.click()
      expect(deploy).toHaveBeenCalledWith('dest', ['file-0', 'file-1'], false)
    } finally {
      app.unmount()
      el.remove()
      deploy.mockRestore()
    }
  })

  it('previews a shared transitive dependency once and blocks missing dependencies', async () => {
    const client = { clientId: 'A', online: true, sync: { resource: 'gpu', installed: ['base'] } } as ClientInfo
    const pack = (id: string, dependsOn: string[], path?: string) => ({
      id, name: id, version: '1', pipelines: [], dependsOn, files: path ? [{ path, size: 42, sha256: 'hash' }] : null,
    })
    const catalog = { offers: [pack('base', [], 'models/vae/demo.gguf'), pack('plugin', ['base']),
      pack('B', ['plugin', 'base']), pack('runtime', ['missing'], 'runtimes/gpu.7z'), pack('blocked', ['runtime'])] }
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, catalog })
    document.body.append(el)
    app.mount(el)
    try {
      const [base, plugin, root, , blocked] = el.querySelectorAll('input')
      expect(blocked.disabled).toBe(true)
      expect(blocked.closest('label')!.textContent).toContain('等待依赖缓存就绪')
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
      expect(deploy).toHaveBeenCalledWith('A', ['B'], false)
    } finally {
      app.unmount()
      el.remove()
      deploy.mockRestore()
    }
  })

  it('groups by transitive pipelines and runtime, previews shared model reuse and only submits selected roots', async () => {
    const client = { clientId: 'A', online: true, sync: { resource: 'gpu', installed: ['models', 'game'] } } as ClientInfo
    const pack = (id: string, dependsOn: string[], pipeline?: string, file?: string) => ({
      id, name: id, version: '1', dependsOn,
      pipelines: pipeline ? [{ path: pipeline, sha256: id, size: 500 }] : [],
      files: file ? [{ path: file, sha256: id, size: 42 }] : null,
    })
    const catalog = {
      offers: [pack('models', [], undefined, 'models/vae/demo.gguf'), pack('runtime', [], undefined, 'runtimes/test.zip'),
        pack('game', ['models'], 'game-3d'), pack('detail', ['models'], 'detail-3d'),
        pack('starter', ['runtime', 'game']), pack('combo', ['game', 'detail'])],
      pipelineDescriptions: { game: '游戏模型。目标 2 万面。', detail: '高精模型。' },
      pipelineAliases: { game: '游戏版 3D', detail: '高精版 3D' },
    }
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, catalog })
    document.body.append(el)
    app.mount(el)
    const box = (id: string) => el.querySelector<HTMLInputElement>(`input[value="${id}"]`)!
    try {
      const starter = box('starter')
      expect(starter.disabled).toBe(false)
      expect(starter.closest('label')!.textContent).toContain('游戏模型')
      expect(starter.closest('label')!.textContent).toContain('管线已装')
      expect(box('detail').closest('label')!.textContent).not.toContain('管线已装')
      expect(starter.closest('details')!.querySelector('summary')!.textContent).toContain('含运行时')
      expect(starter.closest('details')!.open).toBe(true)
      expect(box('game').closest('details')!.open).toBe(false)
      expect(box('combo').closest('details')!.querySelector('summary')!.textContent).toContain('多管线')
      expect(box('models').closest('details')!.open).toBe(false)
      box('game').click()
      box('detail').click()
      await nextTick()
      expect(box('models').checked && box('models').disabled).toBe(true)
      expect(el.textContent).toContain('目标 2 万面')
      expect(box('game').closest('label')!.textContent).toContain('游戏版 3D')
      expect(el.textContent).toContain('高精版 3D')
      expect(el.textContent).toContain('文件合计 42 B，预计复用 42 B')
      expect(el.textContent).toContain('自动包含：models')
      box('game').click()
      await nextTick()
      expect(box('models').checked && box('models').disabled).toBe(true)
      el.querySelector('button')!.click()
      expect(deploy).toHaveBeenCalledWith('A', ['detail'], false)
    } finally {
      app.unmount()
      el.remove()
      deploy.mockRestore()
    }
  })

  it('allows plugins without extra credentials but still requires Python for wheels', async () => {
    const client = { clientId: 'dest', online: true, sync: { resource: 'gpu' } } as ClientInfo
    const catalog = { offers: [
      { id: 'gguf', name: 'gguf', files: [{ path: 'plugins/GGUF/plugin.zip', size: 20 },
        { path: 'plugins/GGUF/demo-1-py3-none-any.whl', size: 10 }], pipelines: [] },
      { id: 'runtime', name: 'portable', files: [{ path: 'runtimes/env.7z', size: 15 }], pipelines: [] },
    ] }
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, catalog })
    document.body.append(el)
    app.mount(el)
    try {
      const [plugin, runtime] = el.querySelectorAll('input')
      plugin.click()
      await nextTick()
      expect(el.textContent).toContain('plugin_python')
      expect(el.querySelector('button')!.disabled).toBe(true)
      runtime.click()
      await nextTick()
      expect(el.textContent).not.toContain('plugin_python')
      expect(el.querySelector('button')!.disabled).toBe(false)
    } finally {
      app.unmount()
      el.remove()
    }
  })

  it.each([false, true])('requires confirmation before replacing a lock (clear=%s)', async (clear) => {
    const client = { clientId: 'dest', online: true, sync: { resource: 'gpu', acceptFrom: ['cache'] },
      deployment: { id: 'old', state: 'complete', names: ['old'], assigned: { old: 'old' } } } as unknown as ClientInfo
    const catalog = { offers: ['old', 'new'].map(id => ({ id, name: id, version: '1', files: null, pipelines: [] })) }
    const deploy = vi.spyOn(clientsApi, 'deploy').mockResolvedValue({} as Deployment)
    const el = document.createElement('div')
    const app = createApp(ClientBundles, { client, catalog })
    document.body.append(el)
    app.mount(el)
    try {
      expect(el.textContent).not.toContain('cache')
      if (!clear) {
        el.querySelector<HTMLInputElement>('input[value="new"]')!.click()
        await nextTick()
        expect(el.textContent).toContain('保留：old')
      }
      const select = el.querySelector('select')!
      select.value = 'replace'
      select.dispatchEvent(new Event('change'))
      await nextTick()
      expect(el.querySelector('button')!.disabled).toBe(true)
      el.querySelector<HTMLInputElement>('label.blocked input')!.click()
      await nextTick()
      el.querySelector('button')!.click()
      expect(deploy).toHaveBeenCalledWith('dest', clear ? [] : ['new'], true)
    } finally {
      app.unmount()
      el.remove()
      deploy.mockRestore()
    }
  })
})
