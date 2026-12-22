import { createPinia } from 'pinia'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { expect, it, vi } from 'vitest'
import { summaryApi } from '../api'
import AppShell from '../components/AppShell.vue'
import { useClientsStore } from '../stores/clients'
import type { ClientInfo, Summary } from '../types'

it('uses the full client list on the monitoring page and polls the summary only on other pages', async () => {
  const page = { render: () => h('div') }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['clients', 'nodes', 'pipelines', 'jobs'].map(name => ({ path: `/${name}`, name, component: page })),
  })
  await router.push('/clients')
  const get = vi.spyOn(summaryApi, 'get').mockResolvedValue({ clients: { online: 3, total: 4 } } as Summary)
  const el = document.createElement('div')
  const app = createApp(AppShell).use(createPinia()).use(router)
  app.mount(el)
  const clients = useClientsStore()
  const status = () => el.querySelector('.app-status')?.textContent
  try {
    clients.loaded = true
    clients.items = [{ online: true }, { online: false }] as ClientInfo[]
    await nextTick()
    expect(status()).toBe('1/2 客户端在线')
    expect(get).not.toHaveBeenCalled()
    clients.items.pop()
    await nextTick()
    expect(status()).toBe('1/1 客户端在线')
    clients.error = 'offline'
    await nextTick()
    expect(status()).toBe('API 连接异常')
    await router.push('/nodes')
    await vi.waitFor(() => expect(status()).toBe('3/4 客户端在线'))
    expect(get).toHaveBeenCalledTimes(1)
    clients.error = ''
    await router.push('/clients')
    await nextTick()
    expect(status()).toBe('1/1 客户端在线')
  } finally {
    app.unmount()
    get.mockRestore()
  }
})
