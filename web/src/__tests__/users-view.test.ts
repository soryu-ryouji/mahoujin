import { createPinia } from 'pinia'
import { createApp, nextTick, type App } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getStoredToken, storeToken } from '../api/client'
import type { User } from '../api/users'
import { useAuthStore } from '../stores/auth'
import UsersView from '../views/UsersView.vue'

const person: User = {
  id: 'u1', username: 'Alice', role: 'user', enabled: true, jobCount: 2, createdAt: '2026-01-01T00:00:00Z',
}
const operator: User = { ...person, id: 'u2', role: 'admin', username: 'Bob' }
const admin: User = { ...operator, id: 'admin', username: 'admin' }
const fetchMock = vi.fn<typeof fetch>()
const token = { id: 'key-1', name: 'Web', createdAt: person.createdAt }
const dialog = () => document.querySelector('[role="dialog"]')
const buttons = () => [...document.querySelectorAll('button')]
const secretField = () => document.querySelector<HTMLTextAreaElement>('textarea[aria-label="个人令牌"]')
let app: App
let root: HTMLElement

function reply(data: unknown, status = 200) {
  fetchMock.mockResolvedValueOnce(new Response(status === 204 ? null : JSON.stringify(data), { status }))
}
async function click(label: string) {
  const button = buttons().find(b => b.textContent?.trim() === label || b.getAttribute('aria-label') === label)
  expect(button, label).toBeDefined()
  button!.click()
  await nextTick()
}
async function fill(selector: string, value: string) {
  const el = document.querySelector<HTMLInputElement | HTMLSelectElement>(selector)!
  el.value = value
  el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? 'change' : 'input'))
  await nextTick()
}
function checkMutation(path: string, method: string, payload?: object) {
  const [url, init] = fetchMock.mock.lastCall!
  expect(url).toBe(`/api/v1/users${path}`)
  expect(init?.method).toBe(method)
  if (payload) expect(JSON.parse(String(init?.body))).toEqual(payload)
}

beforeEach(async () => {
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockReset()
  reply({ items: [admin, person, operator] })
  storeToken('operator-token')
  root = document.createElement('div')
  document.body.append(root)
  const pinia = createPinia()
  app = createApp(UsersView).use(pinia)
  useAuthStore(pinia).user = operator
  app.mount(root)
  await vi.waitFor(() => expect(root.querySelectorAll('tbody tr')).toHaveLength(3))
})
afterEach(() => {
  app.unmount()
  root.remove()
  storeToken('')
})

describe('用户管理', () => {
  it('protects the built-in administrator and the currently logged-in account', async () => {
    const rows = root.querySelectorAll('tbody tr')
    expect(rows[0].querySelector('button')).toBeNull()
    expect(rows[2].querySelector('button')).toBeNull()
    await fill('[type="search"]', 'alice')
    expect(root.querySelectorAll('tbody tr')).toHaveLength(1)
    await click('已禁用')
    expect(root.textContent).toContain('没有匹配')
  })

  it('creates a private account and displays its initial token once without replacing the login', async () => {
    await click('新建用户')
    await fill('[name="username"]', '  Carol  ')
    reply({ user: { ...person, id: 'u3', username: 'Carol' }, token: 'new-token' }, 201)
    await click('创建用户')
    await vi.waitFor(() => expect(secretField()?.value).toBe('new-token'))
    checkMutation('', 'POST', { username: 'Carol', role: 'user', expiresAt: null })
    expect(getStoredToken()).toBe('operator-token')
    await click('复制令牌')
    // jsdom has no clipboard API, as on plain HTTP. The token remains selectable.
    expect(secretField()?.selectionStart).toBe(0)
    expect(secretField()?.selectionEnd).toBe('new-token'.length)
    await click('完成')
    expect(secretField()).toBeNull()
    expect(root.textContent).toContain('Carol')
    expect(document.body.textContent).not.toContain('new-token')
  })

  it('retains the draft after a conflict and sends only edited fields with the local expiry in UTC', async () => {
    await click('编辑用户 · Alice')
    await fill('[name="username"]', 'Bob')
    reply({ error: { message: '名称已存在' } }, 409)
    await click('保存更改')
    await vi.waitFor(() => expect(dialog()?.textContent).toContain('名称已存在'))
    expect(document.querySelector<HTMLInputElement>('[name="username"]')?.value).toBe('Bob')
    await fill('[name="username"]', 'Alice')
    await fill('[name="role"]', 'admin')
    const local = '2099-06-07T17:10'
    await fill('[name="expiresAt"]', local)
    const changes = { role: 'admin', expiresAt: new Date(local).toISOString() }
    reply({ ...person, ...changes })
    await click('保存更改')
    checkMutation('/u1', 'PATCH', changes)
    await vi.waitFor(() => expect(dialog()).toBeNull())
    await click('编辑用户 · Alice')
    expect(document.querySelector<HTMLInputElement>('[name="expiresAt"]')?.value).toBe(local)
    await fill('[name="expiresAt"]', '')
    reply(person)
    await click('保存更改')
    checkMutation('/u1', 'PATCH', { expiresAt: null })
  })

  it('requires confirmation before disabling or removing users and updates the list immediately', async () => {
    await click('禁用用户 · Alice')
    expect(dialog()?.textContent).toContain('排队任务会取消')
    expect(fetchMock).toHaveBeenCalledOnce()
    reply({ ...person, enabled: false })
    await click('确认禁用')
    checkMutation('/u1', 'PATCH', { enabled: false })
    await vi.waitFor(() => expect(dialog()).toBeNull())
    await click('启用用户 · Alice')
    reply(person)
    await click('确认启用')
    checkMutation('/u1', 'PATCH', { enabled: true })
    await vi.waitFor(() => expect(dialog()).toBeNull())
    await click('删除用户 · Alice')
    expect(fetchMock).toHaveBeenCalledTimes(3)
    reply(null, 204)
    await click('确认删除')
    checkMutation('/u1', 'DELETE')
    await vi.waitFor(() => expect(root.textContent).not.toContain('Alice'))
  })

  it('does not restore a deleted user when an earlier refresh finishes late', async () => {
    let finish!: (response: Response) => void
    fetchMock.mockReturnValueOnce(new Promise<Response>(resolve => { finish = resolve }))
    await click('刷新用户管理')
    await click('删除用户 · Alice')
    reply(null, 204)
    await click('确认删除')
    await vi.waitFor(() => expect(dialog()).toBeNull())
    finish(Response.json({ items: [admin, person, operator] }))
    await vi.waitFor(() => expect(root.querySelector('button[aria-label="刷新用户管理"]:disabled')).toBeNull())
    expect(root.textContent).not.toContain('Alice')
  })

  it.each([false, true])('separates issuance from resetting all tokens (reset=%s)', async (reset) => {
    reply({ items: [token] })
    await click('管理令牌 · Alice')
    await vi.waitFor(() => expect(dialog()?.textContent).toContain('Web'))
    await fill('[role="dialog"] input', 'Codex')
    reply({ token: 'issued-token' }, 201)
    if (reset) {
      await click('重置全部令牌')
      expect(fetchMock).toHaveBeenCalledTimes(2)
      await click('确认重置')
    } else {
      await click('签发令牌')
    }
    checkMutation('/u1/tokens', 'POST', { name: 'Codex', reset })
    await vi.waitFor(() => expect(secretField()?.value).toBe('issued-token'))
    await click('完成')
    expect(secretField()).toBeNull()
  })

  it('revokes the selected token by id after confirmation', async () => {
    reply({ items: [token, { ...token, id: 'key-2', name: 'Codex' }] })
    await click('管理令牌 · Alice')
    await vi.waitFor(() => expect(dialog()?.textContent).toContain('Web'))
    await click('撤销令牌 · Web')
    expect(fetchMock).toHaveBeenCalledTimes(2)
    reply(null, 204)
    await click('确认撤销')
    checkMutation('/u1/tokens/key-1', 'DELETE')
    await vi.waitFor(() => expect(dialog()?.textContent).not.toContain('Web'))
    expect(dialog()?.textContent).toContain('Codex')
  })
})
