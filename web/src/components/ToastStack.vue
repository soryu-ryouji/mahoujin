<script setup lang="ts">
import { CheckCircle2, CircleAlert, Info, X } from 'lucide-vue-next'
import { useToasts } from '../utils/toast'

const { toasts, dismiss } = useToasts()
const icons = { success: CheckCircle2, error: CircleAlert, info: Info }
</script>

<template>
  <Teleport to="body">
    <div class="toast-stack" aria-live="polite" aria-atomic="false">
      <TransitionGroup name="toast">
        <div v-for="toast in toasts" :key="toast.id" class="toast" :class="`toast--${toast.tone}`" role="status">
          <component :is="icons[toast.tone]" :size="19" aria-hidden="true" />
          <span>{{ toast.message }}</span>
          <button class="icon-button icon-button--small" type="button" aria-label="关闭提示" @click="dismiss(toast.id)">
            <X :size="16" />
          </button>
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>
