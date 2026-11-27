<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  value: number | null
  title?: string
}>()

const percent = computed(() => {
  if (props.value === null || Number.isNaN(props.value)) return null
  return Math.min(100, Math.max(0, props.value))
})

// 占用越高越危险：60% 以下正常，85% 以上告警。
const tone = computed(() => {
  if (percent.value === null) return 'unknown'
  if (percent.value >= 85) return 'hot'
  if (percent.value >= 60) return 'warn'
  return 'ok'
})
</script>

<template>
  <div
    class="progress usage-bar"
    :class="`usage-bar--${tone}`"
    :title="title"
    role="progressbar"
    aria-valuemin="0"
    aria-valuemax="100"
    :aria-valuenow="percent === null ? undefined : Math.round(percent)"
  >
    <span v-if="percent !== null" class="progress__bar" :style="{ width: `${percent}%` }" />
  </div>
</template>
