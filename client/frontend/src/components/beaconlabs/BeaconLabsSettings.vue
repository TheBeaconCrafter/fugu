<script setup>
import { ref, reactive, computed, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Toggle from '@/components/ui/Toggle.vue'
import BlTables from './BlTables.vue'
import { refreshFeatureFlags } from '@/plugins/featureFlags'
import { settingsChanges } from '@/utils/beaconlabs'

// Settings -> Integrations -> BeaconLabs (needs beaconlabs.settings).
// GET/PUT /api/beaconlabs/settings, POST /settings/test and /settings/import.
const TLS_MODES = ['false', 'true', 'skip-verify', 'preferred']

const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')

const loaded = ref(false)
const unavailable = ref(false)
const saving = ref(false)
const testing = ref(false)
const importing = ref(false)
const test = ref(null)
const found = ref(null)
const servers = ref([])
const serverSearch = ref('')

const form = reactive({
  enabled: false,
  readOnly: true,
  proxyServers: [],
  pluginDir: '',
  logFile: '',
  database: { host: '', port: 3306, name: '', user: '', tls: 'false', passwordSet: false }
})
const password = ref('')
const clearPassword = ref(false)
const saved = ref(null)
const savedProxy = computed(() => (saved.value && saved.value.proxyServers && saved.value.proxyServers[0]) || '')

const shownServers = computed(() => {
  const q = serverSearch.value.trim().toLowerCase()
  const list = servers.value.filter(s => !q || s.name.toLowerCase().indexOf(q) !== -1 || s.id.indexOf(q) !== -1)
  // selected first, then velocity-looking servers, then the rest
  const rank = s => (form.proxyServers.indexOf(s.id) !== -1 ? 0 : /velocity|proxy|bungee/i.test(s.type + ' ' + s.name) ? 1 : 2)
  return list.slice().sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name))
})

function apply(s) {
  saved.value = JSON.parse(JSON.stringify(s))
  form.enabled = !!s.enabled
  form.readOnly = !!s.readOnly
  form.proxyServers = (s.proxyServers || []).slice()
  form.pluginDir = s.pluginDir || ''
  form.logFile = s.logFile || ''
  const db = s.database || {}
  form.database = { host: db.host || '', port: db.port || 3306, name: db.name || '', user: db.user || '', tls: db.tls || 'false', passwordSet: !!db.passwordSet }
  password.value = ''
  clearPassword.value = false
}

// only what changed, as PUT /settings expects
function changes() {
  return settingsChanges(saved.value, form, password.value, clearPassword.value)
}

const dirty = computed(() => Object.keys(changes()).length > 0)

function toggleServer(id) {
  const i = form.proxyServers.indexOf(id)
  if (i === -1) form.proxyServers.push(id)
  else form.proxyServers.splice(i, 1)
}

function setReadOnly(value) {
  if (value) {
    form.readOnly = true
    return
  }
  events.emit('confirm', { title: t('beaconlabs.settings.ReadOnlyOffTitle'), body: t('beaconlabs.settings.ReadOnlyOffBody') }, {
    text: t('beaconlabs.settings.AllowChanges'),
    color: 'error',
    action: () => { form.readOnly = false }
  })
}

async function save() {
  saving.value = true
  try {
    apply(await api.beaconlabs.updateSettings(changes()))
    toast.success(t('settings.Saved'))
    refreshFeatureFlags(api)
  } finally {
    saving.value = false
  }
}

async function runTest() {
  testing.value = true
  test.value = null
  try {
    test.value = await api.beaconlabs.testConnection(changes())
  } finally {
    testing.value = false
  }
}

async function runImport(applyIt = false) {
  importing.value = true
  try {
    const res = await api.beaconlabs.importSettings(savedProxy.value, applyIt)
    found.value = res.found || null
    if (applyIt && res.settings) {
      apply(res.settings)
      found.value = null
      toast.success(t('beaconlabs.settings.Imported'))
    }
  } finally {
    importing.value = false
  }
}

onMounted(async () => {
  try {
    const res = await api.get('/api/beaconlabs/settings', {}, {}, { onError: () => ({ data: null }) })
    if (!res || !res.data) {
      unavailable.value = true
      return
    }
    apply(res.data)
    const list = await api.server.list(1, 100)
    servers.value = (list && list.servers) || []
  } finally {
    loaded.value = true
  }
})
</script>

<template>
  <div class="bl-settings">
    <p v-if="unavailable" class="bl-hint"><icon name="offline-alert" />{{ t('beaconlabs.settings.Unavailable') }}</p>
    <div v-else-if="!loaded" class="bl-section-loading" aria-busy="true"><span v-for="i in 4" :key="i" class="skeleton" /></div>
    <template v-else>
      <toggle v-model="form.enabled" :label="t('beaconlabs.settings.Enable')" :hint="t('beaconlabs.settings.EnableHint')" />
      <toggle :model-value="form.readOnly" :label="t('beaconlabs.settings.ReadOnly')" :hint="t('beaconlabs.settings.ReadOnlyHint')" @update:modelValue="setReadOnly" />

      <div class="settings-subsection">
        <h3 class="settings-subsection-title" v-text="t('beaconlabs.settings.ProxyServers')" />
        <p class="settings-subsection-description" v-text="t('beaconlabs.settings.ProxyServersHint')" />
        <label v-if="servers.length > 8" class="search-input bl-settings-search">
          <icon name="search" />
          <span class="sr-only" v-text="t('beaconlabs.settings.FindServer')" />
          <input v-model="serverSearch" type="search" :placeholder="t('beaconlabs.settings.FindServer')" />
        </label>
        <ul v-if="servers.length" class="bl-server-picks">
          <li v-for="s in shownServers" :key="s.id">
            <label class="bl-server-pick">
              <input type="checkbox" :checked="form.proxyServers.indexOf(s.id) !== -1" @change="toggleServer(s.id)" />
              <span class="bl-server-pick-name truncate" v-text="s.name" />
              <span class="bl-server-pick-meta truncate" v-text="[s.type, s.node && s.node.name].filter(Boolean).join(' · ')" />
            </label>
          </li>
        </ul>
        <p v-else class="bl-hint" v-text="t('beaconlabs.settings.NoServers')" />
        <div class="bl-settings-grid">
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.settings.PluginDir')" />
            <input v-model="form.pluginDir" class="bl-input" placeholder="plugins/BeaconLabsVelocity" spellcheck="false" />
          </label>
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.settings.LogFile')" />
            <input v-model="form.logFile" class="bl-input" placeholder="logs/latest.log" spellcheck="false" />
          </label>
        </div>
      </div>

      <div class="settings-subsection">
        <h3 class="settings-subsection-title" v-text="t('beaconlabs.settings.Database')" />
        <p class="settings-subsection-description" v-text="t('beaconlabs.settings.DatabaseHint')" />
        <div class="bl-settings-grid">
          <label class="bl-field bl-span-2">
            <span class="bl-field-label" v-text="t('beaconlabs.settings.Host')" />
            <input v-model="form.database.host" class="bl-input" placeholder="mariadb" spellcheck="false" autocomplete="off" />
          </label>
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.settings.Port')" />
            <input v-model.number="form.database.port" class="bl-input" type="number" min="1" max="65535" />
          </label>
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.settings.DatabaseName')" />
            <input v-model="form.database.name" class="bl-input" spellcheck="false" autocomplete="off" />
          </label>
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.settings.User')" />
            <input v-model="form.database.user" class="bl-input" spellcheck="false" autocomplete="off" />
          </label>
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.settings.Password')" />
            <input v-model="password" class="bl-input" type="password" autocomplete="new-password" :placeholder="form.database.passwordSet && !clearPassword ? t('beaconlabs.settings.PasswordKept') : ''" @input="clearPassword = false" />
          </label>
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.settings.Tls')" />
            <span class="select-input">
              <select v-model="form.database.tls">
                <option v-for="m in TLS_MODES" :key="m" :value="m" v-text="t('beaconlabs.settings.tls.' + m)" />
              </select>
            </span>
          </label>
          <div class="bl-field bl-field-end">
            <button v-if="form.database.passwordSet && !clearPassword" type="button" class="bl-link-btn" @click="clearPassword = true; password = ''" v-text="t('beaconlabs.settings.ForgetPassword')" />
            <span v-else-if="clearPassword" class="bl-hint" v-text="t('beaconlabs.settings.PasswordWillBeRemoved')" />
          </div>
        </div>

        <div v-if="found" class="bl-import" role="status">
          <p class="bl-import-text" v-text="found.host ? t('beaconlabs.settings.FoundConfig', { host: found.host + ':' + found.port, db: found.database, user: found.username }) : t('beaconlabs.settings.NothingFound')" />
          <btn v-if="found.host" color="primary" :disabled="importing" @click="runImport(true)">{{ t('beaconlabs.settings.UseThese') }}</btn>
          <btn variant="text" @click="found = null">{{ t('common.Cancel') }}</btn>
        </div>

        <div v-if="test" class="bl-test-result" role="status">
          <p class="bl-test-line">
            <span :class="['badge', 'badge-dot', test.ok ? 'badge-success' : 'badge-error']" v-text="test.ok ? t('beaconlabs.setup.Connected') : t('beaconlabs.setup.Failed')" />
            <span v-if="test.error" class="bl-test-error" v-text="test.error" />
          </p>
          <bl-tables v-if="test.tables && Object.keys(test.tables).length" :tables="test.tables" />
        </div>
      </div>

      <div class="settings-actions">
        <btn color="primary" :disabled="saving || !dirty" @click="save()"><icon name="save" />{{ t('beaconlabs.settings.Save') }}</btn>
        <btn :disabled="testing" @click="runTest()"><icon :name="testing ? 'loading' : 'bl-database'" :spin="testing" />{{ t('beaconlabs.setup.Test') }}</btn>
        <btn variant="text" :disabled="importing || !savedProxy" :title="!savedProxy ? t('beaconlabs.settings.PickProxyFirst') : ''" @click="runImport(false)"><icon name="download" />{{ t('beaconlabs.settings.Import') }}</btn>
      </div>
    </template>
  </div>
</template>
