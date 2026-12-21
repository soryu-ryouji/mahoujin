import { createApp, nextTick, reactive } from 'vue'
import { describe, expect, it } from 'vitest'
import ClientVersion from '../components/ClientVersion.vue'
import type { ClientSoftware } from '../types'

describe('Client version status', () => {
  it('shows published versions, progress, drain and rollback', async () => {
    const software = reactive<ClientSoftware>({ version: '1.9.0', platform: 'windows-amd64', state: 'idle' })
    const el = document.createElement('div')
    const app = createApp(ClientVersion, { software, latest: '1.10.0', online: true })
    app.mount(el)
    try {
      expect(el.textContent).toContain('等待更新')
      expect(el.textContent).toContain('v1.9.0')
      expect(el.textContent).toContain('最新 v1.10.0')
      software.state = 'downloading'
      software.progress = 65
      await nextTick()
      expect(el.querySelector('[role="progressbar"]')?.getAttribute('aria-valuenow')).toBe('65')
      software.state = 'draining'
      await nextTick()
      expect(el.textContent).toContain('已暂停接单')
      software.state = 'rolled_back'
      software.target = '1.10.0'
      await nextTick()
      expect(el.textContent).toContain('已回滚 · v1.10.0')
    } finally {
      app.unmount()
    }
  })
})
