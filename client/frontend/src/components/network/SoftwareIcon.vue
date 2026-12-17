<script setup>
import { computed } from 'vue'
const props = defineProps({
  software: { type: String, default: 'unknown' },
  version: { type: String, default: '' },
  size: { type: Number, default: 20 },
  mono: Boolean
})
const marks = {
  velocity: ['Velocity', '#139ab6', 'M2 5h5l5 10 5-10h5L12 22Z M10 5h4l-2 4Z'],
  bungeecord: ['BungeeCord', '#db9128', 'M5 3v12a4 4 0 0 0 8 0V9a3 3 0 0 1 6 0v12M2 4h6M16 20h6'],
  waterfall: ['Waterfall', '#448bea', 'M3 5h7q5 0 5 6v9M3 10h5q2 0 2 3v7M19 9v8'],
  paper: ['Paper', '#528fde', 'M5 2h9l5 5v15H5Z M14 2v6h5 M9 12h6M9 16h4'],
  purpur: ['Purpur', '#a673df', 'M3 7l9-5 9 5-9 5ZM3 12l9 5 9-5M3 17l9 5 9-5'],
  asp: ['ASP', '#5fa85a', 'M4 7l8-4 8 4v10l-8 4-8-4ZM4 7l8 4 8-4M12 11v10M8 13.5v1M16 13.5v1'],
  folia: ['Folia', '#4aa567', 'M5 18Q0 4 21 3Q21 23 5 18ZM3 21l12-12'],
  spigot: ['Spigot', '#d99718', 'M3 9h12q5 0 5 5h-5l-2-1H3ZM9 9V4M5 4h8M18 18v3'],
  vanilla: ['Vanilla', '#679b42', 'M3 7l9-5 9 5v11l-9 4-9-4ZM3 7l9 4 9-4M12 11v11M3 11l5 2v3l4 1'],
  fabric: ['Fabric', '#b08a5e', 'M4 5h16M4 12h16M4 19h16M6 3v5m0 8v5M12 8v8M18 3v5m0 8v5'],
  forge: ['Forge', '#8391a6', 'M2 6h20l-3 6h-4v4l4 3H6l4-3v-4Q4 12 2 6Z'],
  neoforge: ['NeoForge', '#e37836', 'M3 3l7 5h4l7-5-2 12-7 6-7-6ZM8 15V9l8 6V9'],
  nanolimbo: ['NanoLimbo', '#9875d5', 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM8 15V9l8 6V9'],
  unknown: ['Unknown', '#89939f', 'M8 8a4 4 0 1 1 6 4q-2 1-2 3M12 19v.2']
}
const mark = computed(
  () => marks[props.software?.toLowerCase()] || marks.unknown
)
</script>
<template>
  <svg
    class="software-mark"
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    role="img"
    :style="{ color: mono ? 'inherit' : 'color-mix(in srgb,' + mark[1] + ' 80%, var(--text))' }"
    fill="none"
    stroke="currentColor"
    stroke-width="2.2"
    stroke-linejoin="round"
    stroke-linecap="round"
  >
    <title>{{ mark[0] }} {{ version }}</title>
    <path :d="mark[2]" :fill="software === 'velocity' ? 'currentColor' : 'none'" />
  </svg>
</template>
