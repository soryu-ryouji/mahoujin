import { createPinia } from 'pinia'
import { createApp, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, expect, it, vi } from 'vitest'
import { jobsApi } from '../api'
import { useJobsStore } from '../stores/jobs'
import { useAuthStore } from '../stores/auth'
import type { Job } from '../types'
import JobsView from '../views/JobsView.vue'

function job(id: string, status: Job['status'] = 'succeeded', slotHeld = false): Job {
  const now = new Date().toISOString()
  return {
    id, pipeline: 'image', pipelineRevision: 'rev', idempotencyKey: id, provider: 'comfyui',
    kind: 'image', input: { title: id }, status, slotHeld, attempt: 1, maxAttempts: 1,
    nodeId: null, hostId: null, remoteJobId: null, error: null, createdAt: now, updatedAt: now,
    startedAt: null, finishedAt: now, artifacts: ['a', 'b'].map(suffix => ({
      id: `${id}_${suffix}`, jobId: id, name: `${suffix}.bin`, mediaType: 'application/octet-stream',
      url: `/api/v1/artifacts/${id}_${suffix}/content`, size: 4, createdAt: now,
    })),
  }
}

let unmount: (() => void) | undefined
afterEach(() => {
  unmount?.()
  localStorage.clear()
  vi.restoreAllMocks()
})

async function mount() {
  let rows = [job('one'), job('two'), job('busy', 'running'), job('held', 'failed', true), job('queued', 'queued')]
  vi.spyOn(jobsApi, 'list').mockImplementation(async status => rows.filter(j => !status || j.status === status))
  vi.spyOn(jobsApi, 'get').mockImplementation(async id => rows.find(j => j.id === id)!)
  const removeJobs = vi.spyOn(jobsApi, 'removeMany').mockImplementation(async ids => {
    rows = rows.filter(j => !ids.includes(j.id))
    return { jobs: ids.length, artifacts: 4, inputFiles: 0, reclaimedBytes: 16 }
  })
  const removeFiles = vi.spyOn(jobsApi, 'removeArtifacts').mockImplementation(async ids => {
    rows = rows.map(j => ({ ...j, artifacts: j.artifacts.filter(a => !ids.includes(a.id)) }))
    return { jobs: 0, artifacts: ids.length, inputFiles: 0, reclaimedBytes: ids.length * 4 }
  })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: JobsView }] })
  await router.push('/')
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp(JobsView).use(createPinia()).use(router)
  useAuthStore().user = { id: 'admin', username: 'admin', role: 'admin', enabled: true, createdAt: '', jobCount: 0 }
  app.mount(el)
  unmount = () => { app.unmount(); el.remove() }
  await vi.waitFor(() => expect(el.querySelectorAll('.job-card')).toHaveLength(5))
  return { el, store: useJobsStore(), removeJobs, removeFiles }
}

async function click(text: string, root: ParentNode = document) {
  const button = [...root.querySelectorAll('button')].find(b => b.textContent?.trim() === text)
  expect(button, `missing ${text}`).toBeDefined()
  expect(button!.disabled).toBe(false)
  button!.click()
  await nextTick()
}

it('allows administrators to inspect and manage every job in both layouts', async () => {
  const { el, store } = await mount()
  const other = { ...job('private', 'running'), ownerId: 'u', ownerUsername: '小雪', input: { title: 'hidden title' }, error: 'hidden error' }
  store.items = [other, { ...job('private2'), ownerId: 'u' }, job('legacy')]
  await nextTick()
  expect(el.textContent).toContain('清理全站历史')
  const card = el.querySelector('.job-card')!
  expect(card.textContent).toContain('小雪')
  expect(card.textContent).toContain('hidden title')
  expect(card.getAttribute('title')).toContain('hidden error')
  expect(card.textContent).not.toContain('仅本人可查看详情')
  expect(card.querySelector('button')).not.toBeNull()
  expect(el.querySelectorAll('button.job-card__name')).toHaveLength(3)
  expect(el.querySelectorAll('.job-card__download')).toHaveLength(3)
  await click('多选')
  expect(el.querySelectorAll('.card-pick')).toHaveLength(3)
  await click('列表')
  expect(el.querySelector('.job-row')?.textContent).toContain('hidden title')
  expect(el.querySelector('.job-row')?.textContent).toContain('hidden error')
  expect(el.querySelector('.job-row')?.textContent).not.toContain('仅本人可操作')
  expect(el.querySelector('.job-row [title*="hidden"]')).not.toBeNull()
  expect(el.querySelector('.job-row')?.querySelector('button')).not.toBeNull()
  expect(el.querySelectorAll('.job-row input')).toHaveLength(3)
  el.querySelector<HTMLInputElement>('.mine-toggle input')!.click()
  await nextTick()
  expect(jobsApi.list).toHaveBeenLastCalledWith(undefined, 100, true)
  expect(el.textContent).not.toContain('清理全站历史')
})

it('keeps long task and node labels accessible alongside all row actions', async () => {
  const { el, store } = await mount()
  const title = '长任务标题'.repeat(40)
  const pipeline = 'pipeline-' + 'p'.repeat(120)
  const nodeId = 'node_123456789'
  const hostId = 'res-' + 'h'.repeat(80)
  store.items = [{ ...job('one'), input: { title }, pipeline, nodeId, hostId }]
  await click('列表')
  const row = el.querySelector('.job-row')!
  expect(row.querySelector('.job-name-link')?.getAttribute('title')).toContain(title)
  expect(row.querySelector('.job-meta [title]')?.getAttribute('title')).toContain(pipeline)
  expect(row.querySelector('.node-assignment .mono')?.getAttribute('title')).toBe(nodeId)
  expect(row.querySelector('.node-assignment small')?.getAttribute('title')).toBe(hostId)
  expect([...row.querySelectorAll('.table-actions button')].map(button => button.getAttribute('aria-label')))
    .toEqual(['下载首个产物', '查看任务详情', '删除任务与产物'])
})

it('keeps personal jobs available without exposing global cleanup or slot release', async () => {
  const { el, store } = await mount()
  useAuthStore().user = { id: 'u', username: '小雪', role: 'user', enabled: true, createdAt: '', jobCount: 1 }
  store.items = [{ ...job('held', 'failed', true), ownerId: 'u' }]
  await nextTick()
  expect(el.querySelector('h1')?.textContent).toBe('我的任务')
  expect(el.textContent).not.toContain('清理全站历史')
  expect(el.querySelector('.mine-toggle')).toBeNull()
  el.querySelector<HTMLButtonElement>('button.job-card__name')!.click()
  await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).not.toBeNull())
  expect(document.querySelector('[role="dialog"]')?.textContent).not.toContain('释放并发名额')
})

it('selects eligible jobs across grid/list views, snapshots IDs and preserves history when deleting files', async () => {
  const { el, store, removeJobs, removeFiles } = await mount()
  await click('多选')
  expect(el.querySelectorAll('.card-pick input:disabled')).toHaveLength(3)
  el.querySelector<HTMLInputElement>('.card-pick input[value="one"]')!.click()
  await nextTick()
  expect(el.querySelector<HTMLInputElement>('.selection-bar input')?.indeterminate).toBe(true)
  await click('列表')
  expect(el.querySelector<HTMLInputElement>('.job-row input[value="one"]')?.checked).toBe(true)
  el.querySelector<HTMLInputElement>('.selection-bar input')!.click()
  await nextTick()
  expect(el.querySelector('.selection-bar')?.textContent).toContain('已选 2 个任务 · 4 个产物')
  store.replace(job('busy'))
  await nextTick()
  expect(el.querySelector<HTMLInputElement>('.job-row input[value="busy"]')?.checked).toBe(false)
  await click('仅删除产物')
  expect(document.querySelector('[role="dialog"]')?.textContent).toContain('保留任务记录')
  expect(removeFiles).not.toHaveBeenCalled()
  await click('确认删除')
  await vi.waitFor(() => expect(store.items[0].artifacts).toHaveLength(0))
  expect(removeFiles).toHaveBeenCalledExactlyOnceWith(['one_a', 'one_b', 'two_a', 'two_b'])
  expect(removeJobs).not.toHaveBeenCalled()
  expect(store.items).toHaveLength(5)
  expect(store.items[2].artifacts).toHaveLength(2)
})

it('clears invisible selections when filtering, rejects stale eligibility and submits just one job batch', async () => {
  const { el, store, removeJobs, removeFiles } = await mount()
  await click('多选')
  el.querySelector<HTMLInputElement>('.selection-bar input')!.click()
  await nextTick()
  store.replace(job('one', 'failed', true))
  await nextTick()
  expect(el.querySelector('.selection-bar')?.textContent).toContain('已选 1 个任务')
  await click('已完成', el.querySelector('.segmented-filter')!)
  await vi.waitFor(() => expect(store.items).toHaveLength(2))
  expect(el.querySelector('.selection-bar')).toBeNull()
  await click('多选')
  expect(el.querySelectorAll('input:checked')).toHaveLength(0)
  el.querySelector<HTMLInputElement>('.selection-bar input')!.click()
  await nextTick()
  await click('删除任务与产物')
  expect(document.querySelector('[role="dialog"]')?.textContent).toContain('2 个任务')
  await click('取消')
  expect(removeJobs).not.toHaveBeenCalled()
  await click('删除任务与产物')
  await click('确认删除')
  await vi.waitFor(() => expect(store.items).toHaveLength(0))
  expect(removeJobs).toHaveBeenCalledExactlyOnceWith(['one', 'two'])
  expect(removeFiles).not.toHaveBeenCalled()
})

it('keeps the detail open and unselected artifacts intact after partial deletion and retry', async () => {
  const { el, store, removeFiles, removeJobs } = await mount()
  el.querySelector<HTMLButtonElement>('.job-card__name')!.click()
  await vi.waitFor(() => expect(document.querySelectorAll('.artifact-item')).toHaveLength(2))
  document.querySelector<HTMLInputElement>('.artifact-item input[value="one_b"]')!.click()
  await nextTick()
  expect(document.querySelector<HTMLButtonElement>('.modal__footer .button--danger-ghost')?.disabled).toBe(true)
  await click('删除所选产物')
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  await vi.waitFor(() => expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1))
  expect(document.body.classList.contains('modal-open')).toBe(true)
  expect(removeFiles).not.toHaveBeenCalled()
  removeFiles.mockRejectedValueOnce(new Error('failed'))
  await click('删除所选产物')
  await click('确认删除')
  await vi.waitFor(() => expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1))
  expect(document.querySelector<HTMLInputElement>('.artifact-item input[value="one_b"]')?.checked).toBe(true)
  await click('删除所选产物')
  await click('确认删除')
  await vi.waitFor(() => expect(document.querySelectorAll('.artifact-item')).toHaveLength(1))
  expect(removeFiles).toHaveBeenLastCalledWith(['one_b'])
  expect(removeJobs).not.toHaveBeenCalled()
  expect(store.selected?.artifacts.map(a => a.id)).toEqual(['one_a'])
  expect(store.items[0].artifacts.map(a => a.id)).toEqual(['one_a'])
})

it('does not restore deleted files from a list or detail poll already in flight', async () => {
  const { store } = await mount()
  const stale = job('one')
  store.selected = stale
  let resolveList!: (jobs: Job[]) => void
  let resolveDetail!: (job: Job) => void
  vi.mocked(jobsApi.list).mockReturnValueOnce(new Promise(resolve => { resolveList = resolve }))
  vi.mocked(jobsApi.get).mockReturnValueOnce(new Promise(resolve => { resolveDetail = resolve }))
  const reads = [store.load(), store.loadDetail(stale.id)]
  await store.removeArtifacts(['one_a'])
  resolveList([stale])
  resolveDetail(stale)
  await Promise.all(reads)
  expect(store.selected?.artifacts.map(a => a.id)).toEqual(['one_b'])
  expect(store.items[0].artifacts.map(a => a.id)).toEqual(['one_b'])
})
