<script setup>
import { ref, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'

// Copies `text` to the clipboard and shows a short confirmation.
const props = defineProps({
  text: { type: String, required: true },
  label: { type: String, default: () => undefined }
})

const { t } = useI18n()
const copied = ref(false)
let timer = null

async function copy() {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(props.text)
    } else {
      // http deployments: clipboard api is unavailable outside secure contexts
      const el = document.createElement('textarea')
      el.value = props.text
      el.setAttribute('readonly', '')
      el.style.position = 'fixed'
      el.style.left = '-100vw'
      document.body.appendChild(el)
      el.select()
      document.execCommand('copy')
      document.body.removeChild(el)
    }
    copied.value = true
    clearTimeout(timer)
    timer = setTimeout(() => { copied.value = false }, 2000)
  } catch (e) {
    console.error('copy failed', e)
  }
}

onUnmounted(() => clearTimeout(timer))
</script>

<template>
  <button
    type="button"
    :class="['copy-button', copied ? 'is-copied' : '']"
    :aria-label="label || t('common.Copy')"
    :data-tooltip="copied ? t('common.Copied') : (label || t('common.Copy'))"
    @click.stop.prevent="copy()"
  >
    <icon :name="copied ? 'check' : 'copy'" />
    <span class="sr-only" aria-live="polite" v-text="copied ? t('common.Copied') : ''" />
  </button>
</template>
