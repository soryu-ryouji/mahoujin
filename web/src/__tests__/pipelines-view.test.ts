import { createPinia } from 'pinia'
import { createApp, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { pipelinesApi } from '../api'
import type { Pipeline } from '../types'
import PipelinesView from '../views/PipelinesView.vue'

const workflow = { '20': { class_type: 'SaveAudioAdvanced', inputs: { format: 'mp3' } } }
const audio: Pipeline = {
  revision: 'abc123', name: 'sfx', provider: 'comfyui', kind: 'audio', config: { workflow }, description: '',
  createdAt: '2026-01-01T00:00:00Z', updatedAt: '2026-01-01T00:00:00Z',
}

async function mountView(pipeline?: Pipeline, pool = false) {
  vi.spyOn(pipelinesApi, 'providers').mockResolvedValue([{ id: 'comfyui', label: 'ComfyUI', kinds: ['image','audio','3d'], target: 'host', fileUpload: true, discovery: true, workflowWrite: true },
    ...(pool ? [{ id: 'http-job', label: 'HTTP Job', target: 'slots' as const, kinds: ['audio'], fileUpload: true, discovery: false, workflowWrite: false, example: { model: 'tts' } }] : []),
  ])
  vi.spyOn(pipelinesApi, 'list').mockResolvedValue(pipeline ? [pipeline] : [])
  const container = document.createElement('div')
  document.body.appendChild(container)
  const app = createApp(PipelinesView).use(createPinia())
  app.mount(container)
  await vi.waitFor(() => expect(container.querySelector('.loading-state')).toBeNull())
  await nextTick()
  return { container, unmount: () => { app.unmount(); container.remove() } }
}

async function openForm(pipeline?: Pipeline) {
  const { container, unmount } = await mountView(pipeline)
  const selector = pipeline ? 'button[aria-label="编辑管线"]' : '.filter-bar button'
  container.querySelector<HTMLButtonElement>(selector)!.click()
  await nextTick()
  const form = document.querySelector<HTMLFormElement>('#pipeline-form')!
  return { form, kind: form.querySelector('select')!, unmount }
}

function change(field: HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement, value: string) {
  field.value = value
  field.dispatchEvent(new Event(field instanceof HTMLSelectElement ? 'change' : 'input'))
}

afterEach(() => vi.restoreAllMocks())

describe('audio pipeline form', () => {
  it('keeps retired pipelines visible but read-only', async () => {
    const { container, unmount } = await mountView({ ...audio, name: 'legacy', provider: 'offline-service' })
    try {
      const row = container.querySelector('tbody tr')!
      expect(row.textContent).toContain('offline-service')
      expect(row.textContent).toContain('只读')
      expect(row.querySelector('button')).toBeNull()
    } finally {
      unmount()
    }
  })

  it('creates ComfyUI audio pipelines without a provider selector', async () => {
    const create = vi.spyOn(pipelinesApi, 'create').mockResolvedValue(audio)
    const { form, kind, unmount } = await openForm()
    try {
      expect(form.querySelectorAll('select')).toHaveLength(1)
      expect(kind.disabled).toBe(false)
      change(kind, 'audio')
      change(form.querySelector('input')!, audio.name)
      change(form.querySelector('textarea')!, JSON.stringify(audio.config))
      await nextTick()
      form.requestSubmit()
      expect(create).toHaveBeenCalledWith({ name: 'sfx', kind: 'audio', provider: 'comfyui', description: '', config: audio.config })
    } finally {
      unmount()
    }
  })

  it('warns before editing an imported pipeline and retains the source on a description-only edit', async () => {
    const config = { workflow, source: { provider: 'comfyui', nodeId: 'node-a', path: 'workflows/sfx.json' } }
    const update = vi.spyOn(pipelinesApi, 'update').mockResolvedValue({ ...audio, config, description: 'updated' })
    const { form, kind, unmount } = await openForm({ ...audio, config })
    try {
      expect(form.textContent).toContain('下次同步可能覆盖')
      expect(kind.disabled).toBe(true)
      change(form.querySelector<HTMLInputElement>('.field--full input')!, 'updated')
      form.requestSubmit()
      expect(update).toHaveBeenCalledWith('sfx', { kind: 'audio', provider: 'comfyui', description: 'updated', config })
    } finally {
      unmount()
    }
  })
})

it('uses the catalog and persists the selected backend and contract', async () => {
  const create = vi.spyOn(pipelinesApi, 'create').mockResolvedValue(audio)
  const { container, unmount } = await mountView(undefined, true)
  try {
    container.querySelector<HTMLButtonElement>('.filter-bar button')!.click()
    await nextTick()
    const form = document.querySelector<HTMLFormElement>('#pipeline-form')!
    change(form.querySelector('input')!, 'voice')
    change(form.querySelectorAll('select')[1]!, 'http-job')
    await nextTick()
    const contract = { inputSchema: { type: 'object', required: ['text'] }, outputs: [{ mediaType: 'audio/mpeg' }] }
    change(form.querySelectorAll('textarea')[1]!, JSON.stringify(contract))
    await nextTick()
    form.requestSubmit()
    expect(create).toHaveBeenCalledWith({ name: 'voice', provider: 'http-job', kind: 'audio', config: { model: 'tts' }, description: '', ...contract })
  } finally {
    unmount()
  }
})
