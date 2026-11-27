<script setup lang="ts">
withDefaults(defineProps<{ size?: number }>(), { size: 40 })
</script>

<template>
  <svg
    class="brand-mark"
    :width="size"
    :height="size"
    viewBox="0 0 48 48"
    fill="none"
    aria-hidden="true"
  >
    <path d="m24 3 18 10.5v21L24 45 6 34.5v-21L24 3Z" stroke="currentColor" stroke-width="1.5" />
    <path d="m24 9 13 7.5v15L24 39l-13-7.5v-15L24 9Z" stroke="currentColor" stroke-width="1.5" opacity=".55" />
    <circle cx="24" cy="24" r="9" stroke="currentColor" stroke-width="1.5" />
    <path d="m24 16 2.2 5.8L32 24l-5.8 2.2L24 32l-2.2-5.8L16 24l5.8-2.2L24 16Z" fill="currentColor" />
    <circle cx="24" cy="3" r="2" fill="#77dec2" stroke="none" />
    <circle cx="42" cy="34.5" r="2" fill="#77dec2" stroke="none" />
    <circle cx="6" cy="34.5" r="2" fill="#77dec2" stroke="none" />
  </svg>
</template>
