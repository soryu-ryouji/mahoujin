import { createPinia } from 'pinia'
import { createApp, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { expect, it, vi } from 'vitest'
import { jobsApi } from '../api'
import { useAuthStore } from '../stores/auth'
import { useJobsStore } from '../stores/jobs'
import type { Job } from '../types'
import JobsView from '../views/JobsView.vue'

it('shows live node steps in both job views and the dialog, never as overall progress', async () => {
  const now = new Date().toISOString()
  const job: Job = {
    id: 'job_1', pipeline: 'image', pipelineRevision: 'rev', idempotencyKey: 'id', provider: 'comfyui',
    kind: 'image', input: {}, status: 'running', attempt: 1, maxAttempts: 1, nodeId: 'node', hostId: 'host',
    remoteJobId: 'prompt', error: null, createdAt: now, updatedAt: now, startedAt: now, finishedAt: null, artifacts: [],
    progress: { stage: 'executing', node: '3', nodeType: 'KSampler', value: 4, max: 10, updatedAt: now },
  }
  vi.spyOn(jobsApi, 'list').mockResolvedValue([job])
  vi.spyOn(jobsApi, 'get').mockResolvedValue(job)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: JobsView }] })
  await router.push('/')
  localStorage.removeItem('mahoujin.jobs.view')
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp(JobsView).use(createPinia()).use(router)
  useAuthStore().user = { id: 'admin', username: 'admin', role: 'admin', enabled: true, createdAt: '', jobCount: 0 }
  app.mount(el)
  try {
    await vi.waitFor(() => expect(el.querySelector('.job-card')?.textContent).toContain('4 / 10 · 40%'))
    el.querySelector<HTMLButtonElement>('[title="列表视图"]')!.click()
    await nextTick()
    expect(el.querySelector('.job-row [role="progressbar"]')?.getAttribute('aria-valuenow')).toBe('40')
    el.querySelector<HTMLButtonElement>('.job-name-link')!.click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')?.textContent).toContain('百分比仅表示当前节点的进度'))
    const jobs = useJobsStore()
    jobs.replace({ ...job, progress: { stage: 'executing', node: '4', nodeType: 'VAEDecode', value: 0, max: 0, updatedAt: now } })
    await nextTick()
    expect(document.body.textContent).toContain('当前节点 #4 VAEDecode')
    expect(document.querySelector('[role="progressbar"]')).toBeNull()
    jobs.replace({ ...job, progress: { stage: 'saving', value: 0, max: 0, updatedAt: now } })
    await nextTick()
    expect(el.textContent).toContain('正在回传并保存产物')
    jobs.replace({ ...job, status: 'succeeded' })
    await nextTick()
    expect(document.querySelector('.job-progress')).toBeNull()
  } finally {
    app.unmount()
    el.remove()
    localStorage.removeItem('mahoujin.jobs.view')
    vi.restoreAllMocks()
  }
})
