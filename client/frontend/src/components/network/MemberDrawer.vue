<script setup>
// One network server in a side sheet: where it is reachable (its proxies,
// and adding it to more), the facts, then plugins, settings and key files
// folded away until needed.
import { computed, inject, nextTick, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import SoftwareIcon from './SoftwareIcon.vue'
import Ace from '@/components/ui/Ace.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { split, diff } from '@/utils/network'
import { shortVersion } from '@/utils/serverSoftware'
import { isProxyMember, missingProxies, needsRestart, proxyKey, proxyRegisterRequest, validProxyName } from '@/utils/networkProxyAdd'
import { moveTargets, networkMoveRequest } from '@/utils/serverMove'

const props = defineProps({
  member: { type: Object, required: true },
  // 'proxy' opens the sheet with the add-to-proxy form shown, 'move' with the
  // move form
  focus: { type: String, default: '' }
})
const emit = defineEmits(['close'])
const { overview, net, exclude, run, l, edit, preview, plan, has, api } = inject('network')
const { t } = useI18n()
const id = props.member.serverId

const dialog = ref(),
  detail = ref({}),
  files = ref([]),
  file = ref(),
  raw = ref(''),
  patches = ref({}),
  mode = ref('raw')

// --- facts
const proxies = computed(() => overview.value?.proxies || [])
const onProxies = computed(() => (props.member.onProxies || []).map((p) => proxies.value.find((x) => x.serverId === p) || { serverId: p, name: p }))
const status = computed(() => {
  const m = props.member
  if (m.running == null) return l('unknown')
  if (!m.running) return l('offline')
  return m.players != null ? t('network.onlinePlayers', { n: m.players, max: m.maxPlayers ?? '?' }) : l('online')
})
const facts = computed(() => {
  const m = props.member
  const d = detail.value.detection || {}
  return [
    [l('software'), [m.software, m.version, d.build && t('network.buildShort', { build: shortVersion(d.build) })].filter(Boolean).join(' ')],
    [l('jarFile'), d.jar || m.jar],
    [l('node'), m.nodeName],
    [l('address'), (m.ip && m.ip !== '0.0.0.0' ? m.ip : '') + ':' + m.port],
    [l('role'), l('memberRoles.' + (m.role || 'detected'))],
    [l('access'), m.access],
    [l('groups'), (m.groups || []).join(', ')]
  ].filter(([, v]) => v)
})
const guessed = computed(() => props.member.confidence && props.member.confidence !== 'high')
const plugins = computed(() => detail.value.detection?.plugins || detail.value.plugins || [])

// --- add to proxy
const isProxy = isProxyMember(props.member)
const missing = computed(() => missingProxies(props.member, proxies.value))
const adding = ref(false)
const addForm = ref({ proxies: [], name: proxyKey(props.member), tryList: false, restart: 'none' })
function startAdd() {
  addForm.value = { proxies: missing.value.map((p) => p.serverId), name: proxyKey(props.member), tryList: false, restart: 'none' }
  adding.value = true
}
const restartMatters = computed(() => needsRestart(proxies.value, addForm.value.proxies))
const addRequest = computed(() => proxyRegisterRequest(props.member, addForm.value))
const nameError = computed(() => (addForm.value.name && !validProxyName(addForm.value.name) ? l('proxyKeyHint') : ''))
function reviewAdd() {
  if (!addRequest.value) return
  emit('close')
  plan('proxy-register', addRequest.value)
}

// --- move to another node (panel admins only, docs/features/server-move.md)
const canMove = edit && has('admin')
const moving = ref(false)
const nodes = ref([])
const moveForm = ref({ nodeId: '', start: 'auto', keepAddresses: false, restart: 'none' })
const targets = computed(() => moveTargets(nodes.value, props.member.nodeId))
const moveRequest = computed(() => networkMoveRequest(props.member, moveForm.value))
function startMove() {
  moving.value = true
  if (!nodes.value.length)
    run(async () => {
      nodes.value = (await api.node.list()) || []
    })
}
function reviewMove() {
  if (!moveRequest.value) return
  emit('close')
  plan('move', moveRequest.value)
}

// --- settings
const initial = { role: props.member.role || '', proxyName: props.member.proxyName || '', groups: props.member.groups || [], notes: props.member.notes || '' }
const form = ref({ ...initial, groups: [...initial.groups] })
const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(initial))
function update() {
  const data = { ...form.value }
  preview(props.member.name, data, async () => {
    await net.updateMember(id, data)
    emit('close')
  })
}

// --- key files
function load(path) {
  run(async () => {
    file.value = await net.getKeyFile(id, path)
    raw.value = file.value.raw
    patches.value = {}
    mode.value = 'raw'
  })
}
const fileDirty = computed(() => (mode.value === 'raw' ? file.value && raw.value !== file.value.raw : Object.keys(patches.value).length > 0))
function save() {
  const path = file.value.path,
    data =
      mode.value === 'raw'
        ? { raw: raw.value }
        : { patches: Object.entries(patches.value).map(([path, value]) => ({ op: 'set', path, value })) }
  preview(path, data.raw !== undefined ? diff({ before: file.value.raw, after: data.raw }) : data, async () => {
    await net.saveKeyFile(id, path, data)
    load(path)
  })
}

onMounted(() => {
  dialog.value.showModal()
  if (props.focus === 'proxy' && edit && missing.value.length) startAdd()
  if (props.focus === 'move' && canMove) startMove()
  run(async () => {
    detail.value = await net.getMember(id)
  })
  run(async () => {
    files.value = await net.getKeyFiles(id)
  })
})
watch(adding, (v) => v && nextTick(() => dialog.value?.querySelector('.nw-member-add input[type=checkbox]')?.focus()))
</script>
<template>
  <dialog ref="dialog" class="nw-sheet nw-member" data-shot="member-sheet" @cancel.prevent="$emit('close')">
    <header>
      <SoftwareIcon :software="member.software" :version="member.version" :size="28" />
      <div class="nw-member-title">
        <h2 class="nw-ellipsis" :title="member.name">{{ member.name }}</h2>
        <p class="nw-meta">
          <span class="nw-dot" :class="{ up: member.running }" />
          {{ status }}<template v-if="member.nodeName"> · {{ member.nodeName }}</template> · {{ l('port') }} {{ member.port }}
        </p>
      </div>
      <router-link class="button text nw-member-open" :to="'/servers/view/' + (member.slug || member.serverId)">{{ l('openServer') }}</router-link>
      <button type="button" class="nw-close" :aria-label="l('close')" @click="$emit('close')"><Icon name="close" /></button>
    </header>

    <div class="nw-sheet-body">
      <section v-if="!isProxy" class="nw-member-section" :aria-label="l('proxies')">
        <div class="nw-member-head">
          <h3>{{ l('proxies') }}</h3>
          <span class="nw-spacer" />
          <Btn v-if="edit && missing.length && !adding" variant="text" @click="startAdd"><Icon name="plus" />{{ onProxies.length ? l('addToMoreProxies') : l('addToProxy') }}</Btn>
        </div>
        <ul v-if="onProxies.length" class="nw-member-proxies">
          <li v-for="p in onProxies" :key="p.serverId">
            <span class="nw-dot" :class="{ up: p.running }" />
            <span class="nw-ellipsis">{{ p.name }}</span>
            <span class="nw-meta nw-ellipsis">{{ member.proxyName }}</span>
          </li>
        </ul>
        <p v-else-if="!adding" class="nw-meta">{{ l('notOnProxy') }}</p>

        <form v-if="adding" class="nw-member-add" @submit.prevent="reviewAdd">
          <fieldset class="nw-member-choices">
            <legend>{{ l('addToWhich') }}</legend>
            <label v-for="p in missing" :key="p.serverId" class="nw-check-row">
              <input v-model="addForm.proxies" type="checkbox" :value="p.serverId" />
              <span>{{ p.name }}</span>
              <span class="nw-meta">{{ p.running ? (p.beaconlabs?.runtimeRegister ? l('joinsRightAway') : l('joinsAfterRestart')) : l('joinsOnStart') }}</span>
            </label>
          </fieldset>
          <label class="nw-field">
            <span>{{ l('proxyKey') }}</span>
            <input v-model.trim="addForm.name" spellcheck="false" autocapitalize="off" :aria-invalid="!!nameError" />
            <small>{{ nameError || l('proxyKeyHint') }}</small>
          </label>
          <label class="nw-check-row">
            <input v-model="addForm.tryList" type="checkbox" />
            <span>{{ l('tryList') }}</span>
          </label>
          <label v-if="restartMatters" class="nw-field">
            <span>{{ l('restartProxiesLabel') }}</span>
            <select v-model="addForm.restart">
              <option value="none">{{ l('none') }}</option>
              <option value="when-empty">{{ l('when-empty') }}</option>
              <option value="restart">{{ l('restart') }}</option>
            </select>
          </label>
          <div class="nw-member-actions">
            <Btn @click="adding = false">{{ l('cancel') }}</Btn>
            <Btn color="primary" :disabled="!addRequest" @click="reviewAdd">{{ l('review') }}</Btn>
          </div>
        </form>
      </section>

      <section v-if="canMove" class="nw-member-section" :aria-label="l('moveTitle')">
        <div class="nw-member-head">
          <h3>{{ l('node') }}</h3>
          <span class="nw-meta nw-ellipsis">{{ member.nodeName }}</span>
          <span class="nw-spacer" />
          <Btn v-if="!moving" variant="text" @click="startMove"><Icon name="node" />{{ l('moveAction') }}</Btn>
        </div>
        <form v-if="moving" class="nw-member-add nw-member-move" @submit.prevent="reviewMove">
          <p class="nw-meta">{{ l('moveHint') }}</p>
          <label class="nw-field">
            <span>{{ l('moveNode') }}</span>
            <select v-model="moveForm.nodeId">
              <option value="" disabled>—</option>
              <option v-for="n in targets" :key="n.id" :value="n.id">{{ n.name }}</option>
            </select>
            <small v-if="nodes.length && !targets.length">{{ l('moveNoNode') }}</small>
          </label>
          <label class="nw-field">
            <span>{{ l('moveStart') }}</span>
            <select v-model="moveForm.start">
              <option value="auto">{{ l('moveStartAuto') }}</option>
              <option value="yes">{{ t('common.Yes') }}</option>
              <option value="no">{{ t('common.No') }}</option>
            </select>
          </label>
          <label class="nw-check-row">
            <input v-model="moveForm.keepAddresses" type="checkbox" />
            <span>{{ l('moveKeepAddresses') }}</span>
          </label>
          <label v-if="!moveForm.keepAddresses" class="nw-field">
            <span>{{ l('restartProxiesLabel') }}</span>
            <select v-model="moveForm.restart">
              <option value="none">{{ l('none') }}</option>
              <option value="when-empty">{{ l('when-empty') }}</option>
              <option value="restart">{{ l('restart') }}</option>
            </select>
          </label>
          <div class="nw-member-actions">
            <Btn @click="moving = false">{{ l('cancel') }}</Btn>
            <Btn color="primary" :disabled="!moveRequest" @click="reviewMove">{{ l('review') }}</Btn>
          </div>
        </form>
      </section>

      <section class="nw-member-section" :aria-label="l('details')">
        <dl class="nw-member-facts">
          <div v-for="[k, v] in facts" :key="k">
            <dt>{{ k }}</dt>
            <dd class="nw-ellipsis" :title="v">{{ v }}</dd>
          </div>
        </dl>
        <p v-if="guessed" class="nw-meta">{{ l('guessedSoftware') }}</p>
        <p v-if="member.notes" class="nw-member-notes">{{ member.notes }}</p>
      </section>

      <details class="nw-disclosure nw-member-fold">
        <summary>{{ l('plugins') }} <span class="nw-count">{{ plugins.length || member.pluginCount || 0 }}</span></summary>
        <div class="nw-disclosure-body">
          <ul v-if="plugins.length" class="nw-member-plugins">
            <li v-for="p in plugins" :key="p.id || p.name">
              <span class="nw-ellipsis">{{ p.name }}</span>
              <span class="nw-meta">{{ shortVersion(p.version) }}</span>
            </li>
          </ul>
          <p v-else class="nw-meta">{{ l('noPlugins') }}</p>
        </div>
      </details>

      <details v-if="edit" class="nw-disclosure nw-member-fold">
        <summary>{{ l('settings') }}</summary>
        <div class="nw-disclosure-body">
          <div class="nw-form-grid">
            <label class="nw-field">
              <span>{{ l('role') }}</span>
              <select v-model="form.role">
                <option v-for="r in ['', 'backend', 'proxy', 'limbo', 'standalone']" :key="r" :value="r">{{ l('memberRoles.' + (r || 'detected')) }}</option>
              </select>
            </label>
            <label class="nw-field">
              <span>{{ l('proxyName') }}</span>
              <input v-model.trim="form.proxyName" spellcheck="false" :placeholder="proxyKey(member)" />
            </label>
            <label class="nw-field nw-member-wide">
              <span>{{ l('groups') }}</span>
              <input :value="form.groups.join(', ')" :placeholder="l('groupsHint')" @change="form.groups = split($event.target.value)" />
            </label>
            <label class="nw-field nw-member-wide">
              <span>{{ l('notes') }}</span>
              <textarea v-model="form.notes" rows="2" />
            </label>
          </div>
          <div class="nw-member-actions">
            <Btn color="primary" :disabled="!dirty" @click="update">{{ l('review') }}</Btn>
          </div>
        </div>
      </details>

      <details v-if="files.length" class="nw-disclosure nw-member-fold">
        <summary>{{ l('files') }} <span class="nw-count">{{ files.length }}</span></summary>
        <div class="nw-disclosure-body">
          <div class="nw-member-files" role="tablist">
            <button
              v-for="f in files"
              :key="f.path"
              type="button"
              class="nw-toggle-chip"
              role="tab"
              :aria-selected="file?.path === f.path"
              :aria-pressed="file?.path === f.path"
              @click="load(f.path)"
            >
              {{ f.path }}
            </button>
          </div>
          <template v-if="file">
            <div v-if="file.editor?.fields?.length" class="nw-member-modes" role="radiogroup">
              <button v-for="m in ['raw', 'fields']" :key="m" type="button" class="nw-toggle-chip" role="radio" :aria-checked="mode === m" :aria-pressed="mode === m" @click="mode = m">
                {{ l(m) }}
              </button>
            </div>
            <Ace v-if="mode === 'raw'" id="network-key-file" v-model="raw" class="nw-member-editor" :file="file.path" :read-only="!edit" />
            <div v-else class="nw-form-grid">
              <label v-for="f in file.editor.fields" :key="f.path" class="nw-field">
                <span>{{ f.label || f.path }}</span>
                <input :value="patches[f.path] ?? f.value" :disabled="!edit" @input="patches[f.path] = $event.target.value" />
              </label>
            </div>
            <div v-if="edit" class="nw-member-actions">
              <Btn color="primary" :disabled="!fileDirty" @click="save">{{ l('review') }}</Btn>
            </div>
          </template>
        </div>
      </details>
    </div>

    <footer v-if="edit">
      <button type="button" class="nw-link quiet" @click="exclude(member, () => emit('close'))"><Icon name="eye-off" />{{ l('excludeAction') }}</button>
      <span class="nw-meta nw-member-foot-hint">{{ l('excludeShort') }}</span>
    </footer>
  </dialog>
</template>
<style scoped lang="scss">
// docked to the right on wide screens, a bottom sheet on phones (nw-sheet)
.network dialog.nw-sheet.nw-member {
  width: min(560px, 100vw);
  @media (min-width: 601px) {
    margin: 0 0 0 auto;
    height: 100dvh;
    max-height: 100dvh;
    border-radius: 0;
    border-width: 0 0 0 1px;
  }
}
.nw-member > header {
  align-items: center !important;
}
.nw-member-title {
  min-width: 0;
  flex: 1 1 auto;
  p {
    margin: 2px 0 0;
  }
  .nw-dot {
    display: inline-block;
    vertical-align: middle;
    margin: -2px 6px 0 0;
  }
}
.nw-member-open {
  flex: none;
  margin: 0;
  text-decoration: none;
}
.nw-member .nw-close {
  margin-left: 0;
}
.nw-member-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.nw-member-head {
  display: flex;
  align-items: center;
  min-height: var(--control-height-sm);
  h3 {
    margin: 0;
    font-size: var(--text-sm);
    font-weight: var(--weight-semibold);
    color: var(--fg);
  }
  :deep(.button) {
    margin: 0;
  }
}
.nw-member-proxies,
.nw-member-plugins {
  list-style: none;
  margin: 0;
  padding: 0;
}
.nw-member-proxies li {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px;
  height: 36px;
  padding: 0 10px;
  border-radius: var(--radius-sm);
  background: var(--surface-inset);
  & + li {
    margin-top: 4px;
  }
}
.nw-member-add {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px;
  border-radius: var(--radius-md);
  background: var(--surface-inset);
}
.nw-member-choices {
  border: 0;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
  legend {
    padding: 0;
    margin-bottom: 6px;
    font-size: var(--text-sm);
    font-weight: var(--weight-medium);
    color: var(--fg-muted);
  }
}
.nw-check-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 28px;
  cursor: pointer;
  .nw-meta {
    margin-left: auto;
  }
}
.nw-member-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 4px;
  :deep(.button) {
    margin: 0;
  }
}
.nw-member-facts {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px 16px;
  margin: 0;
  > div {
    min-width: 0;
  }
  dt {
    font-size: var(--text-xs);
    color: var(--fg-subtle);
  }
  dd {
    margin: 2px 0 0;
    color: var(--fg);
    font-variant-numeric: tabular-nums;
  }
  @media (max-width: 420px) {
    grid-template-columns: minmax(0, 1fr);
  }
}
.nw-member-notes {
  margin: 0;
  color: var(--fg-muted);
  white-space: pre-wrap;
}
// folds run edge to edge inside the body
.nw-member-fold {
  margin: 0 -20px;
  border-top: 1px solid var(--border);
  > summary {
    padding: 12px 20px !important;
  }
  > :deep(.nw-disclosure-body) {
    padding: 0 20px 16px !important;
  }
}
.nw-member-plugins {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 4px 16px;
  li {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    min-width: 0;
    font-size: var(--text-sm);
  }
  @media (max-width: 420px) {
    grid-template-columns: minmax(0, 1fr);
  }
}
.nw-member-wide {
  grid-column: 1 / -1;
}
.nw-member textarea {
  box-sizing: border-box;
  width: 100%;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-strong);
  background: var(--surface);
  color: var(--fg);
  font: inherit;
  resize: vertical;
}
.nw-member-files,
.nw-member-modes {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 10px;
  .nw-toggle-chip {
    height: var(--control-height-sm);
    font-size: var(--text-sm);
  }
}
.nw-member-editor {
  height: 280px;
}
.nw-member > footer {
  gap: 10px !important;
  .nw-link {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
}
.nw-member-foot-hint {
  font-size: var(--text-xs);
  @media (max-width: 600px) {
    display: none;
  }
}
</style>
