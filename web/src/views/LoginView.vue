<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowRight, Eye, EyeOff, KeyRound, LoaderCircle } from 'lucide-vue-next'
import BrandMark from '../components/BrandMark.vue'
import { healthApi } from '../api'
import { useAuthStore } from '../stores/auth'
import { errorMessage } from '../utils/format'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const token = ref('')
const showToken = ref(false)
const error = ref('')
const health = ref<'checking' | 'online' | 'offline'>('checking')

async function checkHealth() {
  health.value = 'checking'
  try {
    await healthApi.check()
    health.value = 'online'
  } catch {
    health.value = 'offline'
  }
}

async function submit() {
  error.value = ''
  if (!token.value.trim()) {
    error.value = '请输入 API token。'
    return
  }
  try {
    await auth.login(token.value)
    const redirect = typeof route.query.redirect === 'string' && route.query.redirect.startsWith('/')
      ? route.query.redirect
      : '/'
    await router.replace(redirect)
  } catch (cause) {
    error.value = errorMessage(cause)
  }
}

onMounted(() => void checkHealth())
</script>

<template>
  <main class="login-page">
    <section class="login-card">
      <div class="login-brand"><BrandMark :size="26" /><strong>Mahoujin</strong></div>
      <div class="login-heading">
        <h1>登录控制台</h1>
        <p>输入 server 的 API token 以访问调度接口</p>
      </div>

      <div v-if="route.query.reason === 'expired'" class="inline-alert inline-alert--warning">登录状态已失效，请重新输入 token。</div>

      <form class="login-form" @submit.prevent="submit">
        <label class="field">
          <span class="field__label">API Token</span>
          <div class="input-with-icon">
            <KeyRound :size="16" />
            <input
              v-model="token"
              :type="showToken ? 'text' : 'password'"
              placeholder="粘贴访问令牌"
              autocomplete="current-password"
              autofocus
              @input="error = ''"
            />
            <button class="icon-button icon-button--small" type="button" :aria-label="showToken ? '隐藏 token' : '显示 token'" @click="showToken = !showToken">
              <EyeOff v-if="showToken" :size="15" /><Eye v-else :size="15" />
            </button>
          </div>
        </label>
        <div v-if="error" class="inline-alert inline-alert--error" role="alert">{{ error }}</div>
        <button class="button button--primary button--large login-submit" type="submit" :disabled="auth.authenticating">
          <LoaderCircle v-if="auth.authenticating" class="spin" :size="16" />
          <template v-else>进入控制台<ArrowRight :size="16" /></template>
        </button>
      </form>

      <button class="api-health" type="button" :disabled="health === 'checking'" @click="checkHealth">
        <span class="live-dot" :class="{ 'live-dot--error': health === 'offline', 'live-dot--pending': health === 'checking' }" />
        <span v-if="health === 'checking'">正在检查 API 服务…</span>
        <span v-else-if="health === 'online'">API 服务可达</span>
        <span v-else>API 服务不可达，点击重试</span>
      </button>
      <p class="login-footnote">Token 仅保存在当前浏览器</p>
    </section>
  </main>
</template>
