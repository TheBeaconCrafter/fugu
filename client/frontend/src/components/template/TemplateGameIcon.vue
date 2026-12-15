<script setup>
import { computed } from 'vue'
import { gameKey, iconUrl } from '@/utils/gameBanner'
import Icon from '@/components/ui/Icon.vue'

// The small game icon of a template (its name or type mapped to a known
// game), or a neutral glyph when the game is not known.
const props = defineProps({
  template: { type: Object, default: () => ({}) }
})

const key = computed(() => gameKey({ icon: props.template.name, type: props.template.type }))
</script>

<template>
  <span :class="['template-game-icon', key ? 'has-art' : 'no-art']" aria-hidden="true">
    <img v-if="key" :src="iconUrl(key)" alt="" loading="lazy" decoding="async" width="20" height="20" />
    <icon v-else name="template" />
  </span>
</template>
