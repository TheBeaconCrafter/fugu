<script>
import { reactive } from 'vue'

// URLs that failed once on this page, shared by every head so lists that
// render again do not retry them
const failed = reactive(new Set())
</script>

<script setup>
import { ref, computed, watch } from 'vue'
import { avatarHue, initialsFor } from '@/utils/avatar'
import { headSources } from '@/utils/beaconlabsInsights'

// Minecraft player head: mc-heads.net, then minotar.net, then a local tile
// with the first letter of the name. Offline mode UUIDs skip the services.
// The image stays invisible until it has loaded, so a failing service never
// shows a broken image.
const props = defineProps({
  uuid: { type: String, default: () => '' },
  name: { type: String, default: () => '' },
  size: { type: Number, default: () => 24 }
})

const loaded = ref(false)
// 2x for sharp pixels on high density screens
const sources = computed(() => headSources(props.uuid, props.size * 2).filter(u => !failed.has(u)))
const src = computed(() => sources.value[0] || '')
const initial = computed(() => initialsFor(props.name || '?').slice(0, 1))
const hue = computed(() => avatarHue(props.uuid || props.name))

watch(src, () => {
  loaded.value = false
})

function onError() {
  // the failed URL drops out of `sources`, the next one is tried
  if (src.value) failed.add(src.value)
}
</script>

<template>
  <span class="bl-head" :style="{ '--head-size': size + 'px', '--head-hue': hue }" aria-hidden="true">
    <span class="bl-head-initial" v-text="initial" />
    <img v-if="src" :key="src" :src="src" alt="" :width="size" :height="size" loading="lazy" decoding="async" referrerpolicy="no-referrer" :class="{ 'is-loaded': loaded }" @load="loaded = true" @error="onError" />
  </span>
</template>
