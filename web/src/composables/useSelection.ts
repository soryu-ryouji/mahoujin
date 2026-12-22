import { computed, ref, watch } from 'vue'

// Select a snapshot of the eligible IDs, not a live "all" flag. Polling may
// retire an item but must never silently select newly completed work.
export function useSelection<T extends { id: string }>(source: () => T[]) {
  const ids = ref(new Set<string>())
  const available = computed(source)
  const selected = computed(() => available.value.filter(item => ids.value.has(item.id)))
  const all = computed({
    get: () => !!available.value.length && selected.value.length === available.value.length,
    set: (checked: boolean) => { ids.value = new Set(checked ? available.value.map(item => item.id) : []) },
  })
  watch(available, () => {
    if (ids.value.size !== selected.value.length) ids.value = new Set(selected.value.map(item => item.id))
  })
  return { ids, selected, all, available }
}
