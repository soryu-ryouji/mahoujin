import { createApp, nextTick } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import JsonEditor from '../components/JsonEditor.vue'

function mountEditor(modelValue: string) {
  const container = document.createElement('div')
  document.body.appendChild(container)
  const onValid = vi.fn()
  const onParsed = vi.fn()
  const onInput = vi.fn()
  const app = createApp(JsonEditor, {
    modelValue,
    'onUpdate:valid': onValid,
    'onUpdate:parsed': onParsed,
    'onUpdate:modelValue': onInput,
  })
  app.mount(container)
  return {
    container,
    onValid,
    onParsed,
    onInput,
    unmount: () => { app.unmount(); container.remove() },
  }
}

describe('JsonEditor', () => {
  it('accepts JSON objects and emits edits and parsed values', async () => {
    const editor = mountEditor('{"width":1024}')
    await nextTick()

    expect(editor.onValid).toHaveBeenLastCalledWith(true)
    expect(editor.onParsed).toHaveBeenLastCalledWith({ width: 1024 })
    expect(editor.container.querySelector('.json-editor__validation')?.textContent).toContain('JSON 格式有效')

    const textarea = editor.container.querySelector('textarea')!
    textarea.value = '{"width":2048}'
    textarea.dispatchEvent(new Event('input'))
    expect(editor.onInput).toHaveBeenLastCalledWith('{"width":2048}')
    editor.unmount()
  })

  it('rejects arrays even though they are valid JSON', async () => {
    const editor = mountEditor('[1, 2, 3]')
    await nextTick()

    expect(editor.onValid).toHaveBeenLastCalledWith(false)
    expect(editor.container.querySelector('.json-editor__validation')?.textContent).toContain('顶层值必须是 JSON 对象')
    editor.unmount()
  })

  it('reports malformed JSON and disables formatting', async () => {
    const editor = mountEditor('{"prompt": }')
    await nextTick()

    expect(editor.onValid).toHaveBeenLastCalledWith(false)
    expect(editor.container.querySelector('.json-editor__validation')?.getAttribute('aria-live')).toBe('polite')
    expect(editor.container.querySelector('button')?.hasAttribute('disabled')).toBe(true)
    editor.unmount()
  })
})
