<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Braces, Check, CircleAlert, WandSparkles } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    modelValue: string
    label?: string
    description?: string
    rows?: number
  }>(),
  { label: 'JSON 配置', rows: 12 },
)
const emit = defineEmits<{
  'update:modelValue': [value: string]
  'update:valid': [valid: boolean]
  'update:parsed': [value: Record<string, unknown> | null]
}>()

const editorId = `json-editor-${Math.random().toString(36).slice(2, 9)}`
const textarea = ref<HTMLTextAreaElement | null>(null)

const validation = computed<{ error: string; value: Record<string, unknown> | null }>(() => {
  if (!props.modelValue.trim()) return { error: 'JSON 内容不能为空。', value: null }
  try {
    const value: unknown = JSON.parse(props.modelValue)
    if (value === null || typeof value !== 'object' || Array.isArray(value)) {
      return { error: '顶层值必须是 JSON 对象，不能是数组或原始值。', value: null }
    }
    return { error: '', value: value as Record<string, unknown> }
  } catch (error) {
    const raw = error instanceof Error ? error.message : 'JSON 格式无效。'
    const match = raw.match(/position\s+(\d+)/i)
    if (match) {
      const position = Number(match[1])
      const before = props.modelValue.slice(0, position)
      const line = before.split('\n').length
      const column = position - before.lastIndexOf('\n')
      return { error: `第 ${line} 行，第 ${column} 列：${raw}`, value: null }
    }
    return { error: raw, value: null }
  }
})

const lineNumbers = computed(() => Array.from({ length: Math.max(props.rows, props.modelValue.split('\n').length) }, (_, i) => i + 1))

watch(
  validation,
  (result) => {
    emit('update:valid', !result.error)
    emit('update:parsed', result.value)
  },
  { immediate: true },
)

function update(event: Event) {
  emit('update:modelValue', (event.target as HTMLTextAreaElement).value)
}

function format() {
  if (!validation.value.value) return
  emit('update:modelValue', JSON.stringify(validation.value.value, null, 2))
  textarea.value?.focus()
}
</script>

<template>
  <div class="json-editor" :class="{ 'json-editor--invalid': validation.error }">
    <div class="json-editor__toolbar">
      <label :for="editorId"><Braces :size="15" />{{ label }}</label>
      <button class="text-button" type="button" :disabled="Boolean(validation.error)" @click="format">
        <WandSparkles :size="14" />格式化
      </button>
    </div>
    <p v-if="description" class="json-editor__description">{{ description }}</p>
    <div class="json-editor__body">
      <div class="json-editor__lines" aria-hidden="true">
        <span v-for="line in lineNumbers" :key="line">{{ line }}</span>
      </div>
      <textarea
        :id="editorId"
        ref="textarea"
        :value="modelValue"
        :rows="rows"
        :aria-invalid="Boolean(validation.error)"
        :aria-describedby="`${editorId}-validation`"
        spellcheck="false"
        autocapitalize="off"
        autocomplete="off"
        @input="update"
      />
    </div>
    <div :id="`${editorId}-validation`" class="json-editor__validation" :class="{ 'is-valid': !validation.error }" aria-live="polite">
      <Check v-if="!validation.error" :size="14" />
      <CircleAlert v-else :size="14" />
      <span>{{ validation.error || 'JSON 格式有效，顶层为对象' }}</span>
    </div>
  </div>
</template>
