<script setup lang="ts">
import { computed, ref } from 'vue'
import { KeyRound, LoaderCircle, Search, ShieldCheck, Trash2, UserPlus, UserRound } from 'lucide-vue-next'
import { usersApi, type User } from '../api/users'
import AppModal from '../components/AppModal.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import FilterTabs from '../components/FilterTabs.vue'
import IssuedTokenModal from '../components/IssuedTokenModal.vue'
import LoadingState from '../components/LoadingState.vue'
import PageHeading from '../components/PageHeading.vue'
import PageSearch from '../components/PageSearch.vue'
import StatusBadge from '../components/StatusBadge.vue'
import UserTokensModal from '../components/UserTokensModal.vue'
import { useResourcePolling } from '../composables/useResourcePolling'
import { useAuthStore } from '../stores/auth'
import { errorMessage, formatDate } from '../utils/format'
import { useToasts } from '../utils/toast'

const auth = useAuthStore()
const toasts = useToasts()
const users = ref<User[]>([])
const loading = ref(false)
const updatedAt = ref<Date>()
const loadError = ref('')
const search = ref('')
const states = [
  { value: '', label: '全部' },
  { value: 'enabled', label: '正常' },
  { value: 'disabled', label: '已禁用' },
  { value: 'expired', label: '已过期' },
] as const
const filter = ref<typeof states[number]['value']>('')

function status(user: User) {
  if (!user.enabled) return 'disabled'
  return user.expiresAt && Date.parse(user.expiresAt) <= Date.now() ? 'expired' : 'enabled'
}

const filtered = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return users.value.filter(user => (!filter.value || status(user) === filter.value)
    && user.username.toLowerCase().includes(keyword))
})

const dialog = ref<{ kind: 'new' } | { kind: 'edit' | 'tokens' | 'enable' | 'disable' | 'remove'; user: User } | null>(null)
const issued = ref<{ username: string; token: string } | null>(null)
const username = ref('')
const role = ref<User['role']>('user')
const expires = ref('')
const actionError = ref('')
const saving = ref(false)
let revision = 0

const refresh = useResourcePolling(async (silent) => {
  if (silent && (dialog.value || issued.value)) return
  const started = revision
  loading.value = !silent
  try {
    const response = await usersApi.list()
    // A slow poll must not overwrite a later create, update or deletion.
    if (started !== revision) return
    users.value = response.items
    updatedAt.value = new Date()
    loadError.value = ''
  } catch (error) {
    if (started === revision) loadError.value = errorMessage(error)
  } finally {
    loading.value = false
  }
})

function localTime(value?: string | null) {
  if (!value) return ''
  const date = new Date(value)
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}

function edit(user?: User) {
  username.value = user?.username ?? ''
  role.value = user?.role ?? 'user'
  expires.value = localTime(user?.expiresAt)
  dialog.value = user ? { kind: 'edit', user } : { kind: 'new' }
}

function close() {
  dialog.value = null
  actionError.value = ''
}

function showToken(user: User, token: string) {
  close()
  issued.value = { username: user.username, token }
}

const operations = { enable: '启用', disable: '禁用', remove: '删除' }
const confirmation = computed(() => {
  const action = dialog.value
  if (action && (action.kind === 'enable' || action.kind === 'disable' || action.kind === 'remove')) {
    return { ...action, label: operations[action.kind] }
  }
  return null
})

async function save() {
  const action = dialog.value
  if (!action || saving.value || action.kind === 'tokens') return
  saving.value = true
  actionError.value = ''
  try {
    if (action.kind === 'new') {
      const result = await usersApi.create({
        username: username.value.trim(), role: role.value, expiresAt: expires.value ? new Date(expires.value).toISOString() : null,
      })
      revision++
      users.value.push(result.user)
      search.value = filter.value = ''
      showToken(result.user, result.token)
      return
    }
    const user = action.user
    if (action.kind === 'remove') {
      await usersApi.remove(user.id)
      users.value = users.value.filter(u => u.id !== user.id)
      toasts.push(`已删除用户 ${user.username}`, 'success')
    } else {
      const changes: Partial<User> = {}
      if (action.kind === 'edit') {
        if (username.value.trim() !== user.username) changes.username = username.value.trim()
        if (role.value !== user.role) changes.role = role.value
        if (expires.value !== localTime(user.expiresAt)) changes.expiresAt = expires.value ? new Date(expires.value).toISOString() : null
      } else {
        changes.enabled = action.kind === 'enable'
      }
      if (Object.keys(changes).length) {
        const updated = await usersApi.update(user.id, changes)
        users.value = users.value.map(u => u.id === updated.id ? updated : u)
        toasts.push(`已更新用户 ${updated.username}`, 'success')
      }
    }
    revision++
    close()
  } catch (error) {
    actionError.value = errorMessage(error)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="page">
    <PageHeading title="用户管理" :count="updatedAt ? `${filtered.length} 位用户` : undefined"
      :loading="loading" :updated-at="updatedAt" @refresh="refresh()">
      <button type="button" class="button button--primary" aria-haspopup="dialog" :disabled="!updatedAt" @click="edit()">
        <UserPlus :size="16" />新建用户
      </button>
    </PageHeading>

    <div class="filter-bar">
      <FilterTabs v-model="filter" label="按账号状态筛选" :options="states" />
      <PageSearch v-model="search" label="搜索用户" placeholder="搜索用户名…" />
    </div>
    <section class="panel">
      <ErrorState v-if="loadError" :message="loadError" @retry="refresh()" />
      <LoadingState v-if="loading && !updatedAt" label="正在获取用户列表…" />
      <div v-else-if="filtered.length" class="responsive-table-wrap">
        <table class="data-table responsive-table">
          <thead><tr>
            <th>用户名</th><th>角色</th><th>状态</th><th>任务数</th><th>最近活跃</th><th>有效期</th><th class="align-right">操作</th>
          </tr></thead>
          <tbody>
            <tr v-for="user in filtered" :key="user.id">
              <td data-label="用户名">
                <div class="identity">
                  <span class="node-identity__icon"><ShieldCheck v-if="user.role === 'admin'" :size="17" /><UserRound v-else :size="17" /></span>
                  <strong>{{ user.username }}</strong>
                </div>
              </td>
              <td data-label="角色">{{ user.role === 'admin' ? '管理员' : '普通用户' }}</td>
              <td data-label="状态">
                <StatusBadge v-if="!user.enabled" status="disabled" label="已禁用" />
                <StatusBadge v-else-if="status(user) === 'expired'" status="blocked" label="已过期" />
                <StatusBadge v-else status="enabled" label="正常" />
              </td>
              <td data-label="任务数">{{ user.jobCount }}</td>
              <td data-label="最近活跃">
                <time v-if="user.lastActiveAt" :datetime="user.lastActiveAt" :title="formatDate(user.lastActiveAt, true)">{{ formatDate(user.lastActiveAt) }}</time>
                <span v-else class="subtle">—</span>
              </td>
              <td data-label="有效期">
                <time v-if="user.expiresAt" :datetime="user.expiresAt">{{ formatDate(user.expiresAt, true) }}</time>
                <span v-else class="subtle">永久有效</span>
              </td>
              <td data-label="操作" class="align-right">
                <span v-if="user.id === 'admin'" class="subtle">内置管理员</span>
                <span v-else-if="user.id === auth.user?.id" class="subtle">当前账号</span>
                <div v-else class="table-actions">
                  <button class="text-button" :aria-label="`编辑用户 · ${user.username}`" @click="edit(user)">编辑</button>
                  <button class="text-button" :aria-label="`管理令牌 · ${user.username}`" @click="dialog = { kind: 'tokens', user }">
                    <KeyRound :size="14" />令牌
                  </button>
                  <button class="text-button" :aria-label="`${user.enabled ? '禁用' : '启用'}用户 · ${user.username}`"
                    @click="dialog = { kind: user.enabled ? 'disable' : 'enable', user }">{{ user.enabled ? '禁用' : '启用' }}</button>
                  <button class="icon-button icon-button--danger" :aria-label="`删除用户 · ${user.username}`" title="删除用户"
                    @click="dialog = { kind: 'remove', user }"><Trash2 :size="15" /></button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState v-else-if="!loadError" title="没有匹配的用户" description="尝试调整用户名或账号状态。" :icon="Search">
        <button class="button button--secondary button--small" @click="search = ''; filter = ''">清除筛选</button>
      </EmptyState>
    </section>

    <AppModal :open="dialog?.kind === 'new' || dialog?.kind === 'edit'" width="small"
      :title="dialog?.kind === 'new' ? '新建用户' : '编辑用户'" @close="!saving && close()">
      <form id="user-form" class="user-form" @submit.prevent="save">
        <label class="field">
          <span class="field__label">用户名</span>
          <input v-model="username" name="username" class="input" required maxlength="64" autocomplete="off" placeholder="输入用户名" :disabled="saving" />
        </label>
        <label class="field">
          <span class="field__label">角色</span>
          <select v-model="role" name="role" class="select" :disabled="saving">
            <option value="user">普通用户</option>
            <option value="admin">管理员</option>
          </select>
          <span v-if="role === 'admin'" class="inline-alert inline-alert--warning">管理员可管理其他用户、签发令牌和部署资源。</span>
          <span v-else class="field__hint">普通用户只能查看和管理自己的任务与作品。</span>
        </label>
        <label class="field">
          <span class="field__label">到期时间（本地时间）</span>
          <input v-model="expires" name="expiresAt" class="input" type="datetime-local" :disabled="saving" />
          <span v-if="expires && new Date(expires).getTime() <= Date.now()" class="inline-alert inline-alert--warning">此时间已过，用户无法登录。</span>
          <span v-else class="field__hint">留空表示永久有效。</span>
        </label>
        <p v-if="actionError" class="inline-alert inline-alert--error" role="alert">{{ actionError }}</p>
      </form>
      <template #footer>
        <button class="button button--secondary" :disabled="saving" @click="close">取消</button>
        <button form="user-form" type="submit" class="button button--primary" :disabled="saving || !username.trim()">
          <LoaderCircle v-if="saving" class="spin" :size="16" />{{ dialog?.kind === 'new' ? '创建用户' : '保存更改' }}
        </button>
      </template>
    </AppModal>

    <AppModal :open="!!confirmation" :title="`${confirmation?.label}用户`" width="small" @close="!saving && close()">
      <div v-if="confirmation" class="confirm-content">
        <p>确定{{ confirmation.label }} <strong>{{ confirmation.user.username }}</strong> 吗？</p>
        <span v-if="confirmation.kind === 'enable'">账号在有效期内可重新使用已有令牌访问原有任务。</span>
        <span v-else>该用户将无法访问服务，排队任务会取消，运行中的任务会继续，历史作品保留。{{ confirmation.kind === 'remove' ? '已有令牌将被撤销，无法通过控制台恢复账号。' : '' }}</span>
      </div>
      <p v-if="actionError" class="inline-alert inline-alert--error" role="alert">{{ actionError }}</p>
      <template #footer>
        <button class="button button--secondary" :disabled="saving" @click="close">取消</button>
        <button class="button" :class="confirmation?.kind === 'enable' ? 'button--primary' : 'button--danger'" :disabled="saving" @click="save">
          <LoaderCircle v-if="saving" class="spin" :size="16" />确认{{ confirmation?.label }}
        </button>
      </template>
    </AppModal>

    <UserTokensModal v-if="dialog?.kind === 'tokens'" :user="dialog.user" @close="close" @issued="showToken(dialog.user, $event)" />
    <IssuedTokenModal v-if="issued" v-bind="issued" @close="issued = null" />
  </div>
</template>

<style scoped>
.identity { display: flex; align-items: center; gap: 10px; max-width: 240px; color: var(--text); overflow-wrap: anywhere; }
.identity .node-identity__icon { flex-shrink: 0; }
.table-actions { gap: 14px; align-items: center; }
time { font-variant-numeric: tabular-nums; }
.user-form { display: grid; gap: 16px; }
.user-form input { min-width: 0; }
.confirm-content, .inline-alert { overflow-wrap: anywhere; }
@media (min-width: 769px) and (max-width: 980px) {
  .data-table td, .data-table th { padding-inline: 8px; }
  .identity .node-identity__icon { display: none; }
  .table-actions { gap: 10px; }
}
</style>
