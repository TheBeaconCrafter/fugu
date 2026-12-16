<script setup>
// Fugu: finds a plugin or mod to install on the server Software tab (known plugins first, then Modrinth and
// Hangar). Shows names, authors and downloads only: the catalog and its ids stay out of sight.
import { ref, computed, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import { compactNumber } from '@/utils/serverSoftware'

const { t, locale } = useI18n()

const props = defineProps({
  server: { type: Object, required: true },
  mods: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false }
})
const emit = defineEmits(['install', 'close'])

const q = ref('')
const results = ref(null)
const searching = ref(false)
const searched = ref('')
let timer = null
let seq = 0

const tooShort = computed(() => q.value.trim().length < 2)

function onInput(value) {
  q.value = value
  clearTimeout(timer)
  if (tooShort.value) {
    results.value = null
    return
  }
  timer = setTimeout(search, 350)
}

async function search() {
  const term = q.value.trim()
  if (term.length < 2) return
  const mine = ++seq
  searching.value = true
  try {
    const res = await props.server.searchSoftwarePlugins(term)
    if (mine !== seq) return
    results.value = (res && res.results) || []
    searched.value = term
  } catch {
    if (mine === seq) results.value = []
  } finally {
    if (mine === seq) searching.value = false
  }
}

onUnmounted(() => clearTimeout(timer))
</script>

<template>
  <div class="plugin-search">
    <div class="plugin-search-bar">
      <text-field
        :model-value="q"
        icon="search"
        type="search"
        autofocus
        autocomplete="off"
        spellcheck="false"
        :label="mods ? t('software.plugins.SearchMods') : t('software.plugins.Search')"
        @update:modelValue="onInput"
        @keydown.enter.prevent="search()"
      />
      <btn variant="text" @click="emit('close')" v-text="t('software.plugins.Close')" />
    </div>

    <ul v-if="searching && !results" class="item-list" aria-busy="true">
      <li v-for="i in 3" :key="i" class="item-row"><span class="skeleton" style="width: 55%" /></li>
    </ul>
    <p v-else-if="results && results.length === 0" class="plugin-search-empty text-muted" v-text="t('software.plugins.NoResults', { q: searched })" />
    <ul v-else-if="results" :class="['item-list', 'plugin-results', searching ? 'is-busy' : '']">
      <li v-for="(r, i) in results" :key="i" class="item-row plugin-result">
        <img v-if="r.iconUrl" class="plugin-result-icon" :src="r.iconUrl" alt="" loading="lazy" referrerpolicy="no-referrer" />
        <span v-else class="plugin-result-icon is-empty" aria-hidden="true" v-text="(r.name || '?').charAt(0)" />
        <div class="item-text">
          <span class="item-title truncate" v-text="r.name" />
          <span v-if="r.description" class="plugin-result-desc text-muted" v-text="r.description" />
          <span class="item-sub text-subtle">
            <template v-if="r.author">{{ t('software.plugins.By', { author: r.author }) }}</template>
            <template v-if="r.author && r.downloads"> · </template>
            <template v-if="r.downloads">{{ t('software.plugins.Downloads', { n: compactNumber(r.downloads, locale) }) }}</template>
          </span>
        </div>
        <div class="item-actions">
          <span v-if="r.installed" class="badge badge-success"><icon name="check" />{{ t('software.plugins.Installed') }}</span>
          <btn v-else color="neutral" :disabled="disabled" @click="emit('install', r)" v-text="t('software.plugins.Install')" />
        </div>
      </li>
    </ul>
  </div>
</template>
