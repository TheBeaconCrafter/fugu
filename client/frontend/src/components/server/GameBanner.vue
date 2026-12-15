<script setup>
import { computed } from 'vue'
import { bannerUrl, gameKey, iconUrl } from '@/utils/gameBanner'

// Game artwork behind a server's name: the banner image under a bottom scrim
// (or a flat neutral when the game is unknown). Content goes in the slot and
// is laid out by the parent. The "Server Type Display" theme setting on #root
// decides what is shown: image (default), small icon only, or neither.
const props = defineProps({
  server: { type: Object, default: () => ({}) },
  size: { type: String, default: 'card' }
})

const key = computed(() => gameKey(props.server))
const style = computed(() => key.value ? { '--banner-image': `url(${bannerUrl(key.value)})` } : null)
</script>

<template>
  <div :class="['game-banner', 'game-banner-' + size, key ? 'has-art' : 'no-art']" :style="style" :data-game="key || 'unknown'">
    <img v-if="key" class="game-banner-icon" :src="iconUrl(key)" alt="" loading="lazy" decoding="async" />
    <slot />
  </div>
</template>
