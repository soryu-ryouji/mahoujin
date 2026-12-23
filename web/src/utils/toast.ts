import { readonly, ref } from 'vue'

export type ToastTone = 'success' | 'error' | 'info'

export interface ToastItem {
  id: number
  message: string
  tone: ToastTone
}

const toasts = ref<ToastItem[]>([])
let sequence = 0

export function useToasts() {
  function push(message: string, tone: ToastTone = 'info') {
    const id = ++sequence
    toasts.value.push({ id, message, tone })
    window.setTimeout(() => dismiss(id), tone === 'error' ? 6000 : 3500)
  }

  function dismiss(id: number) {
    toasts.value = toasts.value.filter((toast) => toast.id !== id)
  }

  function clear() {
    toasts.value = []
  }

  return { toasts: readonly(toasts), push, dismiss, clear }
}
