<script setup lang="ts">
import { CircleAlert, RotateCw } from 'lucide-vue-next'

defineProps<{ message: string; title?: string }>()
const emit = defineEmits<{ retry: [] }>()
</script>

<template>
  <div class="error-state" role="alert">
    <CircleAlert :size="22" aria-hidden="true" />
    <div class="error-state__content">
      <strong>{{ title ?? '数据加载失败' }}</strong>
      <p>{{ message }}</p>
    </div>
    <button class="button button--secondary button--small" type="button" @click="emit('retry')">
      <RotateCw :size="15" /> 重试
    </button>
  </div>
</template>
