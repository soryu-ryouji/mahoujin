<script setup lang="ts">
import { computed } from 'vue'
import { formatDuration } from '../utils/format'

const props = defineProps<{ current: number; duration: number }>()
const emit = defineEmits<{ seek: [seconds: number] }>()

const progress = computed(() => (props.duration > 0 ? Math.min(100, Math.max(0, (props.current / props.duration) * 100)) : 0))

function seek(event: Event) {
  const value = Number((event.target as HTMLInputElement).value)
  if (Number.isFinite(value)) emit('seek', value)
}
</script>

<template>
  <div class="audio-progress">
    <input
      class="audio-progress__range"
      type="range"
      min="0"
      :max="duration || 0"
      step="0.1"
      :value="current"
      :style="{ '--played': `${progress}%` }"
      :disabled="!duration"
      aria-label="播放进度"
      @input="seek"
    />
    <span class="audio-progress__time">{{ formatDuration(current) }} / {{ formatDuration(duration) }}</span>
  </div>
</template>
