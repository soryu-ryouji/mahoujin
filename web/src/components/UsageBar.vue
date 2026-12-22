<script setup lang="ts">
import { computed } from 'vue'
import { formatBytes } from '../utils/format'

const props = defineProps<{
  label: string
  value: number | null
  /** For memory meters both value and total are bytes; otherwise value is a percent. */
  total?: number
}>()

const percent = computed(() => {
  const { value, total } = props
  if (value === null || !Number.isFinite(value)) return null
  if (total !== undefined && (!Number.isFinite(total) || total <= 0)) return null
  return Math.min(100, Math.max(0, total === undefined ? value : value / total * 100))
})
const capacity = computed(() => props.total !== undefined && props.value !== null && percent.value !== null
  ? `${formatBytes(props.value)} / ${formatBytes(props.total)}` : '')
const tone = computed(() => {
  if (percent.value === null) return 'unknown'
  if (percent.value >= 85) return 'hot'
  if (percent.value >= 60) return 'warn'
  return 'ok'
})
</script>

<template>
  <div class="meter">
    <div class="meter__heading">
      <span>{{ label }} <small v-if="capacity">{{ capacity }}</small></span>
      <strong>{{ percent === null ? '—' : `${Math.round(percent)}%` }}</strong>
    </div>
    <div class="progress usage-bar" :class="`usage-bar--${tone}`" role="progressbar"
      :aria-label="label" aria-valuemin="0" aria-valuemax="100"
      :aria-valuenow="percent === null ? undefined : Math.round(percent)">
      <span v-if="percent !== null" class="progress__bar" :style="{ width: `${percent}%` }" />
    </div>
  </div>
</template>

<style scoped>
.meter { min-width: 0; font-variant-numeric: tabular-nums; }
.meter__heading { display: flex; align-items: baseline; justify-content: space-between; gap: 6px; margin-bottom: 6px; color: var(--text-2); font-size: 12px; }
small { display: inline-block; margin-left: 3px; color: var(--muted); font-size: 11px; }
strong { font-size: 16px; line-height: 1.3; color: var(--text); font-weight: 600; }
</style>
