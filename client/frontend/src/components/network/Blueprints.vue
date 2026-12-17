<script setup>
// Blueprints: a compact list, and an editor with a plain header, sections for
// config patches and plugin auto-update, and the spec JSON under Advanced.
import { computed, inject, nextTick, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Ace from '@/components/ui/Ace.vue'
import Icon from '@/components/ui/Icon.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import AutoUpdateEditor from './AutoUpdateEditor.vue'
import BlueprintInputsEditor from './BlueprintInputsEditor.vue'
import AutoUpdateStatus from './AutoUpdateStatus.vue'
import BlueprintTemplates from './BlueprintTemplates.vue'
import { appendPatch } from '@/utils/network'
import { parseSpec } from '@/utils/networkAutoUpdate'
import { blueprintSummary, configPatches, removePatch } from '@/utils/networkBlueprint'

const { rows, net, l, edit, run, preview } = inject('network')
const { t } = useI18n()
const items = ref([]),
  draft = ref(),
  text = ref(''),
  status = ref(),
  dialog = ref(),
  copy = ref({}),
  files = ref([]),
  plugins = ref([])
const variable = '{{ .Server.Name }}',
  secret = '{{ secret "name" }}'
const load = () =>
  run(async () => {
    items.value = (await net.getBlueprints()) || []
  })
onMounted(load)

function open(item) {
  run(async () => {
    const data = item
      ? await net.getBlueprint(item.id)
      : {
          name: '',
          spec: {
            software: { type: 'paper', version: '' },
            plugins: [],
            config: [],
            proxy: { register: [] },
            access: { mode: 'open', groups: [] },
            groups: [],
            temporary: { enabled: false }
          }
        }
    draft.value = data
    text.value = JSON.stringify(data.spec || {}, null, 2)
  })
}
const validName = computed(() => /^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$/.test(draft.value?.name || ''))
function save() {
  run(async () => {
    const { id, name, description, display } = draft.value
    const data = { name, description, spec: JSON.parse(text.value), ...(display !== undefined ? { display } : {}) }
    preview(name, data, async () => {
      await (id ? net.updateBlueprint(id, data) : net.createBlueprint(data))
      draft.value = null
      load()
    })
  })
}

// the spec as the sections read it; null while the JSON does not parse
const spec = computed(() => parseSpec(text.value))
const patches = computed(() => configPatches(spec.value))
function change(fn) {
  const next = parseSpec(text.value)
  if (next && fn(next) !== false) text.value = JSON.stringify(next, null, 2)
}
const adding = ref(null)
function startAdd() {
  adding.value = { path: patches.value[0]?.path || 'server.properties', key: '', value: '' }
}
function add() {
  const { path, key, value } = adding.value
  run(async () => {
    change((s) => {
      if (!appendPatch(s, true, path.trim(), key.trim(), value)) throw new Error(l('patchConflict'))
    })
    adding.value = null
  })
}

// import files and plugins from a running server
function source(server) {
  copy.value = { server, files: [], plugins: [] }
  files.value = []
  plugins.value = []
  if (!server) return
  run(async () => {
    const [f, m] = await Promise.all([net.getKeyFiles(server), net.getMember(server)])
    if (copy.value.server === server) {
      files.value = f
      plugins.value = m.detection?.plugins || m.plugins || []
    }
  })
}
// delete: servers made from the blueprint keep running, only the recipe goes
const deleting = ref(false),
  deleteDialog = ref()
const usedBy = computed(() => (draft.value?.id ? rows.value.filter((r) => r.blueprintId === draft.value.id).length : 0))
async function askDelete() {
  deleting.value = true
  await nextTick()
  deleteDialog.value?.showModal()
}
function removeBlueprint() {
  const id = draft.value.id
  run(async () => {
    await net.deleteBlueprint(id)
    deleteDialog.value?.close()
    draft.value = null
    load()
  })
}

function importFiles() {
  dialog.value.close()
  const id = draft.value.id,
    data = copy.value
  preview(l('import'), data, async () => {
    await net.importBlueprint(id, data)
    open({ id })
  })
}
</script>
<template>
  <template v-if="!draft">
    <div v-if="edit" class="nw-head nw-bp-actions">
      <Btn color="primary" @click="open()">{{ l('newBlueprint') }}</Btn>
      <BlueprintTemplates
        @created="
          (b) => {
            load()
            status?.load()
            open(b)
          }
        "
      />
    </div>
    <section v-if="items.length" class="nw-panel">
      <ul class="nw-rows nw-bp-list">
        <li v-for="b in items" :key="b.id">
          <button type="button" class="nw-bp-row" data-shot="blueprint" @click="open(b)">
            <SoftwareIcon :software="b.spec?.software?.type" :size="22" />
            <span class="nw-row-main">
              <span class="nw-row-title">{{ b.display || b.name }}</span>
              <span v-if="b.description" class="nw-meta nw-ellipsis">{{ b.description }}</span>
            </span>
            <span class="nw-bp-facts">
              <span class="nw-meta">{{ [blueprintSummary(b).software, blueprintSummary(b).version].filter(Boolean).join(' ') }}</span>
              <span v-if="blueprintSummary(b).plugins" class="nw-meta">{{ t('network.pluginCount', blueprintSummary(b).plugins) }}</span>
              <span v-if="blueprintSummary(b).autoUpdate" class="nw-badge ok">{{ l('autoUpdateShort') }}</span>
              <span v-if="blueprintSummary(b).temporary" class="nw-badge">{{ l('temporary') }}</span>
            </span>
            <Icon name="chevron-right" />
          </button>
        </li>
      </ul>
    </section>
    <p v-else class="nw-empty">{{ l('noBlueprints') }}</p>
    <AutoUpdateStatus ref="status" class="nw-bp-status" />
  </template>

  <template v-else>
    <header class="nw-bp-head">
      <button type="button" class="nw-link quiet nw-bp-back" @click="draft = null">
        <Icon name="chevron-left" />{{ l('blueprints') }}
      </button>
      <div class="nw-bp-title">
        <h2 class="nw-ellipsis">{{ draft.display || draft.name || l('newBlueprint') }}</h2>
        <div class="nw-bp-title-actions">
          <Btn v-if="edit && draft.id" class="nw-bp-import" @click="source(''); dialog.showModal()">{{ l('import') }}</Btn>
          <Btn class="nw-bp-cancel" @click="draft = null">{{ l(edit ? 'cancel' : 'close') }}</Btn>
          <Btn v-if="edit" color="primary" :disabled="!validName || !spec" @click="save">{{ l('review') }}</Btn>
        </div>
      </div>
    </header>

    <section class="nw-panel">
      <div class="nw-panel-body nw-form-grid nw-bp-fields">
        <label class="nw-field">
          <span>{{ l('name') }}</span>
          <input v-model="draft.name" :disabled="!edit" spellcheck="false" :aria-invalid="!!draft.name && !validName" />
        </label>
        <label class="nw-field">
          <span>{{ l('description') }}</span>
          <input v-model="draft.description" :disabled="!edit" />
        </label>
      </div>
    </section>

    <section class="nw-panel">
      <header class="nw-panel-head">
        <h2>{{ l('configPatches') }}</h2>
        <span class="nw-spacer" />
        <button v-if="edit && spec && !adding" type="button" class="nw-link" @click="startAdd">+ {{ l('addPatch') }}</button>
      </header>
      <p v-if="!spec" class="nw-panel-body nw-meta">{{ l('autoUpdateFixJson') }}</p>
      <template v-else>
        <div v-for="f in patches" :key="f.path" class="nw-bp-file">
          <div class="nw-bp-file-name">{{ f.path }}</div>
          <ul class="nw-bp-patches">
            <li v-for="p in f.patches" :key="p.index">
              <span class="nw-bp-key">{{ p.key }}</span>
              <span class="nw-bp-value nw-ellipsis" :title="p.value">{{ p.value }}</span>
              <span v-if="p.op !== 'set'" class="nw-badge">{{ p.op }}</span>
              <button
                v-if="edit"
                type="button"
                class="nw-link quiet nw-bp-remove"
                :aria-label="t('network.removePatch', { key: p.key })"
                @click="change((s) => removePatch(s, f.path, p.index))"
              >
                <Icon name="close" />
              </button>
            </li>
            <li v-if="f.other" class="nw-meta">{{ l('wholeFile') }}</li>
          </ul>
        </div>
        <p v-if="!patches.length && !adding" class="nw-panel-body nw-meta">{{ l('noPatches') }}</p>
        <form v-if="adding" class="nw-bp-add" @submit.prevent="adding.key && add()">
          <label class="nw-field">
            <span>{{ l('path') }}</span>
            <input v-model="adding.path" list="nw-bp-paths" spellcheck="false" />
          </label>
          <label class="nw-field">
            <span>{{ l('key') }}</span>
            <input v-model="adding.key" placeholder="motd" spellcheck="false" />
          </label>
          <label class="nw-field">
            <span>{{ l('value') }}</span>
            <input v-model="adding.value" :placeholder="variable" spellcheck="false" />
          </label>
          <div class="nw-bp-add-actions">
            <button type="button" class="nw-link quiet" @click="adding = null">{{ l('cancel') }}</button>
            <Btn type="submit" :disabled="!adding.key || !adding.path">{{ l('addPatch') }}</Btn>
          </div>
          <datalist id="nw-bp-paths">
            <option v-for="f in patches" :key="f.path" :value="f.path" />
          </datalist>
          <small class="nw-meta nw-bp-vars">
            {{ l('variables') }} <code>{{ variable }}</code> · <code>{{ secret }}</code>
          </small>
        </form>
      </template>
    </section>

    <BlueprintInputsEditor v-model="text" class="nw-bp-section" />

    <AutoUpdateEditor v-model="text" class="nw-bp-auto" />

    <details class="nw-disclosure nw-panel nw-bp-json">
      <summary>{{ l('advancedJson') }}</summary>
      <Ace v-model="text" file="spec.json" class="editor" :read-only="!edit" />
    </details>

    <section v-if="edit && draft.id" class="nw-panel nw-bp-delete">
      <div class="nw-panel-body">
        <div class="nw-row-main">
          <span class="nw-row-title">{{ l('deleteBlueprint') }}</span>
          <span class="nw-meta">{{ l('deleteBlueprintHint') }}</span>
        </div>
        <Btn color="error" @click="askDelete">{{ l('delete') }}</Btn>
      </div>
    </section>

    <dialog v-if="deleting" ref="deleteDialog" class="box confirm" @close="deleting = false">
      <h2>{{ t('network.deleteBlueprintTitle', { name: draft.display || draft.name }) }}</h2>
      <p>{{ t('network.deleteBlueprintUsed', usedBy) }}</p>
      <div class="bar end">
        <Btn @click="deleteDialog.close()">{{ l('cancel') }}</Btn>
        <Btn color="error" @click="removeBlueprint">{{ l('deleteBlueprint') }}</Btn>
      </div>
    </dialog>

    <dialog ref="dialog" class="nw-sheet">
      <header>
        <h2>{{ l('import') }}</h2>
        <button type="button" class="nw-close" :aria-label="l('close')" @click="dialog.close()"><Icon name="close" /></button>
      </header>
      <div class="nw-sheet-body">
        <label class="nw-field">
          <span>{{ l('servers') }}</span>
          <select :value="copy.server" @change="source($event.target.value)">
            <option value="">—</option>
            <option v-for="r in rows" :key="r.serverId" :value="r.serverId">{{ r.name }}</option>
          </select>
        </label>
        <template v-if="files.length">
          <h3 class="nw-section-title">{{ l('files') }}</h3>
          <label v-for="f in files" :key="f.path" class="nw-check"><input v-model="copy.files" type="checkbox" :value="f.path" />{{ f.path }}</label>
        </template>
        <template v-if="plugins.length">
          <h3 class="nw-section-title">{{ l('plugins') }}</h3>
          <p class="nw-meta">{{ l('importPluginsHint') }}</p>
          <label v-for="p in plugins" :key="p.id" class="nw-check"><input v-model="copy.plugins" type="checkbox" :value="p.id" />{{ p.name }}</label>
        </template>
      </div>
      <footer>
        <Btn @click="dialog.close()">{{ l('close') }}</Btn>
        <Btn color="primary" :disabled="!copy.server" @click="importFiles">{{ l('review') }}</Btn>
      </footer>
    </dialog>
  </template>
</template>
<style scoped lang="scss">
.nw-bp-actions {
  display: flex;
  gap: 8px;
  margin-bottom: 16px;
}
.nw-bp-actions :deep(.button) {
  width: auto;
  margin: 0;
}
.nw-bp-list > li {
  padding: 0 !important;
}
.nw-bp-row {
  display: flex;
  align-items: center;
  gap: 14px;
  width: 100%;
  padding: 12px 16px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.nw-bp-row:hover {
  background: var(--surface-hover);
}
.nw-bp-row .nw-row-main {
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1;
  min-width: 0;
}
.nw-bp-facts {
  display: flex;
  align-items: center;
  gap: 12px;
  flex: none;
}
.nw-bp-row > :deep(.icon) {
  color: var(--fg-subtle);
}
.nw-bp-status {
  margin-top: 16px;
}
.nw-bp-head {
  margin-bottom: 16px;
}
.nw-bp-back {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  margin-bottom: 6px;
  padding: 0;
}
.nw-bp-title {
  display: flex;
  align-items: center;
  gap: 8px 16px;
  min-width: 0;
}
.nw-bp-title h2 {
  margin: 0;
  font-size: var(--text-md);
  flex: 1;
  min-width: 0;
}
.nw-bp-title-actions {
  display: flex;
  gap: 8px;
  flex: none;
}
.nw-bp-section {
  margin-bottom: 16px;
}
.nw-bp-fields {
  grid-template-columns: 1fr 2fr;
}
.nw-bp-file {
  border-top: 1px solid var(--border);
  padding: 10px 16px;
}
.nw-bp-file-name {
  font-size: var(--text-sm);
  font-weight: var(--weight-medium);
  color: var(--fg);
  margin-bottom: 4px;
}
.nw-bp-patches {
  list-style: none;
  margin: 0;
  padding: 0;
}
.nw-bp-patches li {
  display: grid;
  grid-template-columns: minmax(120px, 260px) minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 12px;
  min-height: 32px;
  font-size: var(--text-sm);
}
.nw-bp-key {
  color: var(--fg-muted);
  overflow-wrap: anywhere;
}
.nw-bp-value {
  color: var(--fg);
}
.nw-bp-remove {
  padding: 4px;
}
.nw-bp-add {
  display: grid;
  grid-template-columns: 1fr 1fr 1.4fr auto;
  align-items: end;
  gap: 12px;
  padding: 12px 16px 14px;
  border-top: 1px solid var(--border);
  background: var(--surface-inset);
}
.nw-bp-add-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  height: var(--control-height);
}
.nw-bp-vars {
  grid-column: 1 / -1;
}
.nw-bp-auto {
  margin-bottom: 16px;
}
.nw-bp-delete {
  margin-top: 16px;
}
.nw-bp-delete .nw-panel-body {
  display: flex;
  align-items: center;
  gap: 16px;
}
.nw-bp-delete .nw-row-main {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
}
.nw-bp-delete :deep(.button) {
  width: auto;
  margin: 0;
  flex: none;
}
.nw-bp-json > summary {
  padding: 12px 16px !important;
}
.nw-bp-json :deep(.editor) {
  border-top: 1px solid var(--border);
}
.nw-check {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 3px 0;
  font-size: var(--text-sm);
  overflow-wrap: anywhere;
}
@media (max-width: 760px) {
  .nw-bp-facts .nw-meta {
    display: none;
  }
  .nw-bp-fields,
  .nw-bp-add {
    grid-template-columns: 1fr;
  }
  .nw-bp-title {
    flex-wrap: wrap;
  }
  .nw-bp-title h2 {
    flex-basis: 100%;
  }
  .nw-bp-title-actions {
    width: 100%;
  }
  .nw-bp-title-actions :deep(.button) {
    flex: 1;
  }
  // the back link above already leaves the editor
  .nw-bp-cancel {
    display: none;
  }
  .nw-bp-file {
    padding: 8px 12px 8px 16px;
  }
  .nw-bp-patches li {
    grid-template-columns: minmax(0, 1fr) auto auto;
    column-gap: 8px;
    row-gap: 0;
    padding: 6px 0;
    min-height: 0;
  }
  .nw-bp-patches li + li {
    border-top: 1px solid var(--border);
  }
  .nw-bp-key {
    grid-column: 1;
    grid-row: 1;
    font-size: var(--text-xs);
  }
  .nw-bp-value {
    grid-column: 1;
    grid-row: 2;
  }
  .nw-bp-patches .nw-badge {
    grid-column: 2;
    grid-row: 1 / span 2;
  }
  .nw-bp-remove {
    grid-column: 3;
    grid-row: 1 / span 2;
  }
}
</style>
