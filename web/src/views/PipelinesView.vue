<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  Activity,
  Braces,
  CircleAlert,
  CopyPlus,
  Edit3,
  FileJson2,
  Image,
  Layers3,
  LoaderCircle,
  Plus,
  RefreshCw,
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
import type { Pipeline, PipelineKind, Provider } from '../types'
import { errorMessage, formatDate, kindLabels, providerLabels } from '../utils/format'
import { useToasts } from '../utils/toast'

const COMFYUI_EXAMPLE = {
  workflow: {
    '1': {
      class_type: 'ExampleNode',
      inputs: {
        text: '{{prompt}}',
        width: '{{width}}',
      },
    },
  },
}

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
const form = reactive<{ name: string; kind: PipelineKind; provider: Provider; description: string }>({
  name: '', kind: 'image', provider: 'comfyui', description: '',
})

const filteredPipelines = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return pipelines.items.filter((pipeline) => {
    const matchesKind = !kindFilter.value || pipeline.kind === kindFilter.value
    const matchesSearch = !keyword || [pipeline.name, pipeline.description, pipeline.provider]
      .some((value) => value.toLowerCase().includes(keyword))
    return matchesKind && matchesSearch
  })
})

function workflowCount(pipeline: Pipeline): number {
  const workflow = pipeline.config.workflow
  return workflow && typeof workflow === 'object' && !Array.isArray(workflow) ? Object.keys(workflow).length : 0
}

function openCreate() {
  editing.value = null
  Object.assign(form, { name: '', kind: 'image' as PipelineKind, provider: 'comfyui' as Provider, description: '' })
  configText.value = JSON.stringify(COMFYUI_EXAMPLE, null, 2)
  formError.value = ''
  modalOpen.value = true
}

function openEdit(pipeline: Pipeline) {
  editing.value = pipeline
  Object.assign(form, {
    name: pipeline.name,
    kind: pipeline.kind,
    provider: pipeline.provider,
    description: pipeline.description,
  })
  configText.value = JSON.stringify(pipeline.config, null, 2)
  formError.value = ''
  modalOpen.value = true
}

function useExample() {
  form.provider = 'comfyui'
  form.kind = 'image'
  configText.value = JSON.stringify(COMFYUI_EXAMPLE, null, 2)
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
  saving.value = true
  try {
    const shared = {
      kind: form.kind,
      provider: form.provider,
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
  <div class="pipelines-page">
    <section class="page-toolbar">
      <div class="page-toolbar__summary"><span class="summary-icon"><Workflow :size="20" /></span><div><strong>{{ pipelines.items.length }} 条命名管线</strong><span>{{ pipelines.items.filter(p => p.kind === 'image').length }} 图像 · {{ pipelines.items.filter(p => p.kind === 'audio').length }} 音频</span></div></div>
      <button class="button button--primary" @click="openCreate"><Plus :size="17" />新建管线</button>
    </section>

    <section class="panel pipeline-explorer">
      <div class="filter-bar">
        <div class="search-input"><Search :size="17" /><input v-model="search" type="search" placeholder="搜索管线名称或描述…" aria-label="搜索管线" /></div>
        <div class="filter-bar__right"><select v-model="kindFilter" class="select select--compact" aria-label="按生成类型筛选"><option value="">全部类型</option><option value="image">图像生成</option><option value="audio">音频生成</option></select><button class="icon-button" title="刷新管线" aria-label="刷新管线" :disabled="pipelines.loading" @click="pipelines.load"><RefreshCw :size="17" :class="{ spin: pipelines.loading }" /></button></div>
      </div>
      <ErrorState v-if="pipelines.error" :message="pipelines.error" @retry="pipelines.load" />
      <LoadingState v-if="pipelines.loading && !pipelines.loaded" label="正在获取管线配置…" />
      <div v-else-if="filteredPipelines.length" class="pipeline-grid">
        <article v-for="pipeline in filteredPipelines" :key="pipeline.name" class="pipeline-card">
          <div class="pipeline-card__top"><span class="pipeline-card__icon" :class="`is-${pipeline.kind}`"><Image v-if="pipeline.kind === 'image'" :size="22" /><Activity v-else :size="22" /></span><div class="pipeline-card__actions"><button class="icon-button icon-button--small" title="编辑管线" aria-label="编辑管线" @click="openEdit(pipeline)"><Edit3 :size="16" /></button><button class="icon-button icon-button--small icon-button--danger" title="删除管线" aria-label="删除管线" @click="confirmDelete(pipeline)"><Trash2 :size="16" /></button></div></div>
          <div class="pipeline-card__title"><h3>{{ pipeline.name }}</h3><p>{{ pipeline.description || '暂无描述，为这条生成管线补充用途说明。' }}</p></div>
          <div class="tag-list"><span class="tag tag--accent">{{ kindLabels[pipeline.kind] }}</span><span class="tag">{{ providerLabels[pipeline.provider] }}</span><span v-if="workflowCount(pipeline)" class="tag"><Layers3 :size="12" />{{ workflowCount(pipeline) }} 个节点</span></div>
          <details class="config-preview"><summary><span><FileJson2 :size="14" />查看 config</span><Braces :size="14" /></summary><pre>{{ JSON.stringify(pipeline.config, null, 2) }}</pre></details>
          <footer class="pipeline-card__footer"><span>更新于 {{ formatDate(pipeline.updatedAt) }}</span><button class="text-button" @click="openEdit(pipeline)">配置管线<Edit3 :size="13" /></button></footer>
        </article>
        <button class="pipeline-card pipeline-card--new" @click="openCreate"><span><CopyPlus :size="25" /></span><strong>创建另一条管线</strong><small>复用工作流配置</small></button>
      </div>
      <EmptyState v-else-if="!pipelines.error && pipelines.items.length" title="没有匹配的管线" description="尝试调整搜索关键词或生成类型。" :icon="Search"><button class="button button--secondary button--small" @click="search = ''; kindFilter = ''">清除筛选</button></EmptyState>
      <EmptyState v-else-if="!pipelines.error" title="创建第一条生成管线" description="将 ComfyUI workflow 或 YuE2 参数保存为可复用的命名配置。" :icon="Workflow"><button class="button button--primary button--small" @click="openCreate"><Plus :size="15" />新建管线</button></EmptyState>
    </section>

    <AppModal :open="modalOpen" :title="editing ? `编辑管线 · ${editing.name}` : '新建生成管线'" description="命名管线将任务输入映射到具体的生成配置" width="large" @close="modalOpen = false">
      <form id="pipeline-form" class="pipeline-form" @submit.prevent="save">
        <div class="form-grid">
          <label class="field"><span class="field__label">管线名称 <b>*</b></span><input v-model="form.name" class="input mono" placeholder="例如：image-sdxl" :disabled="Boolean(editing)" required /><span class="field__hint">{{ editing ? '管线名称作为主键，不可修改。' : '提交任务时使用此名称引用管线。' }}</span></label>
          <div class="form-row"><label class="field"><span class="field__label">生成类型</span><select v-model="form.kind" class="select" :disabled="Boolean(editing)"><option value="image">图像生成</option><option value="audio">音频生成</option></select></label><label class="field"><span class="field__label">提供者</span><select v-model="form.provider" class="select" :disabled="Boolean(editing)"><option value="comfyui">ComfyUI</option><option value="yue2">YuE2</option></select></label></div>
          <label class="field field--full"><span class="field__label">描述</span><input v-model="form.description" class="input" placeholder="说明这条管线的用途和适用场景" /></label>
        </div>
        <div v-if="form.provider === 'yue2'" class="inline-alert inline-alert--warning">YuE2 Adapter 尚待实际 HTTP 请求与响应格式；当前只能登记管线和节点，不能执行任务。</div>
        <div class="pipeline-editor-layout">
          <JsonEditor v-model="configText" v-model:valid="configValid" v-model:parsed="configParsed" label="Pipeline config" description="顶层必须是 JSON 对象，保存时会解析为 object。" :rows="17" />
          <aside class="template-help">
            <div class="template-help__heading"><span><Sparkles :size="16" /></span><div><strong>ComfyUI workflow 模板</strong><p>使用双花括号引用任务 input 字段</p></div></div>
            <pre>{{ JSON.stringify(COMFYUI_EXAMPLE, null, 2) }}</pre>
            <div class="template-help__rules"><p><code v-text="'{{prompt}}'"></code> 独占字符串时，保留 input 的原始 JSON 类型。</p><p><code v-text="'size-{{width}}'"></code> 嵌入文本时，执行普通字符串替换。</p></div>
            <button class="button button--secondary button--small" type="button" @click="useExample"><CopyPlus :size="15" />使用此示例</button>
          </aside>
        </div>
        <div v-if="formError" class="inline-alert inline-alert--error" role="alert"><CircleAlert :size="17" />{{ formError }}</div>
      </form>
      <template #footer><button class="button button--secondary" @click="modalOpen = false">取消</button><button class="button button--primary" type="submit" form="pipeline-form" :disabled="saving || !configValid"><LoaderCircle v-if="saving" class="spin" :size="16" />{{ saving ? '保存中…' : editing ? '保存更改' : '创建管线' }}</button></template>
    </AppModal>

    <AppModal :open="deleteOpen" title="删除管线" width="small" @close="deleteOpen = false">
      <div class="confirm-content"><span class="confirm-content__icon confirm-content__icon--danger"><Trash2 :size="24" /></span><p>确定删除管线 <strong>{{ deleting?.name }}</strong> 吗？</p><span>删除后不能再通过此名称提交任务；仍有节点或历史任务引用时，服务端会拒绝删除。</span></div>
      <template #footer><button class="button button--secondary" @click="deleteOpen = false">取消</button><button class="button button--danger" :disabled="deleteSaving" @click="remove"><LoaderCircle v-if="deleteSaving" class="spin" :size="16" />确认删除</button></template>
    </AppModal>
  </div>
</template>
