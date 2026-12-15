<script setup>
import { computed } from 'vue'
import { bannerSource, gameKey, iconUrl } from '@/utils/gameBanner'

// Game artwork behind a server's name: the banner image under a bottom scrim
// (or a flat neutral when the game is unknown). Content goes in the slot and
// is laid out by the parent. The "Server Type Display" theme setting on #root
// decides what is shown: image (default), small icon only, or neither.
//
// A custom banner (server.bannerUrl) replaces the game art and a custom icon
// (server.iconUrl) sits at the leading edge next to the slot content. The
// `banner` and `icon` props override both, e.g. for an upload preview.
const props = defineProps({
  server: { type: Object, default: () => ({}) },
  size: { type: String, default: 'card' },
  banner: { type: String, default: undefined },
  icon: { type: String, default: undefined }
})

const key = computed(() => gameKey(props.server))
const source = computed(() => bannerSource(props.server, props.banner))
const avatar = computed(() => props.size === 'thumb' ? null : (props.icon !== undefined ? props.icon : props.server && props.server.iconUrl) || null)
const style = computed(() => source.value ? { '--banner-image': `url("${source.value}")` } : null)
</script>

<template>
  <div
    :class="['game-banner', 'game-banner-' + size, source ? 'has-art' : 'no-art', avatar ? 'has-avatar' : '']"
    :style="style"
    :data-game="key || 'unknown'"
  >
    <img v-if="key" class="game-banner-icon" :src="iconUrl(key)" alt="" loading="lazy" decoding="async" />
    <img v-if="avatar" class="game-banner-avatar" :src="avatar" alt="" loading="lazy" decoding="async" />
    <slot />
  </div>
</template>
