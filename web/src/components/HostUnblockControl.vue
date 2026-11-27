<script setup lang="ts">
import { ref } from 'vue'
import { CircleAlert, LoaderCircle, LockKeyhole, ShieldAlert } from 'lucide-vue-next'
import AppModal from './AppModal.vue'
import { useNodesStore } from '../stores/nodes'
import { useSummaryStore } from '../stores/summary'
import { errorMessage } from '../utils/format'
import { useToasts } from '../utils/toast'

const props = withDefaults(defineProps<{ hostId: string; compact?: boolean }>(), { compact: false })
const emit = defineEmits<{ unblocked: [] }>()
const nodes = useNodesStore()
const summary = useSummaryStore()
const toasts = useToasts()
const open = ref(false)
const confirmed = ref(false)
const saving = ref(false)
const error = ref('')

function requestUnlock() {
  confirmed.value = false
  error.value = ''
  open.value = true
}

async function unblock() {
  if (!confirmed.value) return
  saving.value = true
  error.value = ''
  try {
    await nodes.unblock(props.hostId)
    toasts.push(`主机 ${props.hostId} 已解除锁定`, 'success')
    open.value = false
    void summary.load(true)
    emit('unblocked')
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <button
    class="host-unlock-button"
    :class="{ 'host-unlock-button--compact': compact }"
    type="button"
    :title="`确认 ${hostId} 空闲并解除主机锁定`"
    @click="requestUnlock"
  >
    <LockKeyhole :size="15" /><span v-if="!compact">确认空闲并解锁</span>
  </button>

  <AppModal :open="open" title="解除物理主机锁定" width="small" @close="open = false">
    <div class="host-unlock-confirm">
      <span class="confirm-content__icon"><ShieldAlert :size="25" /></span>
      <div class="host-unlock-confirm__title"><strong>主机锁定 / 需确认 GPU 空闲</strong><code>{{ hostId }}</code></div>
      <p>该主机有远端任务的停止状态尚未确认。调度器不会向同一 hostId 的任何节点派单。</p>
      <div class="inline-alert inline-alert--warning"><CircleAlert :size="18" /><span>只有在<strong>实际确认该主机上的 ComfyUI / YuE2 均空闲</strong>，没有仍在运行的生成任务后，才能继续。错误解锁可能造成 GPU 任务并发和资源冲突。</span></div>
      <label class="unlock-confirmation"><input v-model="confirmed" type="checkbox" /><span>我已实际检查并确认该主机的 ComfyUI / YuE2 均空闲</span></label>
      <p class="host-unlock-confirm__note">此状态不能通过普通节点编辑解除。</p>
      <div v-if="error" class="inline-alert inline-alert--error" role="alert">{{ error }}</div>
    </div>
    <template #footer><button class="button button--secondary" :disabled="saving" @click="open = false">返回检查</button><button class="button button--danger" :disabled="!confirmed || saving" @click="unblock"><LoaderCircle v-if="saving" class="spin" :size="16" /><LockKeyhole v-else :size="16" />确认解锁</button></template>
  </AppModal>
</template>
