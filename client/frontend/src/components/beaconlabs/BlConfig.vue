<script setup>
import { ref, computed, watch, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Ace from '@/components/ui/Ace.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import BlActionDialog from './BlActionDialog.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { MAX_BADWORDS, diffWords, errorLine, lintYaml, normalizeWords, serverGuardRules } from '@/utils/beaconlabs'

// Plugin config files. badwords.yml and servers.yml also get a structured
// view (word list, server guard rules) next to the raw YAML.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const bl = useBeaconLabs()

const files = ref([])
const filesError = ref(null)
const name = computed(() => {
  const q = route.query.file
  const names = files.value.map(f => f.name)
  return names.indexOf(q) !== -1 ? q : names[0] || ''
})
const file = computed(() => files.value.find(f => f.name === name.value) || null)
const structured = computed(() => name.value === 'badwords.yml' || name.value === 'servers.yml')
const view = ref('structured')

const doc = ref(null)
const content = ref('')
const loadError = ref(null)
const saveError = ref(null)
const saving = ref(false)
const loading = ref(false)
const dirty = computed(() => doc.value && content.value !== doc.value.content)
const problems = computed(() => (doc.value ? lintYaml(content.value) : []))
const editable = computed(() => bl.canAct.value)

async function loadFile() {
  if (!name.value) return
  loading.value = true
  loadError.value = null
  saveError.value = null
  try {
    doc.value = await bl.fetch('/config/' + encodeURIComponent(name.value), {}, { proxy: true })
    content.value = doc.value.content || ''
    if (name.value === 'badwords.yml') loadWords()
  } catch (e) {
    doc.value = null
    loadError.value = e
  } finally {
    loading.value = false
  }
}

function select(n) {
  if (dirty.value && !window.confirm(t('beaconlabs.config.Discard'))) return
  view.value = 'structured'
  router.replace({ query: { ...route.query, file: n } })
}

watch(name, loadFile)

async function save() {
  saveError.value = null
  if (problems.value.length || !dirty.value) return
  saving.value = true
  try {
    doc.value = await bl.api.beaconlabs.updateConfigFile(name.value, content.value, { server: bl.ctx.server })
    content.value = doc.value.content || ''
    bl.loadState().catch(() => {})
  } catch (e) {
    saveError.value = { msg: e.msg || '', code: e.code, line: errorLine(e.msg) }
  } finally {
    saving.value = false
  }
}

function revert() {
  content.value = doc.value ? doc.value.content : ''
  saveError.value = null
}

// --- chat filter words
const words = ref([])
const wordsText = ref('')
const wordsSaving = ref(false)
async function loadWords() {
  try {
    const res = await bl.fetch('/badwords', {}, { proxy: true })
    words.value = (res && res.words) || []
    wordsText.value = words.value.join('\n')
  } catch {
    words.value = []
    wordsText.value = ''
  }
}
const nextWords = computed(() => normalizeWords(wordsText.value))
const wordDiff = computed(() => diffWords(words.value, nextWords.value))
const wordsDirty = computed(() => wordDiff.value.added.length > 0 || wordDiff.value.removed.length > 0)
async function saveWords() {
  if (nextWords.value.length > MAX_BADWORDS) return
  wordsSaving.value = true
  try {
    words.value = await bl.api.beaconlabs.setBadwords(nextWords.value, { server: bl.ctx.server })
    wordsText.value = words.value.join('\n')
    loadFile()
  } finally {
    wordsSaving.value = false
  }
}

// --- server guard
const guard = computed(() => serverGuardRules(doc.value && name.value === 'servers.yml' ? doc.value.parsed : null))

const dialog = ref({ open: false, action: '', preset: {} })
function act(action) {
  dialog.value = { open: true, action, preset: {} }
}

onMounted(async () => {
  try {
    files.value = (await bl.fetch('/config')) || []
  } catch (e) {
    filesError.value = e
  }
  loadFile()
})
</script>

<template>
  <div class="bl-tab-body">
    <div v-if="filesError" class="card"><bl-state :error="filesError" :retry="false" /></div>
    <div v-else class="bl-config">
      <nav class="bl-config-nav" :aria-label="t('beaconlabs.config.Files')">
        <button v-for="f in files" :key="f.name" type="button" :class="['bl-config-file', f.name === name ? 'active' : '']" :aria-current="f.name === name ? 'true' : undefined" @click="select(f.name)">
          <span class="bl-config-file-name" v-text="t('beaconlabs.config.names.' + f.name.replace('.yml', ''))" />
          <span class="bl-config-file-path truncate" v-text="f.name" />
        </button>
      </nav>
      <label class="select-input bl-config-select">
        <icon name="bl-config" />
        <span class="sr-only" v-text="t('beaconlabs.config.Files')" />
        <select :value="name" @change="select($event.target.value)">
          <option v-for="f in files" :key="f.name" :value="f.name" v-text="t('beaconlabs.config.names.' + f.name.replace('.yml', '')) + ' (' + f.name + ')'" />
        </select>
      </label>

      <section class="card bl-editor-card">
        <div class="card-header bl-editor-header">
          <div class="bl-editor-heading">
            <h2 class="card-title truncate" v-text="name" />
            <p v-if="file" class="card-subtitle truncate" :title="file.description" v-text="file.description" />
          </div>
          <div v-if="structured" class="segmented" role="radiogroup" :aria-label="t('beaconlabs.config.View')">
            <button type="button" role="radio" :aria-checked="view === 'structured'" :class="['segment', view === 'structured' ? 'active' : '']" @click="view = 'structured'" v-text="name === 'badwords.yml' ? t('beaconlabs.config.WordList') : t('beaconlabs.config.Rules')" />
            <button type="button" role="radio" :aria-checked="view === 'yaml'" :class="['segment', view === 'yaml' ? 'active' : '']" @click="view = 'yaml'" v-text="t('beaconlabs.config.Yaml')" />
          </div>
        </div>

        <bl-state v-if="loadError" :error="loadError" @retry="loadFile()" />
        <div v-else-if="loading && !doc" class="bl-section-loading" aria-busy="true"><span v-for="i in 5" :key="i" class="skeleton" /></div>

        <!-- chat filter word list -->
        <template v-else-if="name === 'badwords.yml' && view === 'structured'">
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.config.WordsLabel')" />
            <textarea v-model="wordsText" class="bl-input bl-words" rows="14" spellcheck="false" :readonly="!editable" />
          </label>
          <div class="bl-editor-foot">
            <span class="bl-editor-status">
              {{ t('beaconlabs.config.WordCount', { n: nextWords.length.toLocaleString() }) }}
              <template v-if="wordsDirty"> · {{ t('beaconlabs.config.WordDiff', { added: wordDiff.added.length, removed: wordDiff.removed.length }) }}</template>
            </span>
            <span v-if="nextWords.length > MAX_BADWORDS" class="bl-field-error" v-text="t('beaconlabs.config.TooManyWords', { max: MAX_BADWORDS.toLocaleString() })" />
            <btn variant="text" :disabled="!wordsDirty" @click="wordsText = words.join('\n')">{{ t('beaconlabs.config.Revert') }}</btn>
            <btn color="primary" :disabled="!editable || !wordsDirty || wordsSaving || nextWords.length > MAX_BADWORDS" @click="saveWords()"><icon name="save" />{{ t('beaconlabs.config.SaveWords') }}</btn>
          </div>
          <p class="bl-hint" v-text="t('beaconlabs.config.WordsHint')" />
        </template>

        <!-- server guard rules -->
        <template v-else-if="name === 'servers.yml' && view === 'structured'">
          <dl class="bl-facts bl-facts-compact">
            <div class="bl-fact"><dt v-text="t('beaconlabs.config.DefaultAction')" /><dd><span :class="['badge', 'badge-dot', guard.defaultAction === 'BLOCK' ? 'badge-warning' : 'badge-success']" v-text="t('beaconlabs.config.guard.' + guard.defaultAction)" /></dd></div>
            <div class="bl-fact"><dt v-text="t('beaconlabs.config.AlwaysAllowed')" /><dd class="truncate" :title="guard.alwaysAllowed.join(', ')" v-text="guard.alwaysAllowed.join(', ') || '-'" /></div>
          </dl>
          <table v-if="guard.rules.length" class="data-table bl-mini-table">
            <thead><tr><th scope="col" v-text="t('beaconlabs.config.BackendServer')" /><th scope="col" v-text="t('beaconlabs.config.Permission')" /></tr></thead>
            <tbody>
              <tr v-for="r in guard.rules" :key="r.server"><td><span class="bl-cell-title truncate" v-text="r.server" /></td><td class="truncate" v-text="r.permission || '-'" /></tr>
            </tbody>
          </table>
          <bl-state v-else :empty="t('beaconlabs.config.NoRules')" />
          <div class="bl-editor-foot">
            <span class="bl-editor-status" v-text="t('beaconlabs.config.GuardHint')" />
            <btn variant="text" @click="view = 'yaml'"><icon name="edit" />{{ t('beaconlabs.config.EditYaml') }}</btn>
            <btn :disabled="!bl.canAct.value" @click="act('serverGuardReload')"><icon name="reload" />{{ t('beaconlabs.actions.serverGuardReload') }}</btn>
          </div>
        </template>

        <!-- raw YAML -->
        <template v-else-if="doc">
          <p v-if="doc.redacted && doc.redacted.length" class="bl-hint"><icon name="lock" />{{ t('beaconlabs.config.Redacted', { n: doc.redacted.length, keys: doc.redacted.join(', ') }) }}</p>
          <div class="bl-editor">
            <ace :id="'bl-ace-' + name.replace('.', '-')" :key="name" v-model="content" mode="yaml" :read-only="!editable" @save="save()" />
          </div>
          <ul v-if="problems.length || saveError" class="bl-problems" role="alert">
            <li v-for="(p, i) in problems" :key="i"><icon name="offline-alert" />{{ p.line ? t('beaconlabs.config.LineN', { n: p.line }) + ': ' : '' }}{{ t('beaconlabs.config.lint.' + p.kind) }}</li>
            <li v-if="saveError"><icon name="offline-alert" />{{ saveError.msg || t('errors.' + saveError.code) }}</li>
          </ul>
          <div class="bl-editor-foot">
            <span class="bl-editor-status">
              <template v-if="!editable">{{ bl.canManage.value ? t('beaconlabs.ActionsReadOnly') : t('beaconlabs.config.ViewOnly') }}</template>
              <template v-else-if="dirty">{{ t('beaconlabs.config.Unsaved') }}</template>
              <template v-else-if="file">{{ t('beaconlabs.config.apply.' + name.replace('.yml', '')) }}</template>
            </span>
            <btn v-if="name === 'config.yml'" variant="text" :disabled="!bl.canAct.value" @click="act('reloadProxy')"><icon name="reload" />{{ t('beaconlabs.actions.reloadProxy') }}</btn>
            <btn variant="text" :disabled="!dirty" @click="revert()">{{ t('beaconlabs.config.Revert') }}</btn>
            <btn color="primary" :disabled="!editable || !dirty || saving || problems.length > 0" @click="save()"><icon :name="saving ? 'loading' : 'save'" :spin="saving" />{{ t('beaconlabs.config.Save') }}</btn>
          </div>
        </template>
      </section>
    </div>

    <bl-action-dialog v-model="dialog.open" :action="dialog.action" :preset="dialog.preset" />
  </div>
</template>
