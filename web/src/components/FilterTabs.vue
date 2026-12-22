<script setup lang="ts" generic="T extends string">
defineProps<{ label: string; options: readonly { value: T; label: string }[] }>()
const selected = defineModel<T>({ required: true })
</script>

<template>
  <div class="segmented-filter" role="group" :aria-label="label">
    <button v-for="option in options" :key="option.value" type="button" :aria-pressed="selected === option.value"
      @click="selected = option.value">{{ option.label }}</button>
  </div>
</template>
