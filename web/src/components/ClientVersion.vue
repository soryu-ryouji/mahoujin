<script setup lang="ts">
import { computed } from 'vue'
import type { ClientSoftware } from '../types'

const props = defineProps<{ software: ClientSoftware; latest?: string; online: boolean }>()
const warning = computed(() => ['failed', 'rolled_back'].includes(props.software.state))
const label = computed(() => {
  const { software: s, latest, online } = props
  if (!online) return '离线'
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
      <span>{{ software.platform }} <strong>v{{ software.version }}</strong></span>
      <span v-if="latest">最新 v{{ latest }}</span>
      <span class="state" :class="{ warning: online && warning }">{{ label }}</span>
    </div>
    <div v-if="online && software.state === 'downloading'" class="progress" role="progressbar" aria-label="更新下载进度" :aria-valuenow="software.progress ?? 0">
      <span class="progress__bar" :style="{ width: (software.progress ?? 0) + '%', background: 'var(--accent)' }" />
    </div>
    <div v-if="online && software.message" class="warning">{{ software.message }}</div>
  </div>
</template>

<style scoped>
.client-version { display: grid; gap: 6px; padding: 9px 15px; font-size: 11px; color: var(--muted); border-bottom: 1px solid var(--border-soft); overflow-wrap: anywhere; }
.version-row { display: flex; gap: 4px 12px; align-items: center; flex-wrap: wrap; }
strong { color: var(--text); font-weight: 600; margin-left: 4px; }
.state { margin-left: auto; color: var(--text-2); }
.warning { color: var(--red); }
</style>
