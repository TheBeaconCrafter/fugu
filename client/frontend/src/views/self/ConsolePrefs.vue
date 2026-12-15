<script setup>
import { ref, computed, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Segmented from '@/components/ui/Segmented.vue'
import Toggle from '@/components/ui/Toggle.vue'
import { CONSOLE_SCROLLBACK } from '@/utils/preferences'
import { normalizeLocale } from '@/utils/format'

// How the server console looks and how much of it is kept in the browser.
const { t, locale } = useI18n()
const preferences = inject('preferences')
const saved = ref('')
let savedTimer = null

const prefs = computed(() => preferences.state.console)
const sizes = computed(() => [
  { value: 'sm', label: t('users.profile.ConsoleSmall') },
  { value: 'md', label: t('users.profile.ConsoleMedium') },
  { value: 'lg', label: t('users.profile.ConsoleLarge') }
])
const scrollback = computed(() => {
  const nf = new Intl.NumberFormat([normalizeLocale(locale.value), 'en'])
  return CONSOLE_SCROLLBACK.map(v => ({ value: v, label: nf.format(v) }))
})

async function save(key, value) {
  saved.value = await preferences.set('console', { ...prefs.value, [key]: value })
  clearTimeout(savedTimer)
  savedTimer = setTimeout(() => { saved.value = '' }, 4000)
}
</script>

<template>
  <section class="card self-section console-prefs">
    <header class="self-section-header self-section-header-row">
      <div>
        <h2 class="self-section-title" v-text="t('users.profile.ConsoleTitle')" />
        <p class="self-section-description" v-text="t('users.profile.ConsoleDescription')" />
      </div>
      <span v-if="saved" class="self-saved" role="status" v-text="saved === 'remote' ? t('users.profile.Saved') : t('users.profile.SavedDevice')" />
    </header>
    <div class="self-form-grid">
      <segmented :label="t('users.profile.ConsoleFontSize')" :options="sizes" :model-value="prefs.fontSize" @update:modelValue="save('fontSize', $event)" />
      <segmented :label="t('users.profile.ConsoleScrollback')" :hint="t('users.profile.ConsoleScrollbackHint')" :options="scrollback" :model-value="prefs.scrollback" @update:modelValue="save('scrollback', $event)" />
    </div>
    <toggle :model-value="prefs.wrap" :label="t('users.profile.ConsoleWrap')" :hint="t('users.profile.ConsoleWrapHint')" @update:modelValue="save('wrap', $event)" />
    <div :class="['console-preview', 'console-size-' + prefs.fontSize, prefs.wrap ? '' : 'console-nowrap']" dir="ltr" aria-hidden="true">
      <div class="console-line">[12:04:31] [Server thread/INFO]: Done (3.214s)! For help, type "help"</div>
      <div class="console-line">[12:04:58] [Server thread/INFO]: Inflato joined the game</div>
      <div class="console-line">[12:05:02] [Server thread/INFO]: &lt;Inflato&gt; has anyone seen the reef boss? it was right next to the kelp tower a minute ago</div>
    </div>
  </section>
</template>
