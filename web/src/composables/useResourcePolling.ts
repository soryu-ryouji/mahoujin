import { onBeforeUnmount, onMounted } from 'vue'

export function useResourcePolling(load: (silent: boolean) => Promise<unknown>) {
  let timer: number
  let pending = false
  async function refresh(silent = false) {
    if (pending) return
    pending = true
    try {
      await load(silent)
    } finally {
      pending = false
    }
  }
  onMounted(() => {
    void refresh()
    timer = window.setInterval(() => void refresh(true), 10000)
  })
  onBeforeUnmount(() => window.clearInterval(timer))
  return refresh
}
