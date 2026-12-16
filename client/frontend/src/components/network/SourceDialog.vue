<script setup>
// "Change source" for one plugin: where updates come from now (resolve), the
// catalog candidates, and "Use this source from now on" (a remembered
// mapping, for one software or all of them).
import { computed, inject, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import { mappingFor, mappingRequest, platformKeys, sourceLabel, sourceText, validMapping } from '@/utils/networkPluginUpdates'

const props = defineProps({
  plugin: { type: String, required: true },
  name: { type: String, default: '' },
  logical: { type: String, default: '' },
  // servers that have the plugin: [{ serverId, software, installed }]
  servers: { type: Array, default: () => [] },
  mappings: { type: Array, default: () => [] }
})
const emit = defineEmits(['close', 'saved'])
const { net, l, edit } = inject('network')
const { t } = useI18n()
const dialog = ref()

const softwares = computed(() => [...new Set(props.servers.map((s) => s.software).filter(Boolean))].sort())
// '' remembers the source for every software; otherwise the software's first platform key
const scope = ref(softwares.value.length === 1 ? platformKeys(softwares.value[0])[0] || '' : '')
const scopeSoftware = computed(() => softwares.value.find((s) => platformKeys(s)[0] === scope.value) || '')
const remembered = computed(() =>
  props.mappings.filter((m) => m.plugin === props.plugin.toLowerCase() || (props.logical && m.plugin === props.logical))
)
const current = computed(() => (scopeSoftware.value ? mappingFor(props.mappings, props.plugin, scopeSoftware.value, props.logical) : null))

const result = ref(null),
  loading = ref(false),
  error = ref(''),
  picked = ref(null),
  manual = ref({ source: 'modrinth', id: '', asset: '' }),
  manualOpen = ref(false),
  saving = ref(false)
const key = (c) => c && c.source + ':' + c.id + ':' + (c.asset || '')

let request = 0
async function resolve() {
  const mine = ++request
  loading.value = true
  error.value = ''
  const server = props.servers.find((s) => !scopeSoftware.value || s.software === scopeSoftware.value) || props.servers[0]
  try {
    const [res] = await net.resolvePlugins([{ plugin: props.plugin, name: props.name, serverId: server?.serverId }], { search: true, versions: true })
    if (mine !== request) return
    result.value = res || null
    picked.value = res?.candidates?.[0] || null
    manualOpen.value = !res?.candidates?.length
  } catch (e) {
    if (mine === request) error.value = e.msg || e.message || l('failed')
  } finally {
    if (mine === request) loading.value = false
  }
}
onMounted(() => {
  dialog.value.showModal()
  resolve()
})
watch(scope, resolve)

const choice = computed(() => (manualOpen.value && manual.value.id.trim() ? { ...manual.value, id: manual.value.id.trim() } : picked.value))
const ready = computed(() => edit && !!choice.value && validMapping(choice.value) && !saving.value)
const byText = (r) => (r?.by && r.by !== 'none' ? l('by.' + r.by) : '')

async function save() {
  saving.value = true
  error.value = ''
  try {
    await net.setPluginMapping(props.plugin, mappingRequest(choice.value, scope.value))
    emit('saved')
    dialog.value.close()
  } catch (e) {
    error.value = e.msg || e.message || l('failed')
  } finally {
    saving.value = false
  }
}
async function forget(m) {
  error.value = ''
  try {
    await net.deletePluginMapping(m.plugin, m.platform || '')
    emit('saved')
    resolve()
  } catch (e) {
    error.value = e.msg || e.message || l('failed')
  }
}
const scopeLabel = (p) => (p ? t('network.sourceForSoftware', { software: softwares.value.find((s) => platformKeys(s)[0] === p) || p }) : l('sourceForAll'))
</script>
<template>
  <dialog ref="dialog" class="nw-sheet nw-source" data-shot="source-dialog" @close="emit('close')">
    <header>
      <div>
        <h2>{{ t('network.sourceTitle', { name: name || plugin }) }}</h2>
        <p class="nw-meta">{{ t('network.onServers', { n: servers.length }, servers.length) }}</p>
      </div>
      <button type="button" class="nw-close" :aria-label="l('close')" @click="dialog.close()"><Icon name="close" /></button>
    </header>
    <div class="nw-sheet-body">
      <label v-if="softwares.length > 1 || scope" class="nw-field">
        <span>{{ l('sourceAppliesTo') }}</span>
        <select v-model="scope" class="nw-select">
          <option value="">{{ l('sourceForAll') }}</option>
          <option v-for="s in softwares" :key="s" :value="platformKeys(s)[0]">{{ scopeLabel(platformKeys(s)[0]) }}</option>
        </select>
      </label>

      <section class="src-now">
        <h3 class="nw-section-title">{{ l('sourceNow') }}</h3>
        <p v-if="loading" class="nw-meta">{{ t('network.findingPlugin', { name: name || plugin }) }}</p>
        <template v-else-if="result">
          <p v-if="result.source" class="src-line">
            <strong>{{ sourceText(result.source) }}</strong>
            <span v-if="result.source.asset" class="nw-meta">{{ result.source.asset }}</span>
            <span class="nw-meta">{{ byText(result) }}</span>
          </p>
          <p v-else class="src-line nw-meta">{{ l('noSourceYet') }}</p>
          <p v-if="result.message" class="nw-meta">{{ result.message }}</p>
        </template>
      </section>

      <section v-if="!loading && result?.candidates?.length">
        <h3 class="nw-section-title">{{ l('sourceCandidates') }}</h3>
        <ul class="src-options" role="radiogroup">
          <li v-for="c in result.candidates" :key="key(c)">
            <label>
              <input type="radio" name="src-candidate" :checked="!manualOpen && key(picked) === key(c)" @change="(picked = c), (manualOpen = false)" />
              <span class="src-name">
                <span class="nw-ellipsis">{{ c.name || c.id }}</span>
                <span class="nw-meta nw-ellipsis">{{ sourceLabel(c.source) }} · {{ c.id }}<template v-if="c.author"> · {{ c.author }}</template></span>
              </span>
              <span v-if="result.source && key(c) === key(result.source)" class="nw-badge">{{ l('inUse') }}</span>
              <span class="src-latest nw-meta">
                <template v-if="c.latest">{{ c.latest.version || c.latest.number }}</template>
                <template v-else-if="c.error">{{ l('noRelease') }}</template>
              </span>
            </label>
          </li>
        </ul>
      </section>

      <details class="nw-disclosure src-manual" :open="manualOpen" @toggle="manualOpen = $event.target.open">
        <summary>{{ l('enterSource') }}</summary>
        <div class="src-manual-body">
          <label class="nw-field">
            <span>{{ l('catalog') }}</span>
            <select v-model="manual.source" class="nw-select">
              <option value="modrinth">Modrinth</option>
              <option value="hangar">Hangar</option>
              <option value="github">GitHub</option>
            </select>
          </label>
          <label class="nw-field">
            <span>{{ manual.source === 'github' ? l('githubRepo') : l('projectId') }}</span>
            <input v-model="manual.id" :placeholder="manual.source === 'github' ? 'owner/repo' : 'luckperms'" spellcheck="false" autocomplete="off" />
          </label>
          <label v-if="manual.source === 'github'" class="nw-field src-asset">
            <span>{{ l('assetPattern') }}</span>
            <input v-model="manual.asset" placeholder="^Plugin-.*\.jar$" spellcheck="false" autocomplete="off" />
          </label>
        </div>
      </details>

      <section v-if="remembered.length">
        <h3 class="nw-section-title">{{ l('rememberedSources') }}</h3>
        <ul class="src-remembered">
          <li v-for="m in remembered" :key="m.plugin + m.platform">
            <SoftwareIcon v-if="m.platform" :software="m.platform" :size="14" />
            <span class="nw-ellipsis">{{ sourceText(m) }}</span>
            <span class="nw-meta">{{ m.platform ? m.platform : l('sourceForAll') }}</span>
            <button v-if="edit" type="button" class="nw-link quiet" @click="forget(m)">{{ l('forget') }}</button>
          </li>
        </ul>
        <p v-if="current" class="nw-meta">{{ t('network.sourceInUse', { source: sourceText(current) }) }}</p>
      </section>
      <p v-if="error" class="nw-meta src-error" role="alert">{{ error }}</p>
    </div>
    <footer>
      <span class="nw-spacer" />
      <Btn @click="dialog.close()">{{ l('cancel') }}</Btn>
      <Btn v-if="edit" color="primary" :disabled="!ready" data-shot="use-source" @click="save">{{ l('useSource') }}</Btn>
    </footer>
  </dialog>
</template>
<style scoped lang="scss">
.src-line {
  display: flex;
  align-items: baseline;
  gap: 10px;
  flex-wrap: wrap;
  margin: 6px 0 0;
  color: var(--fg);
}
.src-now p {
  margin: 6px 0 0;
}
.src-options,
.src-remembered {
  list-style: none;
  margin: 6px 0 0;
  padding: 0;
}
.src-options label {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 6px;
  border-radius: var(--radius-sm);
  cursor: pointer;
  min-width: 0;
}
.src-options label:hover {
  background: var(--surface-hover);
}
.src-name {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
  color: var(--fg);
  font-size: var(--text-sm);
}
.src-latest {
  flex: none;
  font-variant-numeric: tabular-nums;
}
.src-manual {
  border: 1px solid var(--border);
  border-radius: var(--radius-md);
}
.src-manual > summary {
  padding: 10px 12px !important;
  font-size: var(--text-sm);
}
.src-manual-body {
  display: grid;
  grid-template-columns: 140px minmax(0, 1fr);
  gap: 12px;
  padding: 0 12px 12px;
}
.src-asset {
  grid-column: 1 / -1;
}
.src-remembered li {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 32px;
  font-size: var(--text-sm);
  color: var(--fg);
}
.src-remembered .nw-meta {
  margin-left: auto;
}
.src-error {
  color: var(--error);
}
@media (max-width: 600px) {
  .src-manual-body {
    grid-template-columns: 1fr;
  }
}
</style>
