<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Package } from 'lucide-vue-next'
import { clientsApi } from '../api'
import type { ClientInfo, Deployment, ResourceBundle, ServerCatalog } from '../types'
import { errorMessage, formatBytes } from '../utils/format'

const props = defineProps<{ client: ClientInfo; catalog: ServerCatalog }>()
const emit = defineEmits<{ refresh: [] }>()
const mode = ref<'add' | 'replace'>('add')
const confirmed = ref(false)
function blockedBy(m: ResourceBundle) {
  const code = m.files?.some(f => f.path.startsWith('runtimes/') || f.path.startsWith('plugins/'))
  if (!code || props.client.sync?.trustedCode) return ''
  return props.catalog.signsCode === false
    ? '请在 Server 资源目录设置 signing_key_file'
    : '请在执行机配置中心签名公钥 server_public_key'
}
function pipelineLabel(p: ResourceBundle['pipelines'][number]) {
  return props.catalog.pipelineAliases?.[p.sha256] || p.path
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
const offers = computed(() => props.catalog.offers)
const assigned = computed(() => Object.entries(plan.value?.assigned ?? {}))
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
      if (key && !reason) reason = `${pack.name}：${key}`
      pack.dependsOn?.forEach(include)
    }
    include(m.id)
    const closure = [...packs.values()]
    const dependencies = closure.filter(pack => pack.id !== m.id)
    const pipelines = closure.flatMap(pack => pack.pipelines)
    const runtime = closure.some(pack => pack.files?.some(f => f.path.startsWith('runtimes/')))
    const description = pipelines.length === 1
      ? props.catalog?.pipelineDescriptions?.[pipelines[0].sha256] : undefined
    return { m, dependencies, pipelines, runtime, description, reason }
  })
})
// Classify the expanded content, not sample package names: an empty wrapper
// can install a complete environment, while a model pack publishes nothing.
const groups = computed(() => {
  const all = choices.value
  if (!all.length) return []
  const fresh = all.filter(c => c.pipelines.length === 1 && c.runtime)
  const existing = all.filter(c => c.pipelines.length === 1 && !c.runtime)
  const preferFresh = fresh.some(c => !c.reason) || !existing.length
  const multi = all.filter(c => c.pipelines.length > 1)
  const files = all.filter(c => !c.pipelines.length)
  return [
    { title: '单条管线 · 含运行时', items: fresh, open: preferFresh },
    { title: '单条管线 · 使用已有环境', items: existing, open: !preferFresh },
    { title: '多管线组合', items: multi, open: !fresh.length && !existing.length },
    { title: '基础资源 · 不含管线', items: files, open: files.length === all.length },
  ].filter(g => g.items.length)
})
const picked = computed(() => choices.value.filter(c => !c.reason && selected.value.includes(c.m.id)))
const included = computed(() => new Set(picked.value.flatMap(c => c.dependencies.map(dep => dep.id))))
function toggle(id: string) {
  selected.value = selected.value.includes(id) ? selected.value.filter(v => v !== id) : [...selected.value, id]
}
const preview = computed(() => {
  const packs = picked.value.flatMap(c => [c.m, ...c.dependencies])
  const kept: string[] = [], removed: string[] = [], missing: string[] = []
  for (const [name, id] of assigned.value) {
    if (packs.some(m => m.name === name)) continue
    if (mode.value === 'replace') { removed.push(name); continue }
    const current = offers.value.find(m => m.id === id)
    if (current) { kept.push(name); packs.push(current) }
    else missing.push(name)
  }
  const files = new Map(packs.flatMap(m => (m.files ?? []).map(f => [f.path, f] as const)))
  const known = new Map(installedOffers.value.flatMap(m => (m.files ?? []).map(f => [f.path, f.sha256] as const)))
  let total = 0, reusable = 0
  for (const f of files.values()) {
    total += f.size
    if (known.get(f.path) === f.sha256) reusable += f.size
  }
  const dependencies = offers.value.filter(m => included.value.has(m.id)).map(m => m.name)
  const paths = [...files.keys()]
  const needsPython = paths.some(path => path.endsWith('.whl'))
    && !paths.some(path => path.startsWith('runtimes/')) && !props.client.sync?.externalPython
  const issue = packs.map(blockedBy).find(Boolean)
    || (needsPython ? '安装 wheel 需要同时分配便携运行时或配置本机 plugin_python。' : '')
  return { total, reusable, dependencies, kept, removed, missing, issue }
})
watch([() => props.client.clientId, () => plan.value?.id], () => {
  mode.value = 'add'
  selected.value = []
})
watch([mode, selected, () => picked.value.map(c => c.m.id).join(','), () => preview.value.removed.join(',')], () => { confirmed.value = false; error.value = '' })
async function submit(cancelId?: string) {
  if (!cancelId && (preview.value.issue || preview.value.missing.length
    || (preview.value.removed.length && !confirmed.value) || (!picked.value.length && mode.value !== 'replace'))) return
  busy.value = true
  error.value = ''
  try {
    if (cancelId) await clientsApi.cancelDeployment(cancelId)
    else await clientsApi.deploy(props.client.clientId, picked.value.map(c => c.m.id), mode.value === 'replace')
    selected.value = []
    mode.value = 'add'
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
      <span>已分配 {{ assigned.length }} · 已装 {{ client.sync?.installed?.length ?? 0 }}</span>
    </div>
    <p v-if="assigned.length">当前分配：{{ assigned.map(([name]) => name).join('、') }}</p>
    <p v-else-if="!active">尚未分配管线，上线不会自动安装。</p>
    <div v-if="plan" class="plan" aria-live="polite">
      <strong>{{ active && !client.online ? '等待客户端重新上线' : labels[plan.state] }}</strong> · {{ plan.repair ? '恢复中心分配' : 'Server' }} → {{ plan.names?.join('、') || '清空分配' }}
      <progress v-if="active && plan.total" :max="plan.total" :value="plan.done" aria-label="部署进度" />
      <p>{{ formatBytes(plan.done) }} / {{ formatBytes(plan.total) }} · 已复用 {{ formatBytes(plan.reused) }}</p>
      <p v-if="plan.message">{{ plan.message }}</p>
      <button v-if="active && plan.state !== 'activating'" class="button button--secondary button--small" :disabled="busy" @click="submit(plan.id)">取消部署</button>
    </div>
    <template v-if="client.online && client.sync && !active">
        <select v-if="assigned.length" v-model="mode" class="select" aria-label="分配方式" :disabled="busy">
          <option value="add">追加或升级（保留其他已分配包）</option>
          <option value="replace">替换分配（只保留所选包及依赖）</option>
        </select>
        <p v-if="!offers.length">等待 Server 配置并缓存资源包。</p>
        <details v-for="group in groups" :key="group.title" :open="group.open">
          <summary>{{ group.title }} · {{ group.items.length }}</summary>
          <label v-for="{ m, pipelines, runtime, description, dependencies, reason } in group.items" :key="m.id">
            <input type="checkbox" :value="m.id" :checked="selected.includes(m.id) || included.has(m.id)"
              :disabled="busy || !!reason || included.has(m.id)" @change="toggle(m.id)" />
            <span>{{ m.name }} · {{ m.version }}
              <b v-if="client.sync.installed?.includes(m.id)">已安装</b>
              <b v-else-if="pipelines.length === 1 && installedPipelines.has(pipelines[0].sha256)">管线已装</b>
              <small v-if="included.has(m.id)">随所选资源包自动部署</small>
              <small v-if="description" :title="description">{{ selected.includes(m.id) ? description : description.split('。')[0] }}</small>
              <small v-if="pipelines.length && (!description || selected.includes(m.id))">{{ pipelines.length > 1 && runtime ? '含运行时 · ' : '' }}{{ pipelines.map(pipelineLabel).join('、') }}</small>
              <small v-if="!pipelines.length">{{ m.files?.map(f => f.path).join('、') || dependencies.map(d => d.name).join('、') }}</small>
              <small v-if="m.requiredNodes?.length">验证节点：{{ m.requiredNodes.join('、') }}</small>
              <small v-if="reason" class="blocked">{{ reason }}</small>
            </span>
          </label>
        </details>
        <template v-if="picked.length || mode === 'replace'">
          <p>已选：{{ picked.map(c => c.m.name).join('、') || '无，清空分配' }}</p>
          <p v-if="preview.kept.length">保留：{{ preview.kept.join('、') }}</p>
          <p v-if="preview.missing.length" class="blocked">旧版本未就绪，请一并升级或替换：{{ preview.missing.join('、') }}</p>
          <label v-if="preview.removed.length" class="blocked"><input v-model="confirmed" type="checkbox" />确认撤下 {{ preview.removed.join('、') }}，不删除本机文件或终止服务。</label>
          <p v-if="preview.issue" class="blocked" role="alert">{{ preview.issue }}</p>
          <p v-if="preview.dependencies.length">自动包含：{{ preview.dependencies.join('、') }}</p>
          <p>文件合计 {{ formatBytes(preview.total) }}<template v-if="preview.reusable">，预计复用 {{ formatBytes(preview.reusable) }}</template>（不含管线 JSON）。Client 会核验并跳过相同文件，激活前暂停派单并等待在途任务结束。</p>
          <button class="button button--primary button--small" :disabled="busy || !!preview.issue || !!preview.missing.length || (!!preview.removed.length && !confirmed)" @click="submit()">{{ picked.length ? '部署到' : '清空分配' }} {{ client.sync.resource }}</button>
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
