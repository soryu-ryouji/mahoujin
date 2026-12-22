<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { Search, X } from 'lucide-vue-next'

defineProps<{ label: string; placeholder: string }>()
const query = defineModel<string>({ required: true })
const input = ref<HTMLInputElement>()

function focusSearch(event: KeyboardEvent) {
  if (event.key !== '/' || event.defaultPrevented || event.isComposing || event.ctrlKey || event.metaKey || event.altKey) return
  if (document.body.classList.contains('modal-open')) return
  const target = event.target
  if (target instanceof HTMLElement && (target.isContentEditable || target.closest('input, textarea, select, [role="dialog"]'))) return
  event.preventDefault()
  input.value?.focus()
  input.value?.select()
}

onMounted(() => document.addEventListener('keydown', focusSearch))
onBeforeUnmount(() => document.removeEventListener('keydown', focusSearch))
</script>

<template>
  <div class="search-input page-search">
    <Search :size="16" />
    <input ref="input" v-model="query" type="search" :placeholder="placeholder" :aria-label="label" aria-keyshortcuts="/" />
    <button v-if="query" type="button" aria-label="清除搜索" @click="query = ''; input?.focus()"><X :size="15" /></button>
    <kbd v-else aria-hidden="true">/</kbd>
  </div>
</template>

<style scoped>
.page-search { padding-right: 8px; }
input::-webkit-search-cancel-button { display: none; }
kbd { width: 20px; text-align: center; line-height: 19px; font-size: 12px; border: 1px solid var(--border); border-radius: 5px; background: var(--surface-2); color: var(--muted); }
button { display: grid; place-items: center; padding: 0; width: 28px; height: 28px; margin-right: -4px; border: 0; border-radius: 6px; background: transparent; color: var(--muted); }
button:hover { color: var(--text); background: var(--surface-2); }
@media (pointer: coarse), (max-width: 560px) { kbd { display: none; } }
</style>
