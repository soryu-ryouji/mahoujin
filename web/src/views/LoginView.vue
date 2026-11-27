<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Activity, ArrowRight, CheckCircle2, Eye, EyeOff, KeyRound, LoaderCircle, LockKeyhole, ShieldCheck } from 'lucide-vue-next'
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
    <section class="login-visual">
      <div class="login-visual__glow" />
      <div class="login-visual__content">
        <div class="login-brand"><BrandMark :size="48" /><div><strong>Mahoujin</strong><span>AI GENERATION GRID</span></div></div>
        <div class="login-visual__copy">
          <span class="eyebrow"><span />分布式生成，有序发生</span>
          <h1>让每一份算力，<br /><em>各就其位。</em></h1>
          <p>统一调度 ComfyUI 与 YuE2 节点，以物理主机互斥保护本地资源，让图像与音频生成清晰可见。</p>
        </div>
        <div class="magic-orbit" aria-hidden="true">
          <div class="magic-orbit__ring magic-orbit__ring--outer" />
          <div class="magic-orbit__ring magic-orbit__ring--inner" />
          <BrandMark :size="150" />
          <span class="magic-orbit__point magic-orbit__point--one" />
          <span class="magic-orbit__point magic-orbit__point--two" />
          <span class="magic-orbit__point magic-orbit__point--three" />
        </div>
        <div class="login-visual__features">
          <span><ShieldCheck :size="16" />物理主机互斥</span>
          <span><Activity :size="16" />任务状态可追踪</span>
        </div>
      </div>
    </section>

    <section class="login-panel">
      <div class="login-form-wrap">
        <div class="login-mobile-brand"><BrandMark :size="40" /><strong>Mahoujin</strong></div>
        <div class="login-form__heading">
          <span class="login-form__icon"><LockKeyhole :size="22" /></span>
          <h2>欢迎回来</h2>
          <p>使用 API token 接入你的生成集群</p>
        </div>

        <div v-if="route.query.reason === 'expired'" class="inline-alert inline-alert--warning">登录状态已失效，请重新输入 token。</div>

        <form class="login-form" @submit.prevent="submit">
          <label class="field">
            <span class="field__label">API Token</span>
            <div class="input-with-icon">
              <KeyRound :size="18" />
              <input
                v-model="token"
                :type="showToken ? 'text' : 'password'"
                placeholder="输入你的访问令牌"
                autocomplete="current-password"
                autofocus
                @input="error = ''"
              />
              <button class="icon-button icon-button--small" type="button" :aria-label="showToken ? '隐藏 token' : '显示 token'" @click="showToken = !showToken">
                <EyeOff v-if="showToken" :size="17" /><Eye v-else :size="17" />
              </button>
            </div>
            <span class="field__hint">Token 仅保存在当前浏览器的 localStorage 中。</span>
          </label>
          <div v-if="error" class="inline-alert inline-alert--error" role="alert">{{ error }}</div>
          <button class="button button--primary button--large login-submit" type="submit" :disabled="auth.authenticating">
            <LoaderCircle v-if="auth.authenticating" class="spin" :size="18" />
            <template v-else>进入控制台<ArrowRight :size="18" /></template>
          </button>
        </form>

        <button class="api-health" type="button" :disabled="health === 'checking'" @click="checkHealth">
          <span class="live-dot" :class="{ 'live-dot--error': health === 'offline', 'live-dot--pending': health === 'checking' }" />
          <span v-if="health === 'checking'">正在检查 API 服务…</span>
          <span v-else-if="health === 'online'">API 服务可达 · /api/v1/health</span>
          <span v-else>API 服务暂不可达，点击重试</span>
          <CheckCircle2 v-if="health === 'online'" :size="15" />
        </button>
      </div>
      <footer class="login-footer">MAHOUJIN CONSOLE <span>·</span> 本地生成基础设施</footer>
    </section>
  </main>
</template>
