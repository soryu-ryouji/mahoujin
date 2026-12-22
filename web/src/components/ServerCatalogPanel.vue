<script setup lang="ts">
import { computed, ref } from 'vue'
import { Search } from 'lucide-vue-next'
import type { ServerCatalog } from '../types'
import { errorMessage, formatBytes } from '../utils/format'
import { clientsApi } from '../api'

const props = defineProps<{ catalog: ServerCatalog }>()
const emit = defineEmits<{ refresh: [] }>()
const query = ref('')
const caching = ref(false)
const error = ref('')
async function cache(id: string) {
  caching.value = true
  error.value = ''
  try {
    await clientsApi.cache([id])
    emit('refresh')
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    caching.value = false
  }
}
const packages = computed(() => {
  const { pipelineAliases, uncached = [] } = props.catalog
  const offers = [...props.catalog.offers, ...uncached]
  const names = new Map(offers.map(pack => [pack.id, pack.name]))
  const keyword = query.value.trim().toLowerCase()
  return offers.map(pack => {
    const dependencies = (pack.dependsOn ?? []).map(id => names.get(id) ?? '等待缓存')
    const pipelines = pack.pipelines.map(p => pipelineAliases?.[p.sha256] || p.path)
    const files = pack.files ?? []
    const size = files.reduce((sum, f) => sum + f.size, 0)
    const label = pipelines.length ? '管线' : files.length ? '资源' : '组合'
    return { pack, dependencies, pipelines, files, size, label, cold: uncached.includes(pack) }
  }).filter(({ pack, dependencies, pipelines, files }) =>
    [pack.name, pack.version, ...dependencies, ...pipelines, ...pack.pipelines.map(p => p.path), ...files.map(f => f.path)]
      .some(value => value.toLowerCase().includes(keyword)))
})
</script>

<template>
  <div class="catalog">
    <details v-if="catalog.profile" class="profile">
      <summary>执行配置 · {{ catalog.profile.name }}</summary>
      <dl>
        <dt>运行环境</dt><dd>{{ catalog.profile.provider }} · 端口 {{ catalog.profile.port }}</dd>
        <dt>任务类型</dt><dd>{{ catalog.profile.kinds.join(' / ') }}</dd>
        <dt>文件上传</dt><dd>{{ catalog.profile.allowFileUpload ? '允许' : '禁止' }}</dd>
      </dl>
    </details>
    <details v-if="catalog.pending?.length" class="pending">
      <summary>待就绪 · {{ catalog.pending.length }}</summary>
      <p v-for="info in catalog.pending" :key="info">{{ info }}</p>
    </details>
    <div class="catalog-tools">
      <strong>已就绪 · {{ catalog.offers.length }}<template v-if="catalog.uncached?.length"> · 按需缓存 {{ catalog.uncached.length }}</template></strong>
      <div class="search-input">
        <Search :size="15" />
        <input v-model="query" type="search" aria-label="搜索服务器资源" placeholder="搜索资源包、管线或文件" />
      </div>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="!packages.length" class="empty">{{ query.trim() ? '没有匹配的资源' : '暂无可部署的资源包' }}</p>
    <details v-for="{ pack, dependencies, pipelines, files, size, label, cold } in packages" :key="pack.id" class="catalog-pack">
      <summary>
        <span class="tag tag--accent">{{ label }}</span>
        <span class="name">{{ pack.name }} <small>v{{ pack.version }}</small></span>
        <small v-if="cold">按需缓存</small>
        <small v-else-if="size">{{ formatBytes(size) }}</small>
      </summary>
      <button v-if="cold" class="button button--secondary button--small" :disabled="caching" @click="cache(pack.id)">预缓存此包及依赖</button>
      <p v-if="pipelines.length">{{ pipelines.join('、') }}</p>
      <p v-if="dependencies.length">依赖：{{ dependencies.join('、') }}</p>
      <p v-for="file in files" :key="file.path" class="file"><span>{{ file.path }}</span><small v-if="file.size">{{ formatBytes(file.size) }}</small></p>
    </details>
  </div>
</template>

<style scoped>
.catalog { color: var(--text-2); font-size: 13px; overflow-wrap: anywhere; }
.profile, .pending { padding: 0 12px; border-radius: 8px; background: var(--surface-2); }
.pending { margin-top: 8px; color: var(--amber); background: var(--amber-soft); }
summary { padding: 12px 0; cursor: pointer; font-weight: 500; }
dl { margin: 0; display: grid; grid-template-columns: auto 1fr; gap: 6px 18px; padding: 0 0 12px; }
dd { margin: 0; }
dt, small, .empty, .catalog-pack p { color: var(--muted); }
.catalog-tools, .catalog-pack summary, .file { display: flex; align-items: center; gap: 10px; }
.catalog-tools { justify-content: space-between; margin: 18px 0 10px; }
.search-input { min-width: 0; width: min(68%, 260px); }
.catalog-pack { border-top: 1px solid var(--border-soft); }
.catalog-pack summary { list-style: none; }
.catalog-pack summary::-webkit-details-marker { display: none; }
.catalog-pack summary::after { content: ''; width: 6px; height: 6px; border-right: 1.5px solid var(--muted); border-bottom: 1.5px solid var(--muted); transform: rotate(45deg); margin: 0 4px 3px; flex-shrink: 0; }
.catalog-pack[open] summary::after { transform: rotate(225deg); margin-bottom: -3px; }
.name { flex: 1; min-width: 0; }
small { font-size: 11px; white-space: nowrap; font-weight: 400; }
.file { justify-content: space-between; }
p { font-size: 12px; padding-bottom: 10px; }
</style>
