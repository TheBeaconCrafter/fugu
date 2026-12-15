<script setup>
import { ref, watch, nextTick, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'

// Side sheet for the detail of one row (player, punishment, report).
// Full width on phones. Escape and the scrim close it.
const props = defineProps({
  open: { type: Boolean, default: () => false },
  title: { type: String, default: () => '' },
  subtitle: { type: String, default: () => '' }
})
const emit = defineEmits(['close'])
const { t } = useI18n()
const panel = ref(null)
let lastFocus = null

function onKey(e) {
  if (e.key === 'Escape') {
    e.stopPropagation()
    emit('close')
  }
}

watch(() => props.open, async open => {
  if (open) {
    lastFocus = document.activeElement
    document.addEventListener('keydown', onKey, true)
    await nextTick()
    if (panel.value) panel.value.focus()
  } else {
    document.removeEventListener('keydown', onKey, true)
    if (lastFocus && lastFocus.focus) lastFocus.focus()
  }
}, { immediate: true })

onUnmounted(() => document.removeEventListener('keydown', onKey, true))
</script>

<template>
  <div class="bl-drawer-root">
    <div v-if="open" class="bl-drawer-scrim" @click="emit('close')" />
    <transition name="bl-drawer">
      <aside v-if="open" ref="panel" class="bl-drawer" role="dialog" aria-modal="true" :aria-label="title" tabindex="-1">
        <header class="bl-drawer-header">
          <slot name="leading" />
          <div class="bl-drawer-heading">
            <h2 class="bl-drawer-title truncate" :title="title" v-text="title" />
            <slot name="subtitle"><p v-if="subtitle" class="bl-drawer-subtitle truncate" v-text="subtitle" /></slot>
          </div>
          <slot name="header-actions" />
          <button type="button" class="bl-icon-btn" :aria-label="t('beaconlabs.Close')" @click="emit('close')"><icon name="close" /></button>
        </header>
        <div class="bl-drawer-body">
          <slot />
        </div>
      </aside>
    </transition>
  </div>
</template>
