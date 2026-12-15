<script setup>
import { computed } from 'vue'
import { sparklinePaths } from '@/utils/sparkline'

// Lightweight SVG sparkline; colour comes from `currentColor`.
const props = defineProps({
  values: { type: Array, required: true },
  suggestedMax: { type: Number, default: () => undefined },
  label: { type: String, default: () => undefined }
})

const W = 120
const H = 36

const paths = computed(() => sparklinePaths(props.values, W, H, { suggestedMax: props.suggestedMax }))
</script>

<template>
  <svg class="sparkline" :viewBox="`0 0 ${W} ${H}`" preserveAspectRatio="none" :role="label ? 'img' : undefined" :aria-label="label" :aria-hidden="label ? undefined : 'true'">
    <path v-if="paths.area" class="sparkline-area" :d="paths.area" />
    <path v-if="paths.line" class="sparkline-line" :d="paths.line" vector-effect="non-scaling-stroke" />
  </svg>
</template>
