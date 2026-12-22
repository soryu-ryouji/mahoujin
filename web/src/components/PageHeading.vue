<script setup lang="ts">
import { RefreshCw } from 'lucide-vue-next'
import { formatTime } from '../utils/format'

defineProps<{
  title: string
  count?: string
  updatedAt?: Date
  loading: boolean
}>()
defineEmits<{ refresh: [] }>()
</script>

<template>
  <header class="page-heading">
    <div class="page-heading__title">
      <h1>{{ title }}</h1>
      <span v-if="count" class="page-heading__count">{{ count }}</span>
    </div>
    <div class="page-heading__actions">
      <time v-if="updatedAt" :datetime="updatedAt.toISOString()" :title="updatedAt.toLocaleString('zh-CN')">
        更新于 {{ formatTime(updatedAt) }}
      </time>
      <button type="button" class="icon-button" :aria-label="`刷新${title}`" title="立即刷新" :disabled="loading" @click="$emit('refresh')">
        <RefreshCw :size="16" :class="{ spin: loading }" />
      </button>
      <slot />
    </div>
  </header>
</template>

<style scoped>
.page-heading, .page-heading__title, .page-heading__actions { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.page-heading { justify-content: space-between; }
.page-heading__actions { margin-left: auto; }
h1 { font-size: 22px; line-height: 1.4; font-weight: 650; letter-spacing: -.4px; }
.page-heading__count, time { font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }
time { margin-right: 2px; }
.icon-button { width: 36px; height: 36px; color: var(--text-2); border-color: var(--border-strong); }
@media (max-width: 640px) {
  h1 { font-size: 19px; }
  .page-heading__title { flex-direction: column; align-items: flex-start; gap: 1px; }
  .page-heading__actions { gap: 6px; }
  time { display: none; }
}
</style>
