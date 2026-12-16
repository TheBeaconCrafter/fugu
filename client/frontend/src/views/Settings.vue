<script setup>
// Panel settings, as tabs driven by the settings schema (GET /api/settings,
// docs/features/profile-settings.md). Every form of the page reports its
// unsaved changes to one registry, so a single bar saves or discards them.
import { ref, reactive, computed, inject, provide, onMounted, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, useRouter } from 'vue-router'
import Btn from '@/components/ui/Btn.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'
import Tab from '@/components/ui/Tab.vue'
import Tabs from '@/components/ui/Tabs.vue'
import ThemeSetting from '@/components/ui/ThemeSetting.vue'
import PanelIcon from '@/components/settings/PanelIcon.vue'
import { applyPalettePreset, readPanelIcon, panelSettings } from '@/utils/panelAppearance'
import SettingField from '@/components/settings/SettingField.vue'
import SettingsSection from '@/components/settings/SettingsSection.vue'
import UnsavedBar from '@/components/settings/UnsavedBar.vue'
import BeaconLabsSettings from './settings/BeaconLabsSettings.vue'
import { refreshFeatureFlags } from '@/plugins/featureFlags'
import { locales } from '@/plugins/i18n.js'
import { createDirtyRegistry } from '@/utils/dirtyRegistry.js'
import {
  TABS,
  FALLBACK_SETTINGS,
  EMAIL_PROVIDER_KEY,
  EMAIL_PROVIDERS,
  buildPayload,
  changedKeys,
  countChanges,
  errorFromResponse,
  fallbackSchema,
  initialValues,
  isSettingVisible,
  layoutTab,
  normalizeSchema,
  validateAll
} from '@/utils/settingsForm.js'

const THEME_KEY = 'panel.settings.defaultTheme'
const THEME_SETTINGS_KEY = 'panel.settings.themeSettings'
const NETWORK_ENABLE_KEY = 'panel.network.enable'
const MASTER_URL_KEY = 'panel.settings.masterUrl'
const LOCALE_KEY = 'panel.settings.defaultLocale'

const { t, te } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')
const themeApi = inject('theme')
const router = useRouter()

const loading = ref(true)
const schema = ref(null)
const initial = ref({})
const draft = reactive({})
const secretEdits = reactive({})
const serverErrors = ref({})
const showAllErrors = ref(false)
const saving = ref(false)
const themeSettings = ref({})
// the live panel icon (plugins/config.js), updated once the defaults are saved
const appliedPanelIcon = inject('panelIcon')
const iconDraft = ref('')

// admin theme defaults plus the panel icon, as stored in panel.settings.themeSettings
function serializeDefaults() {
  return panelSettings(themeApi.serializeThemeSettings(themeSettings.value), iconDraft.value)
}

function changeIcon(icon) {
  iconDraft.value = icon
  draft[THEME_SETTINGS_KEY] = serializeDefaults()
}
const serverTypes = ref([])

const registryStore = reactive(new Map())
const registry = createDirtyRegistry(registryStore)
provide('settingsRegistry', registry)

const errors = computed(() => ({ ...validateAll(schema.value, draft), ...serverErrors.value }))
const changed = computed(() => new Set(changedKeys(initial.value, draft)))
const changeCount = computed(() => {
  // touch the reactive map so the bar follows registrations
  void registryStore.size
  return registry.count()
})
const invalid = computed(() => showAllErrors.value && Object.keys(errors.value).length > 0)

function fieldError(key) {
  if (serverErrors.value[key]) return serverErrors.value[key]
  if (!showAllErrors.value && !changed.value.has(key)) return undefined
  return errors.value[key]
}

const sectionsByTab = computed(() => {
  const res = {}
  for (const tab of TABS) res[tab] = layoutTab(schema.value, tab)
  return res
})

const hasBeaconLabs = !!api.beaconlabs && api.auth.hasScope('beaconlabs.settings')

const visibleTabs = computed(() => TABS.filter(tab => {
  if (tab === 'general') return true
  if (tab === 'integrations') return sectionsByTab.value.integrations.length > 0 || hasBeaconLabs
  return sectionsByTab.value[tab].length > 0
}))

const tabIcons = {
  general: 'settings',
  security: 'settings-security',
  email: 'settings-email',
  servers: 'server',
  integrations: 'settings-integrations',
  appearance: 'settings-appearance'
}

function tabTitle(tab) {
  return t('settings.tabs.' + tab)
}

function sectionTitle(tab, id) {
  const k = `settings.sections.${tab}.${id}.Title`
  return te(k) ? t(k) : t('settings.sections.Other')
}

function sectionDescription(tab, id) {
  const k = `settings.sections.${tab}.${id}.Description`
  if (te(k)) return t(k)
  const g = schema.value && schema.value.groups.find(e => e.key === tab)
  return g ? g.description : ''
}

// fields rendered by the generic SettingField (theme has its own controls)
function genericSettings(section) {
  return section.settings.filter(s => s.key !== THEME_KEY && s.key !== THEME_SETTINGS_KEY && isSettingVisible(s, draft))
}

const emailProviderChoices = computed(() => {
  const list = EMAIL_PROVIDERS.map(value => ({ value, label: t('settings.emailProviders.' + value) }))
  if (import.meta.env.DEV) list.push({ value: 'debug', label: 'Debug' })
  return list
})

const localeChoices = computed(() => [{ value: '', label: t('settings.BrowserLanguage') }, ...locales])

function choicesFor(setting) {
  if (setting.key === EMAIL_PROVIDER_KEY) return emailProviderChoices.value
  if (setting.key === LOCALE_KEY) return localeChoices.value
  return undefined
}

async function loadSchema() {
  const res = await api.get('/api/settings', {}, {}, { unhandledErrors: [404, 405] })
  const normalized = res ? normalizeSchema(res.data) : null
  if (normalized) return normalized
  // older backend: read the upstream keys one by one
  const values = {}
  await Promise.all(FALLBACK_SETTINGS.map(async s => {
    values[s.key] = await api.settings.get(s.key)
  }))
  return fallbackSchema(values)
}

async function loadThemeSettings(themeName, stored) {
  try {
    if (stored !== undefined) iconDraft.value = readPanelIcon(stored)
    const defs = await themeApi.getThemeSettings(themeName, false)
    themeSettings.value = stored === undefined ? defs : themeApi.deserializeThemeSettings(defs, stored)
  } catch (e) {
    console.warn('could not load theme settings', e)
    themeSettings.value = {}
  }
}

async function load() {
  loading.value = true
  const s = await loadSchema()
  const values = initialValues(s)
  if (values[THEME_KEY] !== undefined) {
    await loadThemeSettings(values[THEME_KEY], values[THEME_SETTINGS_KEY])
    // compare against the normalized form so loading alone is not a change
    values[THEME_SETTINGS_KEY] = serializeDefaults()
  }
  schema.value = s
  initial.value = { ...values }
  for (const k of Object.keys(draft)) delete draft[k]
  Object.assign(draft, copyValues(values))
  for (const k of Object.keys(secretEdits)) delete secretEdits[k]
  loading.value = false
}

function copyValues(values) {
  const res = {}
  for (const [k, v] of Object.entries(values)) res[k] = Array.isArray(v) ? [...v] : v
  return res
}

async function themeChanged(name) {
  draft[THEME_KEY] = name
  await loadThemeSettings(name)
  draft[THEME_SETTINGS_KEY] = serializeDefaults()
}

function updateThemeSetting(name, value) {
  themeSettings.value = applyPalettePreset(themeSettings.value, name, value)
  draft[THEME_SETTINGS_KEY] = serializeDefaults()
}

function setValue(key, value) {
  draft[key] = value
  if (serverErrors.value[key]) {
    const next = { ...serverErrors.value }
    delete next[key]
    serverErrors.value = next
  }
}

function setSecret(key, edit) {
  if (edit) secretEdits[key] = edit
  else delete secretEdits[key]
}

function autofillMasterUrl() {
  setValue(MASTER_URL_KEY, window.location.origin)
}

// --- panel settings as one registry entry ---------------------------------

async function savePanelSettings() {
  const payload = buildPayload(schema.value, initial.value, draft, secretEdits)
  if (Object.keys(payload).length === 0) return
  try {
    await api.settings.set(payload)
  } catch (e) {
    serverErrors.value = errorFromResponse(e)
    throw e
  }
  if (THEME_KEY in payload || THEME_SETTINGS_KEY in payload) {
    appliedPanelIcon.value = iconDraft.value
    themeApi.updateDefaults(draft[THEME_KEY], draft[THEME_SETTINGS_KEY])
  }
  // the sidebar shows or hides "Network" without a reload
  if (NETWORK_ENABLE_KEY in payload) refreshFeatureFlags(api)
  initial.value = copyValues(draft)
  for (const s of schema.value.settings) {
    if (s.secret && payload[s.key] !== undefined) s.hasValue = payload[s.key] !== ''
  }
  for (const k of Object.keys(secretEdits)) delete secretEdits[k]
}

function discardPanelSettings() {
  const values = copyValues(initial.value)
  for (const k of Object.keys(draft)) delete draft[k]
  Object.assign(draft, values)
  for (const k of Object.keys(secretEdits)) delete secretEdits[k]
  serverErrors.value = {}
  if (values[THEME_KEY] !== undefined) loadThemeSettings(values[THEME_KEY], values[THEME_SETTINGS_KEY])
}

registry.register('panel', {
  isDirty: () => countChanges(initial.value, draft, secretEdits) > 0,
  count: () => countChanges(initial.value, draft, secretEdits),
  validate: () => Object.keys(validateAll(schema.value, draft)).length === 0,
  save: savePanelSettings,
  discard: discardPanelSettings
})

async function saveAll() {
  saving.value = true
  try {
    const res = await registry.saveAll()
    if (res.invalid.length > 0) {
      showAllErrors.value = true
      return
    }
    if (res.ok) {
      showAllErrors.value = false
      toast.success(t('settings.Saved'))
    }
  } finally {
    saving.value = false
  }
}

function discardAll() {
  registry.discardAll()
  showAllErrors.value = false
}

// --- email test -------------------------------------------------------------

const emailDirty = computed(() => {
  for (const k of changed.value) if (k.startsWith('panel.email.')) return true
  return Object.keys(secretEdits).some(k => k.startsWith('panel.email.'))
})
const testingEmail = ref(false)

async function testEmail() {
  testingEmail.value = true
  try {
    await api.settings.sendTestEmail()
    toast.success(t('settings.TestEmailSent'))
  } finally {
    testingEmail.value = false
  }
}

// --- server types for the allow list -----------------------------------------

async function loadServerTypes() {
  if (serverTypes.value.length > 0 || !api.auth.hasScope('templates.view')) return
  try {
    const repos = await api.template.listAllTemplates()
    const types = new Set()
    repos.forEach(r => (r.templates || []).forEach(tpl => { if (tpl.type) types.add(tpl.type) }))
    serverTypes.value = [...types].sort()
  } catch (e) {
    console.warn('could not list server types', e)
  }
}

function onTabChanged(tab) {
  if (tab === 'servers') loadServerTypes()
}

// --- leaving with unsaved changes ---------------------------------------------

let leaveConfirmed = false
onBeforeRouteLeave(to => {
  if (leaveConfirmed || !registry.isDirty()) return true
  events.emit(
    'confirm',
    { title: t('settings.unsaved.LeaveTitle'), body: t('settings.unsaved.LeaveBody') },
    {
      text: t('settings.unsaved.Leave'),
      icon: 'close',
      color: 'error',
      action: () => {
        leaveConfirmed = true
        router.push(to.fullPath)
      }
    },
    { text: t('settings.unsaved.Stay'), icon: 'chevron-left', color: 'neutral' }
  )
  return false
})

function onBeforeUnload(e) {
  if (!registry.isDirty()) return
  e.preventDefault()
  e.returnValue = ''
}

watch(() => draft[EMAIL_PROVIDER_KEY], () => {
  // switching providers should not leave errors of hidden fields around
  serverErrors.value = {}
})

onMounted(() => {
  window.addEventListener('beforeunload', onBeforeUnload)
  load()
})

onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', onBeforeUnload)
})
</script>

<template>
  <div class="page settings-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('settings.Settings')" />
      </div>
    </div>

    <loader v-if="loading" />
    <tabs v-else anchors class="settings-tabs" @tab-changed="onTabChanged">
      <tab v-for="tab in visibleTabs" :id="tab" :key="tab" :title="tabTitle(tab)" :icon="tabIcons[tab]">
        <div class="settings-stack">
          <p v-if="schema.fallback && tab === 'general'" class="settings-note">
            <icon name="settings-info" />
            <span v-text="t('settings.FallbackNote')" />
          </p>

          <settings-section
            v-for="section in sectionsByTab[tab]"
            :key="section.id"
            :title="sectionTitle(tab, section.id)"
            :description="sectionDescription(tab, section.id)"
          >
            <template v-if="section.id === 'theme'">
              <panel-icon :icon="iconDraft" @change="changeIcon" />
              <div class="settings-theme-grid">
                <dropdown v-if="$theme.getThemeOptions().length > 1" :model-value="draft[THEME_KEY]" :options="$theme.getThemeOptions()" :label="t('settings.DefaultTheme')" @update:model-value="themeChanged" />
                <theme-setting v-for="(setting, name) in themeSettings" :key="name" :model-value="setting" @update:model-value="updateThemeSetting(name, $event)" />
              </div>
            </template>

            <template v-for="setting in genericSettings(section)" :key="setting.key">
              <div v-if="setting.key === MASTER_URL_KEY" class="field-with-action master-url">
                <setting-field :setting="setting" :model-value="draft[setting.key]" :error="fieldError(setting.key)" @update:model-value="setValue(setting.key, $event)" />
                <btn variant="icon" :tooltip="t('settings.AutofillMasterUrl')" :aria-label="t('settings.AutofillMasterUrl')" @click="autofillMasterUrl()"><icon name="auto-fix" /></btn>
              </div>
              <setting-field
                v-else
                :setting="setting"
                :model-value="draft[setting.key]"
                :error="fieldError(setting.key)"
                :secret-edit="secretEdits[setting.key] || null"
                :choices="choicesFor(setting)"
                :suggestions="setting.key === 'panel.servers.allowedTypes' ? serverTypes : []"
                @update:model-value="setValue(setting.key, $event)"
                @update:secret-edit="setSecret(setting.key, $event)"
              />
            </template>

            <template v-if="tab === 'email' && section.id === 'provider' && draft[EMAIL_PROVIDER_KEY] && draft[EMAIL_PROVIDER_KEY] !== 'none'" #actions>
              <btn :disabled="emailDirty || testingEmail" @click="testEmail()"><icon name="settings-test-email" />{{ t('settings.TestEmail') }}</btn>
              <span class="settings-actions-note" v-text="emailDirty ? t('settings.TestEmailSaveFirst') : t('settings.TestEmailHint')" />
            </template>
          </settings-section>

          <beacon-labs-settings v-if="tab === 'integrations' && hasBeaconLabs" />
        </div>
      </tab>
    </tabs>

    <unsaved-bar :count="changeCount" :saving="saving" :invalid="invalid" @save="saveAll()" @discard="discardAll()" />
  </div>
</template>
