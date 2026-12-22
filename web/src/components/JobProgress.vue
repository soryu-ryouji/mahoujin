<script setup lang="ts">
import { computed } from 'vue'
import type { JobProgress } from '../types'
import { formatDate } from '../utils/format'

const props = defineProps<{ progress: JobProgress; detailed?: boolean }>()
const label = computed(() => {
  const p = props.progress
  switch (p.stage) {
    case 'submitting': return '正在提交任务'
    case 'waiting': return '已接单，等待生成结果'
    case 'saving': return '正在回传并保存产物'
    case 'executing': return ['当前节点', p.node && `#${p.node}`, p.nodeType].filter(Boolean).join(' ')
    default: return '生成中'
  }
})
const percent = computed(() => {
  const { stage, value, max } = props.progress
  return stage === 'executing' && max > 0 && value >= 0 && value <= max
    ? Math.floor(100 * value / max) : null
})
</script>

<template>
  <div class="job-progress" :class="{ 'job-progress--detail': detailed }">
    <div class="job-progress__caption">
      <span :title="label">{{ label }}</span>
      <strong v-if="percent !== null">{{ progress.value }} / {{ progress.max }} · {{ percent }}%</strong>
    </div>
    <div v-if="percent !== null" class="progress" role="progressbar" :aria-label="`${label}进度`" :aria-valuenow="percent">
      <span :key="progress.node" class="progress__bar" :style="{ width: `${percent}%` }" />
    </div>
    <small v-if="detailed">进度更新于 {{ formatDate(progress.updatedAt, true) }}<template v-if="percent !== null"> · 百分比仅表示当前节点的进度</template></small>
  </div>
</template>

<style scoped>
.job-progress { width: 100%; min-width: 0; color: var(--muted); font-size: 11px; text-align: left; }
.job-progress__caption { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; }
.job-progress__caption span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.job-progress__caption strong { flex: none; color: var(--accent-strong); font-variant-numeric: tabular-nums; }
.progress { margin: 5px 0 0; }
.progress__bar { transition: width .25s ease; }
.job-progress--detail { padding: 12px; border-radius: 8px; background: var(--surface-2); font-size: 12px; }
.job-progress--detail .progress { height: 6px; margin-top: 8px; }
.job-progress--detail small { display: block; margin-top: 6px; color: var(--muted); }
</style>
