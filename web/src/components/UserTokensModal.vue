<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { KeyRound, LoaderCircle, Plus } from 'lucide-vue-next'
import { usersApi, type User, type UserToken } from '../api/users'
import { errorMessage, formatDate } from '../utils/format'
import { useToasts } from '../utils/toast'
import AppModal from './AppModal.vue'
import ErrorState from './ErrorState.vue'
import LoadingState from './LoadingState.vue'

const props = defineProps<{ user: User }>()
const emit = defineEmits<{ close: []; issued: [token: string] }>()
const toasts = useToasts()
const tokens = ref<UserToken[]>([])
const name = ref('')
const loading = ref(false)
const loadError = ref('')
const saving = ref(false)
const actionError = ref('')
const confirmation = ref<UserToken | 'reset' | null>(null)

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    tokens.value = (await usersApi.tokens(props.user.id)).items
  } catch (error) {
    loadError.value = errorMessage(error)
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function submit() {
  if (saving.value || loading.value || loadError.value) return
  const target = confirmation.value
  if ((!target || target === 'reset') && !name.value.trim()) return
  saving.value = true
  actionError.value = ''
  try {
    if (target && target !== 'reset') {
      await usersApi.revoke(props.user.id, target.id)
      tokens.value = tokens.value.filter(t => t.id !== target.id)
      confirmation.value = null
      toasts.push('已撤销令牌', 'success')
    } else {
      const result = await usersApi.issue(props.user.id, name.value.trim(), target === 'reset')
      emit('issued', result.token)
    }
  } catch (error) {
    confirmation.value = null
    actionError.value = errorMessage(error)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <AppModal open :title="`个人令牌 · ${user.username}`" description="可为控制台和不同工具分别签发令牌，所有令牌共用此账号的任务记录。"
    @close="!saving && $emit('close')">
    <LoadingState v-if="loading" compact label="正在获取令牌…" />
    <ErrorState v-else-if="loadError" :message="loadError" @retry="load" />
    <template v-else>
      <ul v-if="tokens.length" class="token-list">
        <li v-for="token in tokens" :key="token.id">
          <KeyRound :size="16" />
          <div>
            <strong>{{ token.name }}</strong>
            <span class="table-subline">创建于 {{ formatDate(token.createdAt, true) }} · {{ token.id.slice(-8) }}</span>
          </div>
          <button class="text-button revoke" type="button" :aria-label="`撤销令牌 · ${token.name}`"
            :disabled="saving" @click="confirmation = token">撤销</button>
        </li>
      </ul>
      <p v-else class="subtle">该账号还没有令牌。</p>
      <form @submit.prevent="submit">
        <label class="field">
          <span class="field__label">新令牌名称</span>
          <input v-model="name" class="input" required maxlength="64" autocomplete="off" placeholder="例如 Web、Codex 或 CLI" :disabled="saving" />
        </label>
        <button class="button button--primary" :disabled="!name.trim() || saving">
          <LoaderCircle v-if="saving && !confirmation" class="spin" :size="16" /><Plus v-else :size="16" />签发令牌
        </button>
      </form>
      <p v-if="tokens.length" class="field__hint">输入名称后，可单独签发新令牌，也可重置并撤销所有旧令牌。</p>
      <p v-if="actionError" class="inline-alert inline-alert--error" role="alert">{{ actionError }}</p>
    </template>
    <template #footer>
      <button v-if="tokens.length && !loadError" class="button button--danger-ghost reset" type="button"
        :disabled="!name.trim() || saving || loading" @click="confirmation = 'reset'">重置全部令牌</button>
      <button class="button button--secondary" type="button" :disabled="saving" @click="$emit('close')">完成</button>
    </template>
  </AppModal>

  <AppModal :open="!!confirmation" :title="confirmation === 'reset' ? '重置全部令牌' : '撤销令牌'" width="small"
    @close="!saving && (confirmation = null)">
    <div v-if="confirmation" class="confirm-content">
      <p v-if="confirmation === 'reset'">将为 <strong>{{ user.username }}</strong> 签发「{{ name.trim() }}」，所有旧令牌立即失效。</p>
      <p v-else>确定撤销 <strong>{{ user.username }}</strong> 的「{{ confirmation.name }}」令牌吗？</p>
      <span>使用失效令牌的浏览器和工具将无法继续访问。已生成的作品会保留。</span>
    </div>
    <template #footer>
      <button class="button button--secondary" :disabled="saving" @click="confirmation = null">取消</button>
      <button class="button button--danger" :disabled="saving" @click="submit">
        <LoaderCircle v-if="saving" class="spin" :size="16" />{{ confirmation === 'reset' ? '确认重置' : '确认撤销' }}
      </button>
    </template>
  </AppModal>
</template>

<style scoped>
.token-list { list-style: none; margin: 0; padding: 0; }
li, form { display: flex; gap: 12px; align-items: center; }
li { padding: 10px 0; border-bottom: 1px solid var(--border-soft); }
li:first-child { padding-top: 0; }
li svg { color: var(--accent); }
li div, .field { flex: 1; min-width: 0; }
li div, .confirm-content, .inline-alert { overflow-wrap: anywhere; }
.revoke { color: var(--red); min-height: 32px; }
form { margin-top: 16px; align-items: flex-end; }
form .button { min-height: 38px; }
.inline-alert { margin-top: 12px; }
.field__hint { margin-top: 6px; }
.reset { margin-right: auto; }
</style>
