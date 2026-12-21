<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  CircleAlert,
  CopyPlus,
  Edit3,
  LoaderCircle,
  Plus,
  Search,
  Sparkles,
  Trash2,
  Workflow,
} from 'lucide-vue-next'
import AppModal from '../components/AppModal.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import JsonEditor from '../components/JsonEditor.vue'
import LoadingState from '../components/LoadingState.vue'
import { usePipelinesStore } from '../stores/pipelines'
import type { Pipeline, PipelineKind, PipelineUpdate, PipelineContract } from '../types'
import { errorMessage, formatDate, kindLabels, providerLabels } from '../utils/format'
import { useToasts } from '../utils/toast'

const COMFYUI_EXAMPLE = JSON.stringify({
  workflow: {
    '1': {
      class_type: 'ExampleNode',
      inputs: {
        text: '{{prompt}}',
        width: '{{width}}',
      },
    },
  },
}, null, 2)

const pipelines = usePipelinesStore()
const toasts = useToasts()
const search = ref('')
const kindFilter = ref<PipelineKind | ''>('')
const modalOpen = ref(false)
const deleteOpen = ref(false)
const editing = ref<Pipeline | null>(null)
const deleting = ref<Pipeline | null>(null)
const saving = ref(false)
const deleteSaving = ref(false)
const formError = ref('')
const configText = ref('{}')
const configValid = ref(true)
const configParsed = ref<Record<string, unknown> | null>({})
const contractText = ref('{}')
const contractValid = ref(true)
const contract = ref<PipelineContract | null>({})
const form = reactive({
  provider: '',
  name: '', kind: 'image', description: '',
})

const activeProvider = computed(() => pipelines.providers.find(p => p.id === form.provider))
const allKinds = computed(() => [...new Set([...pipelines.providers.flatMap(p => p.kinds), ...pipelines.items.map(p => p.kind)])])
const example = computed(() => form.provider === 'comfyui' ? COMFYUI_EXAMPLE : JSON.stringify(activeProvider.value?.example ?? {}, null, 2))

function changeProvider() {
  const kinds = activeProvider.value?.kinds ?? []
  if (!kinds.includes(form.kind)) form.kind = kinds[0] ?? ''
  configText.value = example.value
  contractText.value = '{}'
}

const filteredPipelines = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return pipelines.items.filter((pipeline) => {
    const matchesKind = !kindFilter.value || pipeline.kind === kindFilter.value
    const matchesSearch = !keyword || [pipeline.name, pipeline.description, pipeline.provider]
      .some((value) => value.toLowerCase().includes(keyword))
    return matchesKind && matchesSearch
  })
})

function sharedWorkflow(p: Pipeline) {
  return Boolean((p.config.source as { sharedDigest?: string } | undefined)?.sharedDigest)
}

function workflowCount(pipeline: Pipeline): number {
  const workflow = pipeline.config.workflow
  return workflow && typeof workflow === 'object' && !Array.isArray(workflow) ? Object.keys(workflow).length : 0
}

function openCreate() {
  editing.value = null
  Object.assign(form, { name: '', kind: 'image', description: '' })
  form.provider = pipelines.providers[0]?.id ?? ''
  changeProvider()
  formError.value = ''
  modalOpen.value = true
}

function openEdit(pipeline: Pipeline) {
  editing.value = pipeline
  Object.assign(form, {
    name: pipeline.name,
    provider: pipeline.provider,
    kind: pipeline.kind,
    description: pipeline.description,
  })
  configText.value = JSON.stringify(pipeline.config, null, 2)
  contractText.value = JSON.stringify({ inputSchema: pipeline.inputSchema, outputs: pipeline.outputs }, null, 2)
  formError.value = ''
  modalOpen.value = true
}

async function save() {
  formError.value = ''
  if (!form.name.trim()) {
    formError.value = '请输入管线名称。'
    return
  }
  if (!configValid.value || !configParsed.value) {
    formError.value = '请先修正 JSON 配置。'
    return
  }
  if (!activeProvider.value || !contractValid.value || !contract.value ||
    Object.keys(contract.value).some(key => !['inputSchema', 'outputs'].includes(key))) {
    formError.value = '请选择可用后端，契约只支持 inputSchema 和 outputs。'
    return
  }
  saving.value = true
  try {
    const shared: PipelineUpdate = {
      kind: form.kind,
      provider: form.provider,
      ...contract.value,
      description: form.description.trim(),
      config: configParsed.value,
    }
    if (editing.value) await pipelines.update(editing.value.name, shared)
    else await pipelines.create({ name: form.name.trim(), ...shared })
    toasts.push(editing.value ? `管线 ${form.name} 已更新` : `管线 ${form.name} 已创建`, 'success')
    modalOpen.value = false
  } catch (error) {
    formError.value = errorMessage(error)
  } finally {
    saving.value = false
  }
}

function confirmDelete(pipeline: Pipeline) {
  deleting.value = pipeline
  deleteOpen.value = true
}

async function remove() {
  if (!deleting.value) return
  deleteSaving.value = true
  try {
    await pipelines.remove(deleting.value.name)
    toasts.push(`管线 ${deleting.value.name} 已删除`, 'success')
    deleteOpen.value = false
  } catch (error) {
    toasts.push(errorMessage(error), 'error')
  } finally {
    deleteSaving.value = false
  }
}

onMounted(() => void pipelines.load())
</script>

<template>
  <div class="pipelines-page page">
    <section class="panel pipeline-explorer">
      <div class="filter-bar">
        <div class="search-input"><Search :size="16" /><input v-model="search" type="search" placeholder="搜索管线名称或描述…" aria-label="搜索管线" /></div>
        <div class="filter-bar__right">
          <select v-model="kindFilter" class="select select--compact" aria-label="按生成类型筛选"><option value="">全部类型</option><option v-for="kind in allKinds" :key="kind" :value="kind">{{ kindLabels[kind] ?? kind }}</option></select>
          <button class="button button--primary button--small" :disabled="!pipelines.providers.length" @click="openCreate"><Plus :size="15" />新建管线</button>
        </div>
      </div>
      <ErrorState v-if="pipelines.error" :message="pipelines.error" @retry="pipelines.load" />
      <LoadingState v-if="pipelines.loading && !pipelines.loaded" label="正在获取管线配置…" />
      <div v-else-if="filteredPipelines.length" class="responsive-table-wrap">
        <table class="data-table responsive-table pipeline-table">
          <thead><tr><th>管线</th><th>类型</th><th>管线版本</th><th>更新时间</th><th class="align-right">操作</th></tr></thead>
          <tbody><tr v-for="pipeline in filteredPipelines" :key="pipeline.name">
            <td data-label="管线"><div class="pipeline-name"><strong>{{ pipeline.name }}</strong><span>{{ pipeline.description || '暂无描述' }}</span></div></td>
            <td data-label="类型"><div class="pipeline-meta"><span class="tag tag--accent">{{ kindLabels[pipeline.kind] ?? pipeline.kind }}</span><span class="tag">{{ pipelines.providers.find(p => p.id === pipeline.provider)?.label ?? providerLabels[pipeline.provider] ?? pipeline.provider }}</span></div></td>
            <td data-label="管线版本"><code :title="pipeline.revision">{{ pipeline.revision.slice(0, 10) }}</code><span v-if="workflowCount(pipeline)" class="table-subline">{{ workflowCount(pipeline) }} 个节点</span></td>
            <td data-label="更新时间"><span>{{ formatDate(pipeline.updatedAt) }}</span></td>
            <td data-label="操作" class="align-right"><span v-if="sharedWorkflow(pipeline)" class="subtle">共享 · 源文件管理</span><span v-else-if="!pipelines.providers.some(p => p.id === pipeline.provider)" class="subtle">后端未启用 · 只读</span><div v-else class="table-actions">
              <button class="icon-button icon-button--small" type="button" title="编辑管线" aria-label="编辑管线" @click="openEdit(pipeline)"><Edit3 :size="15" /></button>
              <button class="icon-button icon-button--small icon-button--danger" type="button" title="删除管线" aria-label="删除管线" @click="confirmDelete(pipeline)"><Trash2 :size="15" /></button>
            </div></td>
          </tr></tbody>
        </table>
      </div>
      <EmptyState v-else-if="!pipelines.error && pipelines.items.length" title="没有匹配的管线" description="尝试调整搜索关键词或生成类型。" :icon="Search"><button class="button button--secondary button--small" @click="search = ''; kindFilter = ''">清除筛选</button></EmptyState>
      <EmptyState v-else-if="!pipelines.error" title="创建第一条生成管线" description="先在 Client 声明管线名和类型，再选择对应后端定义管线。" :icon="Workflow"><button class="button button--primary button--small" :disabled="!pipelines.providers.length" @click="openCreate"><Plus :size="15" />新建管线</button></EmptyState>
    </section>

    <AppModal :open="modalOpen" :title="editing ? `编辑管线 · ${editing.name}` : '新建生成管线'" description="命名管线将任务输入映射到具体的生成配置" width="large" @close="modalOpen = false">
      <form id="pipeline-form" class="pipeline-form" @submit.prevent="save">
        <div class="form-grid">
          <label class="field"><span class="field__label">管线名称 <b>*</b></span><input v-model="form.name" class="input mono" placeholder="例如：image-sdxl" :disabled="Boolean(editing)" required /><span class="field__hint">{{ editing ? '管线名称作为主键，不可修改。' : '提交任务时使用此名称引用管线。' }}</span></label>
          <label class="field">
            <span class="field__label">生成类型</span>
            <select v-model="form.kind" class="select" :disabled="Boolean(editing)">
              <option v-for="kind in activeProvider?.kinds" :key="kind" :value="kind">{{ kindLabels[kind] ?? kind }}</option>
            </select>
          </label>
          <label v-if="pipelines.providers.length > 1" class="field field--full">
            <span class="field__label">执行后端</span>
            <select v-model="form.provider" class="select" :disabled="Boolean(editing)" @change="changeProvider">
              <option v-for="p in pipelines.providers" :key="p.id" :value="p.id">{{ p.label }} · {{ p.target === 'slots' ? '按槽位并发' : '主机独占' }}</option>
            </select>
          </label>
          <label class="field field--full"><span class="field__label">描述</span><input v-model="form.description" class="input" placeholder="说明这条管线的用途和适用场景" /></label>
        </div>
        <div v-if="editing?.config.source" class="inline-alert inline-alert--warning">
          <CircleAlert :size="17" />这条管线由自动发现导入，下次同步可能覆盖描述和配置。要保留修改，请更新 ComfyUI 源文件或另建手动管线。
        </div>
        <div class="pipeline-editor-layout">
          <JsonEditor v-model="configText" v-model:valid="configValid" v-model:parsed="configParsed" label="Pipeline config" description="顶层必须是 JSON 对象，保存时会解析为 object。" :rows="17" />
          <aside class="template-help">
            <div v-if="form.provider === 'comfyui'" class="template-help__heading"><span><Sparkles :size="16" /></span><div><strong>ComfyUI workflow 模板</strong><p>支持图像、3D 和音频。将 API Format 工作流放在 workflow 字段中。</p></div></div>
            <div v-else class="template-help__heading"><strong>{{ activeProvider?.label }} 配置示例</strong></div>
            <pre>{{ example }}</pre>
            <div v-if="form.provider === 'comfyui'" class="template-help__rules"><p><code v-text="'{{prompt}}'"></code> 独占字符串时，保留 input 的原始 JSON 类型。</p><p><code v-text="'size-{{width}}'"></code> 嵌入文本时，执行普通字符串替换。</p></div>
            <button v-if="!editing" class="button button--secondary button--small" type="button" @click="configText = example"><CopyPlus :size="15" />使用此示例</button>
          </aside>
        </div>
        <details class="job-input-detail">
          <summary>输入与产物契约 · 可选</summary>
          <JsonEditor v-model="contractText" v-model:valid="contractValid" v-model:parsed="contract" label="输入与产物契约" description="inputSchema 描述参数类型与范围，outputs 声明必需的 MIME 类型。留空对象时自动推断 ComfyUI 模板参数。" :rows="8" />
        </details>
        <div v-if="formError" class="inline-alert inline-alert--error" role="alert"><CircleAlert :size="17" />{{ formError }}</div>
      </form>
      <template #footer><button class="button button--secondary" @click="modalOpen = false">取消</button><button class="button button--primary" type="submit" form="pipeline-form" :disabled="saving || !configValid || !contractValid"><LoaderCircle v-if="saving" class="spin" :size="16" />{{ saving ? '保存中…' : editing ? '保存更改' : '创建管线' }}</button></template>
    </AppModal>

    <AppModal :open="deleteOpen" title="删除管线" width="small" @close="deleteOpen = false">
      <div class="confirm-content"><span class="confirm-content__icon confirm-content__icon--danger"><Trash2 :size="24" /></span><p>确定删除管线 <strong>{{ deleting?.name }}</strong> 吗？</p><span>删除后不能再通过此名称提交任务；仍有节点或历史任务引用时，服务端会拒绝删除。</span></div>
      <template #footer><button class="button button--secondary" @click="deleteOpen = false">取消</button><button class="button button--danger" :disabled="deleteSaving" @click="remove"><LoaderCircle v-if="deleteSaving" class="spin" :size="16" />确认删除</button></template>
    </AppModal>
  </div>
</template>
