<script setup>
// Install or remove one plugin, started from that plugin: the servers, the
// catalog project and the version are filled in. The source comes from
// POST /plugins/resolve (remembered mapping, registry, catalog search);
// picking another source or uploading a jar stays under "Change source".
// Updates go through the plugin-update action on the Updates tab instead.
import { computed, inject, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import { pluginRequest, targetsFor } from '@/utils/networkPlugins'
import { sourceLabel } from '@/utils/networkPluginUpdates'

const props = defineProps({
  plugin: { type: Object, required: true },
  operation: { type: String, required: true },
  servers: { type: Array, default: () => null }
})
const emit = defineEmits(['close'])
const { net, rows, l, plan, run, preview } = inject('network')
const { t } = useI18n()
const dialog = ref()
const install = computed(() => props.operation === 'plugin-install')
const remove = computed(() => props.operation === 'plugin-remove')

// servers the action can target: those with the plugin, or without it for an install
const candidates = computed(() =>
  rows.value
    .filter((r) => (install.value ? !props.plugin.servers.includes(r.serverId) : props.plugin.servers.includes(r.serverId)))
    .map((r) => ({ ...r, current: props.plugin.installs.find((i) => i.serverId === r.serverId)?.version }))
)
const chosen = ref(props.servers ? [...props.servers] : targetsFor(props.plugin, props.operation))
const restart = ref('none')

// where the jar comes from
const resolving = ref(false),
  options = ref([]),
  resolved = ref(false),
  project = ref(null),
  versions = ref([]),
  version = ref(''),
  catalog = ref('modrinth'),
  query = ref(props.plugin.name),
  artifact = ref(''),
  progress = ref(null),
  jarInput = ref()
const platform = computed(() => {
  const counts = Object.groupBy(rows.value.filter((r) => chosen.value.includes(r.serverId)), (r) => r.software)
  return Object.entries(counts).sort((a, b) => b[1].length - a[1].length)[0]?.[0]
})
const softwares = computed(() => new Set(rows.value.filter((r) => chosen.value.includes(r.serverId)).map((r) => r.software)))

let request = 0
function choose(candidate) {
  const mine = ++request
  project.value = candidate
  version.value = ''
  versions.value = []
  if (!candidate) return
  run(async () => {
    const list = await net.getPluginVersions(candidate.source || catalog.value, candidate.id, platform.value ? { platform: platform.value } : {})
    if (mine !== request) return
    versions.value = list?.versions || list || []
    version.value = versions.value[0] ? versions.value[0].id || versions.value[0].version : ''
  })
}
async function lookup() {
  resolving.value = true
  await run(async () => {
    const [res] = await net.resolvePlugins([{ plugin: props.plugin.id, name: props.plugin.name, software: platform.value }], { search: true, versions: false })
    options.value = res?.candidates || []
    resolved.value = !!res?.source
    choose(options.value[0] || null)
  })
  resolving.value = false
}
function search() {
  run(async () => {
    const r = await net.searchPlugins({ source: catalog.value, q: query.value })
    options.value = (r?.results || r || []).map((c) => ({ source: catalog.value, ...c }))
    resolved.value = false
    choose(options.value[0] || null)
  })
}
watch(platform, (now, before) => {
  if (now !== before && project.value) choose(project.value)
})
function upload(file) {
  if (!file) return
  preview(l('upload'), { name: file.name, size: file.size }, async () => {
    progress.value = 0
    try {
      artifact.value = (
        await net.uploadArtifact(file, (e) => {
          progress.value = Math.round((e.loaded * 100) / file.size)
        })
      ).sha256
    } finally {
      progress.value = null
    }
  })
}
onMounted(() => {
  dialog.value.showModal()
  if (!remove.value) lookup()
})
const ready = computed(
  () => chosen.value.length && (remove.value || artifact.value || (project.value && version.value))
)
function submit() {
  const request = pluginRequest({
    operation: props.operation,
    plugin: props.plugin.id,
    servers: chosen.value,
    restart: restart.value,
    artifact: artifact.value,
    source: project.value && { type: project.value.source || catalog.value, id: project.value.id, version: version.value }
  })
  dialog.value.close()
  emit('close')
  plan(props.operation, request)
}
const verb = computed(() => ({ 'plugin-install': 'installOn', 'plugin-upgrade': 'updateOn', 'plugin-remove': 'removeFrom' })[props.operation])
const versionLabel = (v) => v.version || v.name || v.id || v
</script>
<template>
  <dialog ref="dialog" class="nw-sheet plugin-action" @close="emit('close')">
    <header>
      <div>
        <h2>{{ t('network.' + verb, { name: plugin.name }) }}</h2>
        <p class="nw-meta">{{ chosen.length ? t('network.serverCount', chosen.length) : l('chooseServers') }}</p>
      </div>
      <button type="button" class="nw-close" :aria-label="l('close')" @click="dialog.close()"><Icon name="close" /></button>
    </header>
    <div class="nw-sheet-body">
      <section>
        <div class="pa-head">
          <h3 class="nw-section-title">{{ l('servers') }}</h3>
          <span class="nw-spacer" />
          <button type="button" class="nw-link" @click="chosen = candidates.map((c) => c.serverId)">{{ l('all') }}</button>
          <button type="button" class="nw-link quiet" @click="chosen = []">{{ l('clear') }}</button>
        </div>
        <p v-if="!candidates.length" class="nw-meta">{{ l('noMatches') }}</p>
        <ul class="pa-servers">
          <li v-for="c in candidates" :key="c.serverId">
            <label>
              <input v-model="chosen" type="checkbox" :value="c.serverId" />
              <SoftwareIcon :software="c.software" :size="15" />
              <span class="nw-ellipsis">{{ c.name }}</span>
              <span v-if="c.current" class="nw-meta" :class="{ behind: plugin.behind.includes(c.serverId) }">{{ c.current }}</span>
            </label>
          </li>
        </ul>
      </section>

      <section v-if="!remove" class="pa-source">
        <h3 class="nw-section-title">{{ l('version') }}</h3>
        <p v-if="artifact" class="pa-line">
          {{ l('uploadedJar') }} <span class="nw-meta">{{ artifact.slice(0, 12) }}</span>
          <button type="button" class="nw-link" @click="artifact = ''">{{ l('clear') }}</button>
        </p>
        <template v-else>
          <p v-if="resolving" class="nw-meta">{{ t('network.findingPlugin', { name: plugin.name }) }}</p>
          <template v-else-if="project">
            <div class="pa-version">
              <select v-model="version" class="nw-select" :aria-label="l('version')" :disabled="!versions.length">
                <option v-if="!versions.length" value="">{{ l('loading') }}</option>
                <option v-for="v in versions" :key="v.id || v.version" :value="v.id || v.version">{{ versionLabel(v) }}</option>
              </select>
              <span class="nw-meta">{{ t('network.fromSource', { name: project.name || project.title || project.id, source: sourceLabel(project.source || catalog) }) }}</span>
            </div>
            <p v-if="softwares.size > 1" class="nw-meta">{{ l('mixedSoftwareHint') }}</p>
          </template>
          <p v-else class="nw-meta">{{ t('network.notFound', { name: plugin.name }) }}</p>
        </template>
        <details class="nw-disclosure pa-change" :open="!resolving && !project && !artifact">
          <summary>{{ l('changeSource') }}</summary>
          <div class="pa-change-body">
            <div class="pa-search">
              <select v-model="catalog" class="nw-select" :aria-label="l('catalog')">
                <option value="modrinth">Modrinth</option>
                <option value="hangar">Hangar</option>
              </select>
              <input v-model="query" class="nw-search" type="search" :aria-label="l('search')" @keyup.enter="search" />
              <Btn @click="search">{{ l('search') }}</Btn>
            </div>
            <ul v-if="options.length" class="pa-options">
              <li v-for="o in options" :key="(o.source || catalog) + o.id">
                <label>
                  <input type="radio" name="pa-project" :checked="project?.id === o.id && (project?.source || catalog) === (o.source || catalog)" @change="choose(o)" />
                  <span>{{ o.name || o.title || o.id }}</span>
                  <span class="nw-meta">{{ sourceLabel(o.source || catalog) }}<template v-if="o.author"> · {{ o.author }}</template></span>
                </label>
              </li>
            </ul>
            <div class="pa-upload">
              <input ref="jarInput" type="file" accept=".jar" hidden @change="upload($event.target.files[0]); $event.target.value = ''" />
              <Btn :disabled="progress != null" @click="jarInput.click()">{{ l('chooseJar') }}</Btn>
              <progress v-if="progress != null" :value="progress" max="100" />
              <span class="nw-meta">{{ l('uploadHint') }}</span>
            </div>
          </div>
        </details>
      </section>
    </div>
    <footer>
      <label class="pa-restart">
        <span class="nw-meta">{{ l('policy') }}</span>
        <select v-model="restart" class="nw-select sm">
          <option v-for="v in ['none', 'restart', 'when-empty']" :key="v" :value="v">{{ l(v) }}</option>
        </select>
      </label>
      <span class="nw-spacer" />
      <Btn @click="dialog.close()">{{ l('cancel') }}</Btn>
      <Btn color="primary" :disabled="!ready" @click="submit">{{ l('review') }}</Btn>
    </footer>
  </dialog>
</template>
<style scoped lang="scss">
.pa-head {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 8px;
}
.pa-servers {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(260px, 100%), 1fr));
  gap: 2px 12px;
  max-height: 260px;
  overflow: auto;
}
.pa-servers label,
.pa-options label {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 4px;
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  color: var(--fg);
  cursor: pointer;
  flex-wrap: nowrap;
  min-width: 0;
}
.pa-servers label:hover,
.pa-options label:hover {
  background: var(--surface-hover);
}
.pa-servers .nw-meta {
  margin-left: auto;
}
.pa-servers .behind {
  color: var(--warning);
}
.pa-source {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.pa-version {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.pa-version .nw-select {
  min-width: 160px;
}
.pa-line {
  display: flex;
  gap: 8px;
  align-items: center;
  color: var(--fg);
}
.pa-change {
  border: 1px solid var(--border);
  border-radius: var(--radius-md);
}
.pa-change > summary {
  padding: 10px 12px !important;
  font-size: var(--text-sm);
}
.pa-change-body {
  padding: 0 12px 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.pa-search {
  display: flex;
  gap: 8px;
}
.pa-search .nw-search {
  flex: 1;
  min-width: 0;
}
.pa-options {
  list-style: none;
  margin: 0;
  padding: 0;
}
.pa-options .nw-meta {
  margin-left: auto;
}
.pa-upload {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.pa-restart {
  display: flex;
  align-items: center;
  gap: 8px;
}
</style>
