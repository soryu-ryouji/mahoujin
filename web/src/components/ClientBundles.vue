<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Package } from 'lucide-vue-next'
import { clientsApi } from '../api'
import type { ClientInfo, Deployment, ResourceBundle, ServerCatalog } from '../types'
import { errorMessage, formatBytes } from '../utils/format'

const props = defineProps<{ client: ClientInfo; peers: ClientInfo[]; catalog?: ServerCatalog }>()
const emit = defineEmits<{ refresh: [] }>()
const source = ref(props.client.sync?.acceptServer ? '@server' : '')
function blockedBy(m: ResourceBundle) {
  const sync = props.client.sync
  if (m.files?.some(f => f.path.startsWith('runtimes/') && f.sha256 !== sync?.runtimeSha256)) return 'runtime_sha256'
  const plugins = m.files?.filter(f => f.path.startsWith('plugins/')) ?? []
  const dirs = new Set(plugins.map(f => f.path.split('/')[1]))
  const pins = Object.keys(sync?.pluginPins ?? {}).filter(path => dirs.has(path.split('/')[1]))
  if (pins.length !== plugins.length || plugins.some(f => sync?.pluginPins?.[f.path] !== f.sha256)) return 'plugin_pins'
  return ''
}
const selected = ref<string[]>([])
const busy = ref(false)
const error = ref('')
const labels: Record<Deployment['state'], string> = {
  queued: '等待分发', checking: '比对文件', downloading: '正在下载', verifying: '校验文件和节点',
  draining: '等待任务结束', activating: '正在启用', complete: '已部署', failed: '部署失败', cancelled: '已取消',
}
const plan = computed(() => props.client.deployment)
const active = computed(() => plan.value && !['complete', 'cancelled', 'failed'].includes(plan.value.state))
const sources = computed(() => props.peers.filter(p => p.online && p.clientId !== props.client.clientId &&
  props.client.sync?.acceptFrom?.includes(p.clientId) && p.sync?.offers?.length))
const offers = computed(() => {
  if (source.value === '@server') return props.client.sync?.acceptServer ? props.catalog?.offers ?? [] : []
  if (source.value !== '*') return sources.value.find(p => p.clientId === source.value)?.sync?.offers ?? []
  const all = sources.value.flatMap(p => p.sync?.offers ?? [])
  return [...new Map(all.map(m => [m.id, m])).values()]
})
const installedOffers = computed(() => {
  const ids = new Set(props.client.sync?.installed)
  return offers.value.filter(m => ids.has(m.id))
})
const installedPipelines = computed(() => new Set(installedOffers.value.flatMap(m => m.pipelines.map(p => p.sha256))))
// Preview the exact pinned revisions. Only explicit roots go in the request;
// the Server independently expands and authorizes the complete selection.
const choices = computed(() => {
  const byId = new Map(offers.value.map(m => [m.id, m]))
  return offers.value.map(m => {
    const packs = new Map<string, ResourceBundle>()
    let reason = ''
    function include(id: string) {
      if (packs.has(id)) return
      const pack = byId.get(id)
      if (!pack) { reason = '等待依赖缓存就绪'; return }
      packs.set(id, pack)
      const key = blockedBy(pack)
      if (key && !reason) reason = `${pack.name}：请在本机核对并配置 ${key}`
      pack.dependsOn?.forEach(include)
    }
    include(m.id)
    const closure = [...packs.values()]
    const dependencies = closure.filter(pack => pack.id !== m.id)
    const pipelines = closure.flatMap(pack => pack.pipelines)
    const runtime = closure.some(pack => pack.files?.some(f => f.path.startsWith('runtimes/')))
    const description = source.value === '@server' && pipelines.length === 1
      ? props.catalog?.pipelineDescriptions?.[pipelines[0].sha256] : undefined
    return { m, dependencies, pipelines, runtime, description, reason }
  })
})
// Classify the expanded content, not sample package names: an empty wrapper
// can install a complete environment, while a model pack publishes nothing.
const groups = computed(() => {
  const all = choices.value
  if (!all.length) return []
  if (source.value !== '@server') return [{ title: '客户端资源包', items: all, open: true }]
  const fresh = all.filter(c => c.pipelines.length === 1 && c.runtime)
  const existing = all.filter(c => c.pipelines.length === 1 && !c.runtime)
  const preferFresh = fresh.some(c => !c.reason) || !existing.length
  const multi = all.filter(c => c.pipelines.length > 1)
  const files = all.filter(c => !c.pipelines.length)
  return [
    { title: '单条管线 · 含运行时', items: fresh, open: preferFresh },
    { title: '单条管线 · 使用已有环境', items: existing, open: !preferFresh },
    { title: '多管线组合', items: multi, open: !fresh.length && !existing.length },
    { title: '基础资源 · 不发布管线', items: files, open: files.length === all.length },
  ].filter(g => g.items.length)
})
const picked = computed(() => choices.value.filter(c => !c.reason && selected.value.includes(c.m.id)))
const included = computed(() => new Set(picked.value.flatMap(c => c.dependencies.map(dep => dep.id))))
function toggle(id: string) {
  selected.value = selected.value.includes(id) ? selected.value.filter(v => v !== id) : [...selected.value, id]
}
const preview = computed(() => {
  const packs = picked.value.flatMap(c => [c.m, ...c.dependencies])
  const files = new Map(packs.flatMap(m => (m.files ?? []).map(f => [f.path, f] as const)))
  const known = new Map(installedOffers.value.flatMap(m => (m.files ?? []).map(f => [f.path, f.sha256] as const)))
  let total = 0, reusable = 0
  for (const f of files.values()) {
    total += f.size
    if (known.get(f.path) === f.sha256) reusable += f.size
  }
  const dependencies = offers.value.filter(m => included.value.has(m.id)).map(m => m.name)
  return { total, reusable, dependencies }
})
watch(source, () => { selected.value = []; error.value = '' })
async function submit(cancelId?: string) {
  busy.value = true
  error.value = ''
  try {
    if (cancelId) await clientsApi.cancelDeployment(cancelId)
    else await clientsApi.deploy(source.value === '*' ? '' : source.value, props.client.clientId, picked.value.map(c => c.m.id))
    selected.value = []
    emit('refresh')
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="client-block bundles">
    <div class="client-block__title">
      <span><Package :size="13" />资源部署</span>
      <span>共享 {{ client.sync?.offers?.length ?? 0 }} · 已装 {{ client.sync?.installed?.length ?? 0 }}</span>
    </div>
    <p v-if="client.sync?.index" class="client-block__empty">{{ client.sync.index }}</p>
    <div v-if="client.sync?.offers?.length" class="tag-list">
      <span v-for="m in client.sync.offers" :key="m.id" class="tag">{{ m.name }} · {{ m.version }}</span>
    </div>
    <div v-if="plan" class="plan" aria-live="polite">
      <strong>{{ active && !client.online ? '等待客户端重新上线' : labels[plan.state] }}</strong> · {{ plan.source === '@server' ? 'Server' : plan.source }} → {{ plan.names.join('、') }}
      <progress v-if="active && plan.total" :max="plan.total" :value="plan.done" aria-label="部署进度" />
      <p>{{ formatBytes(plan.done) }} / {{ formatBytes(plan.total) }} · 已复用 {{ formatBytes(plan.reused) }}</p>
      <p v-if="plan.message">{{ plan.message }}</p>
      <button v-if="active && plan.state !== 'activating'" class="button button--secondary button--small" :disabled="busy" @click="submit(plan.id)">取消部署</button>
    </div>
    <template v-if="client.online && (client.sync?.acceptServer || client.sync?.acceptFrom?.length) && !active">
      <p v-if="!sources.length && !client.sync.acceptServer" class="client-block__empty">等待受信任的源客户端上线并完成索引</p>
      <template v-else>
        <select v-model="source" class="select" aria-label="选择资源来源" :disabled="busy">
          <option v-if="client.sync.acceptServer" value="@server">Server 目录（优先使用可信缓存）</option>
          <option v-else value="">从其他客户端部署…</option>
          <option v-if="sources.length > 1" value="*">由 Server 自动选源</option>
          <option v-for="peer in sources" :key="peer.clientId" :value="peer.clientId">{{ peer.clientId }}</option>
        </select>
        <p v-if="source === '@server' && !offers.length">等待 Server 配置并缓存资源包。</p>
        <p v-if="source === '*'">按信任顺序选择能提供全部所选版本的在线源。</p>
        <details v-for="group in groups" :key="group.title" :open="group.open">
          <summary>{{ group.title }} · {{ group.items.length }}</summary>
          <label v-for="{ m, pipelines, runtime, description, dependencies, reason } in group.items" :key="m.id">
            <input type="checkbox" :value="m.id" :checked="selected.includes(m.id) || included.has(m.id)"
              :disabled="busy || !!reason || included.has(m.id)" @change="toggle(m.id)" />
            <span>{{ m.name }} · {{ m.version }} {{ source === '*' ? m.id.slice(0, 8) : '' }}
              <b v-if="client.sync.installed?.includes(m.id)">已安装</b>
              <b v-else-if="pipelines.length === 1 && installedPipelines.has(pipelines[0].sha256)">管线已装</b>
              <small v-if="included.has(m.id)">随所选资源包自动部署</small>
              <small v-if="description" :title="description">{{ selected.includes(m.id) ? description : description.split('。')[0] }}</small>
              <small v-if="pipelines.length && (!description || selected.includes(m.id))">{{ pipelines.length > 1 && runtime ? '含运行时 · ' : '' }}{{ pipelines.map(p => p.path).join('、') }}</small>
              <small v-if="!pipelines.length">{{ m.files?.map(f => f.path).join('、') || dependencies.map(d => d.name).join('、') }}</small>
              <small v-if="m.requiredNodes?.length">验证节点：{{ m.requiredNodes.join('、') }}</small>
              <small v-if="reason" class="blocked">{{ reason }}</small>
            </span>
          </label>
        </details>
        <template v-if="picked.length">
          <p>已选：{{ picked.map(c => c.m.name).join('、') }}</p>
          <p v-if="preview.dependencies.length">自动包含：{{ preview.dependencies.join('、') }}</p>
          <p>文件合计 {{ formatBytes(preview.total) }}<template v-if="preview.reusable">，预计复用 {{ formatBytes(preview.reusable) }}</template>（不含管线 JSON）。Client 会核验并跳过相同文件，激活前暂停派单并等待在途任务结束。</p>
          <button class="button button--primary button--small" :disabled="busy" @click="submit()">部署到 {{ client.sync.resource }}</button>
        </template>
      </template>
    </template>
    <p v-if="error" role="alert">{{ error }}</p>
  </section>
</template>

<style scoped>
.bundles { font-size: 12px; overflow-wrap: anywhere; }
.plan { padding: 10px; border-radius: 8px; background: var(--surface-2); }
.plan p, small, .bundles > p { color: var(--muted); }
.plan button { margin-top: 6px; }
details { border-top: 1px solid var(--border-soft); padding-top: 6px; }
summary { cursor: pointer; font-weight: 500; color: var(--text-2); }
label { display: flex; gap: 7px; margin-top: 7px; align-items: baseline; cursor: pointer; }
label b { font-size: 10px; color: var(--accent); }
.blocked { color: var(--amber); }
small { display: block; }
progress { display: block; width: 100%; height: 6px; margin: 6px 0; accent-color: var(--accent); }
.bundles [role=alert] { color: var(--red); }
</style>
