<script setup>
import { inject } from 'vue'

const panelIcon = inject('panelIcon', '')

// Fugu logo. The pufferfish mark is drawn in the accent colour, the
// "fugu" wordmark (or a custom panel name set by an admin) in the text colour.
// Inline SVG so both follow the active theme/mode. Sources: public/img/brand.
defineProps({
  icon: { type: String, default: undefined },
  // show the wordmark / name next to the mark
  wordmark: { type: Boolean, default: () => true },
  // custom panel name; when unset the "fugu" wordmark is drawn
  name: { type: String, default: () => undefined }
})
</script>

<template>
  <span class="brand" :class="{ 'brand-custom': name }">
    <img v-if="icon ?? panelIcon" class="brand-mark" :src="icon ?? panelIcon" alt="" />
    <svg v-else class="brand-mark" viewBox="0 0 32 32" aria-hidden="true" focusable="false">
      <path fill="currentColor" d="M4 16a9.5 9.5 0 1 1 19 0a9.5 9.5 0 1 1 -19 0ZM5.38 12.88L2.16 9.45L6.74 10.52ZM8.64 8.79L7.96 4.13L11.1 7.64ZM13.65 7.3L15.77 3.1L16.33 7.77ZM18.61 8.96L22.76 6.74L20.54 10.89ZM6.74 21.48L2.16 22.55L5.38 19.12ZM11.1 24.36L7.96 27.87L8.64 23.21ZM16.33 24.23L15.77 28.9L13.65 24.7ZM20.54 21.11L22.76 25.26L18.61 23.04ZM21.6 16L29.5 10.2Q30.6 9.6 30.6 10.8V21.2Q30.6 22.4 29.5 21.8ZM7.5 13.4a1.9 1.9 0 1 0 3.8 0a1.9 1.9 0 1 0 -3.8 0Z" />
    </svg>
    <template v-if="wordmark">
      <span v-if="name" class="brand-name" v-text="name" />
      <svg v-else class="brand-wordmark" viewBox="36.5 5 52.5 25" role="img" focusable="false">
        <title>Fugu</title>
        <path fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" d="M41.5 22V12.5a4.5 4.5 0 0 1 4.5-4.5h1M38.5 13h6.5M51.5 13v4.5a4.5 4.5 0 0 0 9 0V13M60.5 13v9M65 17.5a4.5 4.5 0 1 0 9 0a4.5 4.5 0 1 0-9 0M74 13v10a4.5 4.5 0 0 1-4.5 4.5h-2M78.5 13v4.5a4.5 4.5 0 0 0 9 0V13M87.5 13v9" />
      </svg>
    </template>
    <span v-else class="sr-only" v-text="name || 'Fugu'" />
  </span>
</template>
