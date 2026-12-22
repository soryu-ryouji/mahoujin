<script setup lang="ts">
import { computed } from 'vue'
import { Box, CircleCheck } from 'lucide-vue-next'
import type { ClientSoftware } from '../types'

const props = defineProps<{ software: ClientSoftware; latest?: string; online: boolean }>()
const warning = computed(() => ['failed', 'rolled_back'].includes(props.software.state))
const label = computed(() => {
  const { software: s, latest } = props
  switch (s.state) {
    case 'disabled': return '自动更新已关闭'
    case 'downloading': return `下载中 ${s.progress ?? 0}%`
    case 'draining': return '已暂停接单，等待空闲'
    case 'verifying': return '正在验证新版'
    case 'failed': return '更新失败'
    case 'rolled_back': return `已回滚${s.target ? ' · v' + s.target : ''}`
    default:
      if (!latest) return '暂无发布'
      if (s.version === latest) return '已是最新'
      return latest.localeCompare(s.version, 'en', { numeric: true }) > 0 ? '等待更新' : '本机版本较新'
  }
})
</script>

<template>
  <div class="client-version">
    <div class="version-row">
      <span class="platform"><Box :size="14" />{{ software.platform }} <strong>v{{ software.version }}</strong></span>
      <span v-if="latest && latest !== software.version">最新 v{{ latest }}</span>
      <span v-if="online" class="state" :class="{ warning }">
        <CircleCheck v-if="software.state === 'idle' && latest === software.version" :size="14" />{{ label }}
      </span>
    </div>
    <div v-if="online && software.state === 'downloading'" class="progress" role="progressbar" aria-label="更新下载进度" :aria-valuenow="software.progress ?? 0">
      <span class="progress__bar" :style="{ width: (software.progress ?? 0) + '%', background: 'var(--accent)' }" />
    </div>
    <div v-if="online && software.message" class="warning">{{ software.message }}</div>
  </div>
</template>

<style scoped>
.client-version { display: grid; gap: 6px; margin-top: auto; padding: 11px var(--card-padding, 16px); font-size: 12px; color: var(--muted); background: var(--surface-hover); border-top: 1px solid var(--border-soft); overflow-wrap: anywhere; }
.version-row { display: flex; gap: 4px 12px; align-items: center; flex-wrap: wrap; }
.platform, .state { display: inline-flex; align-items: center; gap: 6px; }
strong { color: var(--text-2); font-weight: 500; }
.state { margin-left: auto; }
.state svg { color: var(--green); }
.warning { color: var(--red); }
@container (max-width: 510px) {
  .client-version { padding-inline: 14px; }
}
</style>
