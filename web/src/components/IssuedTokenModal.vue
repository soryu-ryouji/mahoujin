<script setup lang="ts">
import { ref } from 'vue'
import { Check, Copy } from 'lucide-vue-next'
import AppModal from './AppModal.vue'

const props = defineProps<{ username: string; token: string }>()
defineEmits<{ close: [] }>()
const field = ref<HTMLTextAreaElement>()
const copied = ref(false)
const manual = ref(false)

async function copyToken() {
  copied.value = manual.value = false
  try {
    await navigator.clipboard.writeText(props.token)
    copied.value = true
  } catch {
    // Plain HTTP on the LAN may only support copying a visible selection.
    if (!field.value) return
    field.value.focus()
    field.value.select()
    try {
      copied.value = document.execCommand('copy')
    } catch {
      copied.value = false
    }
    manual.value = !copied.value
  }
}
</script>

<template>
  <AppModal open title="个人令牌已生成" width="small" @close="$emit('close')">
    <div class="field">
      <p>请通过安全渠道将令牌交给 <strong>{{ username }}</strong>，用于登录控制台或调用 API。</p>
      <textarea ref="field" class="input mono" aria-label="个人令牌" :value="token" rows="3"
        readonly spellcheck="false" autocomplete="off" @click="field?.select()" />
      <p class="subtle" role="status">{{ manual ? '已选中令牌，请手动复制。' : '令牌只显示这一次，关闭后无法再次查看。' }}</p>
    </div>
    <template #footer>
      <button type="button" class="button button--secondary" @click="$emit('close')">完成</button>
      <button type="button" class="button button--primary" @click="copyToken">
        <Check v-if="copied" :size="16" /><Copy v-else :size="16" />{{ copied ? '已复制' : '复制令牌' }}
      </button>
    </template>
  </AppModal>
</template>

<style scoped>
.field { gap: 12px; overflow-wrap: anywhere; }
textarea { resize: none; background: var(--surface-2); word-break: break-all; }
.subtle { font-size: 12px; }
</style>
