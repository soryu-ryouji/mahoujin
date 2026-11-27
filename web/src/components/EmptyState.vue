<script setup lang="ts">
import type { Component } from 'vue'
import { Inbox } from 'lucide-vue-next'

withDefaults(
  defineProps<{
    title: string
    description: string
    icon?: Component
  }>(),
  { icon: Inbox },
)
</script>

<template>
  <div class="empty-state">
    <div class="empty-state__icon"><component :is="icon" :size="26" :stroke-width="1.6" /></div>
    <h3>{{ title }}</h3>
    <p>{{ description }}</p>
    <div v-if="$slots.default" class="empty-state__action"><slot /></div>
  </div>
</template>
