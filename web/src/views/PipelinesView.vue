<script setup lang="ts">
import { computed, ref } from 'vue'
import { BookOpen, Search, Workflow } from 'lucide-vue-next'
import AppModal from '../components/AppModal.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import LoadingState from '../components/LoadingState.vue'
import PageHeading from '../components/PageHeading.vue'
import PageSearch from '../components/PageSearch.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { useResourcePolling } from '../composables/useResourcePolling'
import { usePipelinesStore } from '../stores/pipelines'
import { useAuthStore } from '../stores/auth'
import { formatDate, kindLabels, providerLabels } from '../utils/format'
import { pipelineStatus } from '../utils/resourceStatus'

const pipelines = usePipelinesStore()
const auth = useAuthStore()
const search = ref('')
const kind = ref('')
const selected = ref('')
const kinds = computed(() => [...new Set(pipelines.items.map(p => p.kind))])
const rows = computed(() => pipelines.items.map(pipeline => ({
  pipeline, ...pipelineStatus(pipelines.error ? undefined : pipeline),
})))
const current = computed(() => rows.value.find(r => r.pipeline.name === selected.value))
const filtered = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return rows.value.filter(({ pipeline: p, detail }) =>
    (!kind.value || p.kind === kind.value) &&
    [p.alias ?? '', p.name, p.description, p.provider, detail].some(value => value.toLowerCase().includes(keyword)))
})
const refresh = useResourcePolling(pipelines.load)
</script>

<template>
  <div class="pipelines-page page">
    <PageHeading title="管线目录" :count="pipelines.loaded ? `${filtered.length} 条管线` : undefined"
      :loading="pipelines.loading" :updated-at="pipelines.updatedAt" @refresh="refresh()" />
    <div class="filter-bar">
      <select v-model="kind" class="select select--compact" aria-label="按生成类型筛选">
        <option value="">全部类型</option>
        <option v-for="item in kinds" :key="item" :value="item">{{ kindLabels[item] ?? item }}</option>
      </select>
      <PageSearch v-model="search" label="搜索管线" placeholder="搜索管线、别名、说明、客户端或资源…" />
    </div>
    <section class="panel">
      <ErrorState v-if="pipelines.error" :message="pipelines.error" @retry="refresh()" />
      <LoadingState v-if="pipelines.loading && !pipelines.loaded" label="正在读取中心管线目录…" />
      <div v-else-if="filtered.length" class="responsive-table-wrap">
        <table class="data-table responsive-table pipeline-table">
          <thead><tr><th>管线 / 使用说明</th><th>类型</th><th>执行资源</th><th>版本</th><th>更新时间</th><th class="align-right">详情</th></tr></thead>
          <tbody>
            <tr v-for="{ pipeline, status, label, name, detail } in filtered" :key="pipeline.name" :class="{ 'pipeline-unavailable': status === 'disabled' }">
              <td data-label="管线"><div class="pipeline-name"><strong :class="{ 'pipeline-alias': pipeline.alias }">{{ pipeline.alias || pipeline.name }}</strong><code v-if="pipeline.alias">{{ pipeline.name }}</code><span :title="pipeline.description">{{ pipeline.description }}</span></div></td>
              <td data-label="类型"><div class="pipeline-meta"><span class="tag tag--accent">{{ kindLabels[pipeline.kind] ?? pipeline.kind }}</span><span class="tag">{{ providerLabels[pipeline.provider] ?? pipeline.provider }}</span></div></td>
              <td data-label="执行资源"><div class="pipeline-resources" :title="detail">
                <StatusBadge :status="status" :label="label" />
                <span v-if="name" class="table-subline">{{ name }}</span>
              </div></td>
              <td data-label="版本"><code :title="pipeline.revision">{{ pipeline.revision.slice(0, 10) }}</code></td>
              <td data-label="更新时间">{{ formatDate(pipeline.updatedAt) }}</td>
              <td data-label="详情" class="align-right"><button class="text-button" aria-haspopup="dialog" @click="selected = pipeline.name"><BookOpen :size="15" />使用说明</button></td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState v-else-if="pipelines.items.length" title="没有匹配的管线" description="尝试调整搜索关键词或生成类型。" :icon="Search"><button class="button button--secondary button--small" @click="search = ''; kind = ''">清除筛选</button></EmptyState>
      <EmptyState v-else-if="!pipelines.error" title="暂无已确认管线" :description="auth.isAdmin ? '请在 Server 的 runtime.toml 声明管线，再到「客户端」为在线 Client 分配并等待验证。' : '请联系管理员分配管线，或稍后刷新。'" :icon="Workflow" />
    </section>

    <AppModal :open="!!current" :title="current ? (current.pipeline.alias || current.pipeline.name) : '使用说明'" :description="current?.pipeline.alias ? current.pipeline.name : undefined" @close="selected = ''">
      <div v-if="current" class="node-details pipeline-details">
        <section class="detail-section"><h3>使用说明</h3><p>{{ current.pipeline.description }}</p></section>
        <section class="detail-section"><h3>执行资源</h3><p>{{ current.detail || current.label }}</p></section>
        <section class="detail-section"><h3>输入参数</h3>
          <pre v-if="current.pipeline.inputSchema">{{ JSON.stringify(current.pipeline.inputSchema, null, 2) }}</pre>
          <p v-else>此管线未声明输入约束</p>
        </section>
        <section class="detail-section"><h3>产物</h3><p>{{ current.pipeline.outputs?.map(o => o.mediaType).join('、') || '由执行后端决定' }}</p></section>
        <section class="detail-section"><h3>调用版本</h3><code>{{ current.pipeline.revision }}</code></section>
      </div>
    </AppModal>
  </div>
</template>

<style scoped>
.pipeline-details { overflow-wrap: anywhere; }
.pipeline-details p, .pipeline-details pre { white-space: pre-wrap; margin: 6px 0 0; }
.pipeline-details pre { background: var(--surface-2); padding: 12px; border-radius: 6px; }
</style>
