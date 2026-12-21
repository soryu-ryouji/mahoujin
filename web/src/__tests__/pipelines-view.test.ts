import { createPinia } from 'pinia'
import { createApp, nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { pipelinesApi } from '../api'
import type { Pipeline } from '../types'
import PipelinesView from '../views/PipelinesView.vue'

const workflow = { '20': { class_type: 'SaveAudioAdvanced', inputs: { format: 'mp3' } } }
const audio: Pipeline = {
  name: 'sfx', provider: 'comfyui', kind: 'audio', config: { workflow }, description: '',
  createdAt: '2026-01-01T00:00:00Z', updatedAt: '2026-01-01T00:00:00Z',
}

async function openForm(pipeline?: Pipeline) {
  vi.spyOn(pipelinesApi, 'list').mockResolvedValue(pipeline ? [pipeline] : [])
  const container = document.createElement('div')
  document.body.appendChild(container)
  const app = createApp(PipelinesView).use(createPinia())
  app.mount(container)
  await vi.waitFor(() => expect(container.querySelector('.loading-state')).toBeNull())
  await nextTick()
  const selector = pipeline ? 'button[aria-label="编辑管线"]' : '.filter-bar button'
  container.querySelector<HTMLButtonElement>(selector)!.click()
  await nextTick()
  const form = document.querySelector<HTMLFormElement>('#pipeline-form')!
  const [kind, provider] = form.querySelectorAll('select')
  return { form, kind, provider, unmount: () => { app.unmount(); container.remove() } }
}

function change(field: HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement, value: string) {
  field.value = value
  field.dispatchEvent(new Event(field instanceof HTMLSelectElement ? 'change' : 'input'))
}

afterEach(() => vi.restoreAllMocks())

describe('audio pipeline form', () => {
  it('creates ComfyUI audio pipelines and restricts YuE2 to audio', async () => {
    const create = vi.spyOn(pipelinesApi, 'create').mockResolvedValue(audio)
    const { form, kind, provider, unmount } = await openForm()
    try {
      change(provider, 'yue2')
      await nextTick()
      expect(kind.value).toBe('audio')
      expect(kind.disabled).toBe(true)
      change(provider, 'comfyui')
      await nextTick()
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
    const { form, kind, provider, unmount } = await openForm({ ...audio, config })
    try {
      expect(form.textContent).toContain('下次同步可能覆盖')
      expect(kind.disabled && provider.disabled).toBe(true)
      change(form.querySelector<HTMLInputElement>('.field--full input')!, 'updated')
      form.requestSubmit()
      expect(update).toHaveBeenCalledWith('sfx', { kind: 'audio', provider: 'comfyui', description: 'updated', config })
    } finally {
      unmount()
    }
  })
})
