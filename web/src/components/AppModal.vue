<script lang="ts">
// A confirmation can open on top of the job detail. Escape must only close
// the topmost dialog, and scrolling stays locked until both have closed.
const openModals: symbol[] = []
</script>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { X } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    description?: string
    width?: 'small' | 'medium' | 'large'
  }>(),
  { width: 'medium' },
)
const emit = defineEmits<{ close: [] }>()
const closeButton = ref<HTMLButtonElement | null>(null)
const modalId = Symbol('modal')
let opener: HTMLElement | null = null

function removeFromStack() {
  const wasTop = openModals.at(-1) === modalId
  const index = openModals.indexOf(modalId)
  if (index >= 0) openModals.splice(index, 1)
  if (!openModals.length) document.body.classList.remove('modal-open')
  if (wasTop && opener?.isConnected) opener.focus({ preventScroll: true })
  opener = null
}

function close() {
  emit('close')
}

function onKeydown(event: KeyboardEvent) {
  if (!props.open || openModals.at(-1) !== modalId) return
  if (event.key === 'Escape') close()
  if (event.key !== 'Tab' || event.defaultPrevented) return
  const dialog = closeButton.value?.closest('[role="dialog"]')
  if (!dialog) return
  const controls = [...dialog.querySelectorAll<HTMLElement>(
    'a[href], button:enabled, input:enabled, select:enabled, textarea:enabled, summary, [tabindex="0"], audio[controls], video[controls]',
  )].filter(el => el.getClientRects().length)
  const first = controls[0]
  const last = controls.at(-1)
  if (!first || !last) return
  if (!dialog.contains(document.activeElement) || document.activeElement === (event.shiftKey ? first : last)) {
    event.preventDefault()
    const next = event.shiftKey ? last : first
    next.focus()
  }
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
      if (!openModals.includes(modalId)) openModals.push(modalId)
      document.addEventListener('keydown', onKeydown)
      document.body.classList.add('modal-open')
      await nextTick()
      if (props.open) closeButton.value?.focus()
    } else {
      document.removeEventListener('keydown', onKeydown)
      removeFromStack()
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKeydown)
  removeFromStack()
})
</script>

<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="open" class="modal-backdrop" @mousedown.self="close">
        <section
          class="modal"
          :class="`modal--${width}`"
          role="dialog"
          aria-modal="true"
          :aria-label="title"
        >
          <header class="modal__header">
            <div>
              <h2>{{ title }}</h2>
              <p v-if="description">{{ description }}</p>
            </div>
            <button ref="closeButton" class="icon-button" type="button" aria-label="关闭对话框" @click="close">
              <X :size="20" />
            </button>
          </header>
          <div class="modal__body"><slot /></div>
          <footer v-if="$slots.footer" class="modal__footer"><slot name="footer" /></footer>
        </section>
      </div>
    </Transition>
  </Teleport>
</template>
