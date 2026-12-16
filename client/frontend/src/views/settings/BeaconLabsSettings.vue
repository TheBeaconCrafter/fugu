<script setup>
// Fugu: BeaconLabs integration settings (Integrations tab). Needs the
// beaconlabs.settings scope; see docs/features/beaconlabs.md.
// Unsaved changes go through the page's settings registry.
import { ref, computed, inject, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'
import SecretField from '@/components/settings/SecretField.vue'
import SettingsSection from '@/components/settings/SettingsSection.vue'
import { refreshFeatureFlags } from '@/plugins/featureFlags'
import { describeError } from '@/utils/beaconlabs'
import { BL_TLS_MODES, applyImport, blChangeCount, blForm, blPayload, proxyCandidates, tableSummary, validateBlForm } from '@/utils/beaconlabsSettings.js'

const { t, te } = useI18n()
const api = inject('api')
const events = inject('events')
const registry = inject('settingsRegistry')

const loading = ref(true)
const failed = ref(false)
const initial = ref(blForm())
const form = ref(blForm())
const passwordEdit = ref(null)
const servers = ref([])
const savedProxies = ref([])
const showErrors = ref(false)
const testing = ref(false)
const testResult = ref(null)
const importing = ref(false)
const importNote = ref('')
const importError = ref('')
const importWarning = ref('')

const errors = computed(() => validateBlForm(form.value, initial.value, passwordEdit.value))
const passwordError = computed(() => (errors.value.password ? t('settings.beaconlabs.errors.' + errors.value.password) : undefined))
const count = computed(() => blChangeCount(initial.value, form.value, passwordEdit.value))
const candidates = computed(() => proxyCandidates(servers.value, savedProxies.value))
const tables = computed(() => (testResult.value ? tableSummary(testResult.value.tables) : null))
const tlsChoices = computed(() => BL_TLS_MODES.map(value => ({ value, label: t('settings.beaconlabs.tls.' + value) })))

function err(field) {
  const changed = form.value[field] !== initial.value[field]
  if (!showErrors.value && !changed && field !== 'proxyServers') return undefined
  if (field === 'proxyServers' && !showErrors.value) return undefined
  const id = errors.value[field]
  if (!id) return undefined
  const k = 'settings.beaconlabs.errors.' + id
  return te(k) ? t(k) : t('settings.errors.' + id)
}

async function load() {
  loading.value = true
  failed.value = false
  try {
    const [settings, list] = await Promise.all([
      api.beaconlabs.getSettings(),
      api.server.list(1, 100).catch(() => ({ servers: [] }))
    ])
    initial.value = blForm(settings)
    form.value = blForm(settings)
    savedProxies.value = [...initial.value.proxyServers]
    servers.value = (list && list.servers) || []
    passwordEdit.value = null
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

function set(field, value) {
  form.value = { ...form.value, [field]: value }
}

function toggleProxy(id, on) {
  const list = form.value.proxyServers.filter(e => e !== id)
  if (on) list.push(id)
  set('proxyServers', list)
}

function setReadOnly(on) {
  if (on) return set('readOnly', true)
  events.emit(
    'confirm',
    { title: t('settings.beaconlabs.ReadOnlyOffTitle'), body: t('settings.beaconlabs.ReadOnlyOffBody') },
    { text: t('settings.beaconlabs.ReadOnlyOffConfirm'), icon: 'lock-off', color: 'error', action: () => set('readOnly', false) },
    { color: 'neutral' }
  )
}

async function save() {
  const payload = blPayload(initial.value, form.value, passwordEdit.value)
  if (Object.keys(payload).length === 0) return
  const saved = await api.beaconlabs.updateSettings(payload)
  initial.value = blForm(saved)
  form.value = blForm(saved)
  savedProxies.value = [...initial.value.proxyServers]
  passwordEdit.value = null
  showErrors.value = false
  // the sidebar entry follows the enabled switch
  refreshFeatureFlags(api)
}

function discard() {
  form.value = { ...initial.value, proxyServers: [...initial.value.proxyServers] }
  passwordEdit.value = null
  showErrors.value = false
}

const off = registry.register('beaconlabs', {
  isDirty: () => count.value > 0,
  count: () => count.value,
  validate: () => {
    const ok = Object.keys(errors.value).length === 0
    if (!ok) showErrors.value = true
    return ok
  },
  save,
  discard
})
onBeforeUnmount(off)

async function testConnection() {
  testing.value = true
  testResult.value = null
  try {
    // test with the unsaved values, the stored password is used unless changed
    const changes = blPayload(initial.value, form.value, passwordEdit.value)
    testResult.value = await api.beaconlabs.testConnection(changes.database ? { database: changes.database } : {})
  } catch (e) {
    testResult.value = { ok: false, error: (e && e.msg) || t('settings.beaconlabs.TestFailed') }
  } finally {
    testing.value = false
  }
}

async function importConfig() {
  importing.value = true
  importNote.value = ''
  importError.value = ''
  importWarning.value = ''
  let failure = null
  try {
    // read from the folder in the form, saved or not; errors are shown under
    // the button instead of the page toast so the path in them stays readable
    const res = await api.beaconlabs.importSettings(form.value.proxyServers[0] || '', false, form.value.pluginDir, {
      onError: e => {
        failure = describeError(e)
        return { data: undefined }
      }
    })
    if (failure) {
      importError.value = failure.msg || (te('errors.' + failure.code) ? t('errors.' + failure.code) : t('settings.beaconlabs.ImportFailed'))
      return
    }
    if (res && res.found) {
      form.value = applyImport(form.value, res.found)
      importNote.value = res.found.path ? t('settings.beaconlabs.ImportedFrom', { path: res.found.path }) : t('settings.beaconlabs.Imported')
      if (res.found.warning) importWarning.value = t('settings.beaconlabs.ImportPartial', { msg: res.found.warning })
      if (!res.found.enabled) importWarning.value = [importWarning.value, t('settings.beaconlabs.ImportedDbDisabled')].filter(Boolean).join(' ')
    }
  } finally {
    importing.value = false
  }
}

const canImport = computed(() => form.value.proxyServers.length > 0 && savedProxies.value.includes(form.value.proxyServers[0]))

onMounted(load)
</script>

<template>
  <settings-section :title="t('settings.beaconlabs.Title')" :description="t('settings.beaconlabs.Description')">

    <div v-if="loading" class="bl-loading">
      <span class="skeleton" /><span class="skeleton" /><span class="skeleton" />
    </div>
    <p v-else-if="failed" class="settings-inline-state">
      <icon name="offline-alert" />
      <span v-text="t('settings.beaconlabs.LoadFailed')" />
      <btn variant="text" @click="load()" v-text="t('settings.Retry')" />
    </p>
    <template v-else>
      <toggle :model-value="form.enabled" :label="t('settings.beaconlabs.Enabled')" :hint="t('settings.beaconlabs.EnabledHint')" @update:model-value="set('enabled', $event)" />
      <toggle :model-value="form.readOnly" :label="t('settings.beaconlabs.ReadOnly')" :hint="t('settings.beaconlabs.ReadOnlyHint')" @update:model-value="setReadOnly" />

      <fieldset class="bl-proxies">
        <legend class="bl-label" v-text="t('settings.beaconlabs.ProxyServers')" />
        <p v-if="candidates.length === 0" class="bl-hint" v-text="t('settings.beaconlabs.NoServers')" />
        <ul v-else class="bl-proxy-list">
          <li v-for="s in candidates" :key="s.id">
            <label class="bl-proxy">
              <input type="checkbox" :checked="form.proxyServers.includes(s.id)" @change="toggleProxy(s.id, $event.target.checked)" />
              <span class="bl-proxy-name truncate" v-text="s.name" />
              <span v-if="s.missing" class="badge badge-warning" v-text="t('settings.beaconlabs.Missing')" />
              <span v-else class="bl-proxy-meta truncate" v-text="[s.type, s.node].filter(Boolean).join(' · ')" />
            </label>
          </li>
        </ul>
        <span v-if="err('proxyServers')" class="bl-error" v-text="err('proxyServers')" />
        <span v-else class="bl-hint" v-text="t('settings.beaconlabs.ProxyServersHint')" />
      </fieldset>

      <div class="settings-subsection">
        <h3 class="settings-subsection-title" v-text="t('settings.beaconlabs.Database')" />
        <p class="settings-subsection-description" v-text="t('settings.beaconlabs.DatabaseHint')" />
        <div class="bl-grid bl-grid-host">
          <text-field :model-value="form.host" :label="t('settings.beaconlabs.Host')" @update:model-value="set('host', $event)" />
          <text-field type="number" :model-value="form.port" :label="t('settings.beaconlabs.Port')" :error="err('port')" @update:model-value="set('port', $event === '' ? '' : Number($event))" />
        </div>
        <div class="bl-grid">
          <text-field :model-value="form.name" :label="t('settings.beaconlabs.DatabaseName')" @update:model-value="set('name', $event)" />
          <text-field :model-value="form.user" :label="t('settings.beaconlabs.User')" @update:model-value="set('user', $event)" />
        </div>
        <div class="bl-grid">
          <secret-field v-model="passwordEdit" :label="t('settings.beaconlabs.Password')" :has-value="initial.passwordSet" :error="passwordError" />
          <dropdown :model-value="form.tls" :options="tlsChoices" :label="t('settings.beaconlabs.Tls')" :error="err('tls')" @update:model-value="set('tls', $event)" />
        </div>
        <div class="bl-test">
          <btn :disabled="testing" @click="testConnection()"><icon name="settings-connection" />{{ testing ? t('settings.beaconlabs.Testing') : t('settings.beaconlabs.Test') }}</btn>
          <btn :disabled="!canImport || importing" :tooltip="canImport ? undefined : t('settings.beaconlabs.ImportNeedsProxy')" @click="importConfig()"><icon name="download" />{{ t('settings.beaconlabs.Import') }}</btn>
        </div>
        <p v-if="importNote" class="bl-result" role="status"><span class="badge badge-dot badge-success" v-text="t('settings.beaconlabs.ImportedShort')" /><span class="bl-result-text" :title="importNote" v-text="importNote" /></p>
        <p v-if="importError" class="bl-result" role="alert"><span class="badge badge-dot badge-error" v-text="t('settings.beaconlabs.ImportFailedShort')" /><span class="bl-result-text" v-text="importError" /></p>
        <p v-if="importWarning" class="bl-missing" v-text="importWarning" />
        <div v-if="testResult" class="bl-result" role="status">
          <span v-if="testResult.ok" class="badge badge-dot badge-success" v-text="t('settings.beaconlabs.Connected')" />
          <span v-else class="badge badge-dot badge-error" v-text="t('settings.beaconlabs.NotConnected')" />
          <span v-if="testResult.ok && tables && tables.total > 0" class="bl-result-text" v-text="t('settings.beaconlabs.TablesFound', { found: tables.found, total: tables.total })" />
          <span v-if="!testResult.ok && testResult.error" class="bl-result-text" :title="testResult.error" v-text="testResult.error" />
        </div>
        <p v-if="testResult && testResult.ok && tables && tables.missing.length > 0" class="bl-missing" v-text="t('settings.beaconlabs.MissingTables', { tables: tables.missing.join(', ') })" />
      </div>

      <div class="settings-subsection">
        <h3 class="settings-subsection-title" v-text="t('settings.beaconlabs.Files')" />
        <p class="settings-subsection-description" v-text="t('settings.beaconlabs.FilesHint')" />
        <div class="bl-grid">
          <text-field :model-value="form.pluginDir" :label="t('settings.beaconlabs.PluginDir')" :error="err('pluginDir')" @update:model-value="set('pluginDir', $event)" />
          <text-field :model-value="form.logFile" :label="t('settings.beaconlabs.LogFile')" :error="err('logFile')" @update:model-value="set('logFile', $event)" />
        </div>
      </div>
    </template>
  </settings-section>
</template>
