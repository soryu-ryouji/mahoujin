<script setup lang="ts">
import { computed } from 'vue'
import { jobStatusLabels, nodeHealthLabels } from '../utils/format'
import type { JobStatus, NodeHealth } from '../types'

type BadgeStatus = JobStatus | NodeHealth | 'busy' | 'idle' | 'enabled' | 'disabled' | 'blocked'

const props = defineProps<{
  status: BadgeStatus
  label?: string
}>()

const labels: Record<BadgeStatus, string> = {
  ...jobStatusLabels,
  ...nodeHealthLabels,
  busy: '占用中',
  blocked: '主机锁定',
  idle: '空闲',
  enabled: '已启用',
  disabled: '已停用',
}

const text = computed(() => props.label ?? labels[props.status])
</script>

<template>
  <span class="status-badge" :class="`status-badge--${status}`">
    <span class="status-badge__dot" aria-hidden="true" />{{ text }}
  </span>
</template>
