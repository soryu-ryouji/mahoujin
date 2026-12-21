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
import type { Pipeline, PipelineKind, Provider } from '../types'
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
  configText.value = COMFYUI_EXAMPLE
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

function onProviderChange() {
  if (form.provider === 'yue2') {
    form.kind = 'audio'
    if (configText.value === COMFYUI_EXAMPLE) configText.value = '{}'
  }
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
  <div class="pipelines-page page">
    <section class="panel pipeline-explorer">
      <div class="filter-bar">
        <div class="search-input"><Search :size="16" /><input v-model="search" type="search" placeholder="搜索管线名称或描述…" aria-label="搜索管线" /></div>
        <div class="filter-bar__right">
          <select v-model="kindFilter" class="select select--compact" aria-label="按生成类型筛选"><option value="">全部类型</option><option value="image">图像生成</option><option value="3d">3D 生成</option><option value="audio">音频生成</option></select>
          <button class="button button--primary button--small" @click="openCreate"><Plus :size="15" />新建管线</button>
        </div>
      </div>
      <ErrorState v-if="pipelines.error" :message="pipelines.error" @retry="pipelines.load" />
      <LoadingState v-if="pipelines.loading && !pipelines.loaded" label="正在获取管线配置…" />
      <div v-else-if="filteredPipelines.length" class="responsive-table-wrap">
        <table class="data-table responsive-table pipeline-table">
          <thead><tr><th>管线</th><th>类型</th><th>工作流</th><th>更新时间</th><th class="align-right">操作</th></tr></thead>
          <tbody><tr v-for="pipeline in filteredPipelines" :key="pipeline.name">
            <td data-label="管线"><div class="pipeline-name"><strong>{{ pipeline.name }}</strong><span>{{ pipeline.description || '暂无描述' }}</span></div></td>
            <td data-label="类型"><div class="pipeline-meta"><span class="tag tag--accent">{{ kindLabels[pipeline.kind] }}</span><span class="tag">{{ providerLabels[pipeline.provider] }}</span></div></td>
            <td data-label="工作流"><span v-if="workflowCount(pipeline)">{{ workflowCount(pipeline) }} 个节点</span><span v-else class="subtle">—</span></td>
            <td data-label="更新时间"><span>{{ formatDate(pipeline.updatedAt) }}</span></td>
            <td data-label="操作" class="align-right"><div class="table-actions">
              <button class="icon-button icon-button--small" type="button" title="编辑管线" aria-label="编辑管线" @click="openEdit(pipeline)"><Edit3 :size="15" /></button>
              <button class="icon-button icon-button--small icon-button--danger" type="button" title="删除管线" aria-label="删除管线" @click="confirmDelete(pipeline)"><Trash2 :size="15" /></button>
            </div></td>
          </tr></tbody>
        </table>
      </div>
      <EmptyState v-else-if="!pipelines.error && pipelines.items.length" title="没有匹配的管线" description="尝试调整搜索关键词或生成类型。" :icon="Search"><button class="button button--secondary button--small" @click="search = ''; kindFilter = ''">清除筛选</button></EmptyState>
      <EmptyState v-else-if="!pipelines.error" title="创建第一条生成管线" description="将 ComfyUI workflow 或 YuE2 参数保存为可复用的命名配置。" :icon="Workflow"><button class="button button--primary button--small" @click="openCreate"><Plus :size="15" />新建管线</button></EmptyState>
    </section>

    <AppModal :open="modalOpen" :title="editing ? `编辑管线 · ${editing.name}` : '新建生成管线'" description="命名管线将任务输入映射到具体的生成配置" width="large" @close="modalOpen = false">
      <form id="pipeline-form" class="pipeline-form" @submit.prevent="save">
        <div class="form-grid">
          <label class="field"><span class="field__label">管线名称 <b>*</b></span><input v-model="form.name" class="input mono" placeholder="例如：image-sdxl" :disabled="Boolean(editing)" required /><span class="field__hint">{{ editing ? '管线名称作为主键，不可修改。' : '提交任务时使用此名称引用管线。' }}</span></label>
          <div class="form-row">
            <label class="field">
              <span class="field__label">生成类型</span>
              <select v-model="form.kind" class="select" :disabled="Boolean(editing) || form.provider === 'yue2'">
                <option value="image">图像生成</option><option value="3d">3D 生成</option><option value="audio">音频生成</option>
              </select>
            </label>
            <label class="field">
              <span class="field__label">提供者</span>
              <select v-model="form.provider" class="select" :disabled="Boolean(editing)" @change="onProviderChange">
                <option value="comfyui">ComfyUI</option><option value="yue2">YuE2</option>
              </select>
            </label>
          </div>
          <label class="field field--full"><span class="field__label">描述</span><input v-model="form.description" class="input" placeholder="说明这条管线的用途和适用场景" /></label>
        </div>
        <div v-if="editing?.provider === 'comfyui' && editing.config.source" class="inline-alert inline-alert--warning">
          <CircleAlert :size="17" />这条管线由自动发现导入，下次同步可能覆盖描述和配置。要保留修改，请更新 ComfyUI 源文件或另建手动管线。
        </div>
        <div class="pipeline-editor-layout">
          <JsonEditor v-model="configText" v-model:valid="configValid" v-model:parsed="configParsed" label="Pipeline config" description="顶层必须是 JSON 对象，保存时会解析为 object。" :rows="17" />
          <aside v-if="form.provider === 'comfyui'" class="template-help">
            <div class="template-help__heading"><span><Sparkles :size="16" /></span><div><strong>ComfyUI workflow 模板</strong><p>支持图像、3D 和音频。将 API Format 工作流放在 workflow 字段中。</p></div></div>
            <pre>{{ COMFYUI_EXAMPLE }}</pre>
            <div class="template-help__rules"><p><code v-text="'{{prompt}}'"></code> 独占字符串时，保留 input 的原始 JSON 类型。</p><p><code v-text="'size-{{width}}'"></code> 嵌入文本时，执行普通字符串替换。</p></div>
            <button v-if="!editing" class="button button--secondary button--small" type="button" @click="configText = COMFYUI_EXAMPLE"><CopyPlus :size="15" />使用此示例</button>
          </aside>
          <aside v-else class="template-help">
            <div class="template-help__heading"><strong>YuE2 歌曲参数</strong></div>
            <div class="template-help__rules"><p>YuE2 仅支持音频。配置中填写默认参数，任务 input 中的同名参数会覆盖默认值。</p></div>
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
