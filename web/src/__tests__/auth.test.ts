import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { jobsApi } from '../api'
import { getStoredToken, storeToken } from '../api/client'
import type { User } from '../api/users'
import router from '../router'
import { useAuthStore } from '../stores/auth'
import { useClientsStore } from '../stores/clients'
import { useJobsStore } from '../stores/jobs'
import type { Job } from '../types'
import { useToasts } from '../utils/toast'

const alice: User = { id: 'alice', username: 'Alice', role: 'user', enabled: true, createdAt: '', jobCount: 1 }
const bob: User = { ...alice, id: 'bob', username: 'Bob', role: 'admin' }
const fetchMock = vi.fn()

beforeEach(() => {
  setActivePinia(createPinia())
  storeToken('')
  vi.stubGlobal('fetch', fetchMock.mockReset())
  vi.stubGlobal('scrollTo', vi.fn())
})

afterEach(() => {
  storeToken('')
  vi.restoreAllMocks()
})

it('validates /me before saving a personal token and keeps invalid credentials out of storage', async () => {
  const auth = useAuthStore()
  fetchMock.mockResolvedValueOnce(Response.json({}, { status: 401 }))
  await expect(auth.login('bad')).rejects.toMatchObject({ status: 401 })
  expect(auth.isAuthenticated).toBe(false)
  expect(getStoredToken()).toBe('')
  fetchMock.mockResolvedValueOnce(Response.json(alice))
  const login = auth.login(' personal ')
  expect(getStoredToken()).toBe('')
  await login
  expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/me')
  expect(fetchMock.mock.calls[1][1].headers.get('Authorization')).toBe('Bearer personal')
  expect(getStoredToken()).toBe('personal')
  expect(auth.user).toEqual(alice)
  expect(auth.isAdmin).toBe(false)
})

it('restores roles before opening protected routes and drops admin caches after a demotion', async () => {
  storeToken('personal')
  fetchMock.mockResolvedValueOnce(Response.json(bob))
  await router.push('/users')
  expect(router.currentRoute.value.name).toBe('users')
  const auth = useAuthStore()
  expect(auth.isAdmin).toBe(true)
  useClientsStore().loaded = true
  useJobsStore().items = [{ id: 'private' } as Job]
  fetchMock.mockResolvedValueOnce(Response.json({ ...bob, role: 'user' }))
  await auth.refresh()
  expect(auth.isAdmin).toBe(false)
  expect(useClientsStore().loaded).toBe(false)
  expect(useJobsStore().items).toEqual([])
  for (const path of ['/', '/nodes', '/users', '/clients']) {
    await router.push(path)
    expect(router.currentRoute.value.name).toBe('jobs')
  }
  await router.push('/pipelines')
  expect(router.currentRoute.value.name).toBe('pipelines')
  auth.logout()
  await router.push('/jobs')
  expect(router.currentRoute.value.name).toBe('login')
})

it('isolates selected jobs and late polls across account switches', async () => {
  const auth = useAuthStore()
  fetchMock.mockResolvedValueOnce(Response.json(alice))
  await auth.login('first')
  const old = useJobsStore()
  const privateJob = { id: 'private' } as Job
  old.items = [privateJob]
  old.selected = privateJob
  useToasts().push('Private file')
  let finish!: (jobs: Job[]) => void
  vi.spyOn(jobsApi, 'list').mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  const pending = old.load()
  auth.logout()
  expect(useToasts().toasts.value).toEqual([])
  fetchMock.mockResolvedValueOnce(Response.json(bob))
  await auth.login('second')
  finish([privateJob])
  await pending
  expect(useJobsStore().items).toEqual([])
  expect(useJobsStore().selected).toBeNull()
  expect(auth.user?.id).toBe('bob')
})
