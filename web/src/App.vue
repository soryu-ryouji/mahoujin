<script setup lang="ts">
import { RouterView } from 'vue-router'
import ToastStack from './components/ToastStack.vue'
import { useAuthStore } from './stores/auth'

const auth = useAuthStore()
</script>

<template>
  <RouterView v-if="$route.meta.public || (auth.user && (!$route.meta.admin || auth.isAdmin))"
    :key="$route.meta.public ? 'public' : `${auth.user?.id}:${auth.user?.role}`" />
  <ToastStack />
</template>
