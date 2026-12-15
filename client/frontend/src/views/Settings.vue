<script setup>
import { ref, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import ThemeSetting from '@/components/ui/ThemeSetting.vue'
import Toggle from '@/components/ui/Toggle.vue'
import BeaconLabsSettings from '@/components/beaconlabs/BeaconLabsSettings.vue'

const emailProviderConfigs = {
  none: [],
  smtp: [
    { key: 'from', type: 'text' },
    { key: 'host', type: 'text' },
    { key: 'username', type: 'text' },
    { key: 'password', type: 'password' }
  ],
  mailgun: [
    { key: 'domain', type: 'text' },
    { key: 'from', type: 'text' },
    { key: 'key', type: 'password' }
  ],
  mailjet: [
    { key: 'domain', type: 'text' },
    { key: 'from', type: 'text' },
    { key: 'key', type: 'password' }
  ]
}

const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')
const themeApi = inject('theme')

const masterUrl = ref('')
const panelTitle = ref('')
const registrationEnabled = ref(true)
const theme = ref('PufferPanel')
const themeSettings = ref([])

const emailProviders = []
Object.keys(emailProviderConfigs).map(provider => {
  emailProviders.push({
    label: t('settings.emailProviders.' + provider),
    value: provider
  })
})
if (import.meta.env.DEV) {
  emailProviderConfigs.debug = []
  emailProviders.push({ label: 'Debug', value: 'debug' })
}
const emailProvider = ref('none')
const emailFields = ref([])
const email = ref({
  from: '',
  domain: '',
  key: '',
  host: '',
  username: '',
  password: ''
})

function autofillMasterUrl() {
  masterUrl.value = window.location.origin
}

async function themeChanged() {
  themeSettings.value = await themeApi.getThemeSettings(theme.value)
}

function emailProviderChanged(provider) {
  emailFields.value = emailProviderConfigs[provider]
}

async function savePanelSettings() {
  await api.settings.set({
    'panel.settings.masterUrl': masterUrl.value,
    'panel.settings.companyName': panelTitle.value,
    'panel.settings.defaultTheme': theme.value,
    'panel.settings.themeSettings': themeApi.serializeThemeSettings(themeSettings.value),
    'panel.registrationEnabled': registrationEnabled.value
  })
  toast.success(t('settings.Saved'))
}

async function saveEmailSettings() {
  const data = { 'panel.email.provider': emailProvider.value }
  emailFields.value.map(elem => {
    data['panel.email.' + elem.key] = email.value[elem.key]
  })
  await api.settings.set(data)
  toast.success(t('settings.Saved'))
}

async function testEmailSettings() {
  await api.settings.sendTestEmail()
  toast.success(t('settings.TestEmailSent'))
}

onMounted(async () => {
  masterUrl.value = await api.settings.get('panel.settings.masterUrl')
  panelTitle.value = await api.settings.get('panel.settings.companyName')
  const regEnabled = await api.settings.get('panel.registrationEnabled')
  registrationEnabled.value = (regEnabled === "true" || regEnabled === true)
  theme.value = await api.settings.get('panel.settings.defaultTheme')
  emailProvider.value = await api.settings.get('panel.email.provider')
  emailProviderChanged(emailProvider.value)
  Object.keys(email.value).map(async key => {
    email.value[key] = await api.settings.get('panel.email.' + key)
  })
  await themeChanged()
  if (window.location.hash === '#integrations') {
    const el = document.getElementById('integrations')
    if (el) el.scrollIntoView({ block: 'start' })
  }
  themeSettings.value = themeApi.deserializeThemeSettings(
    themeSettings.value,
    await api.settings.get('panel.settings.themeSettings')
  )
})

function updateThemeSetting(name, newSetting) {
  themeSettings.value[name] = newSetting
}
</script>

<template>
  <div class="page settings-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('settings.Settings')" />
        <p class="page-description" v-text="t('settings.Description')" />
      </div>
    </div>

    <section class="card settings-section panel">
      <div class="settings-section-intro">
        <h2 class="settings-section-title" v-text="t('settings.PanelSettings')" />
        <p class="settings-section-description" v-text="t('settings.PanelDescription')" />
      </div>
      <div class="settings-section-body">
        <div class="master-url field-with-action">
          <text-field v-model="masterUrl" :label="t('settings.MasterUrl')" :hint="t('settings.MasterUrlHint')" />
          <btn variant="icon" :tooltip="t('settings.AutofillMasterUrl')" :aria-label="t('settings.AutofillMasterUrl')" @click="autofillMasterUrl()"><icon name="auto-fix" /></btn>
        </div>
        <text-field v-model="panelTitle" :label="t('settings.CompanyName')" />
        <toggle v-model="registrationEnabled" :label="t('settings.RegistrationEnabled')" :hint="t('settings.RegistrationEnabledHint')" />
        <div class="settings-subsection">
          <h3 class="settings-subsection-title" v-text="t('common.theme.Theme')" />
          <p class="settings-subsection-description" v-text="t('settings.ThemeDescription')" />
          <div class="settings-theme-grid">
            <dropdown v-model="theme" :options="$theme.getThemeOptions()" :label="t('settings.DefaultTheme')" @change="themeChanged()" />
            <theme-setting v-for="(setting, name) in themeSettings" :key="name" :model-value="setting" @update:modelValue="updateThemeSetting(name, $event)" />
          </div>
        </div>
        <div class="settings-actions">
          <btn color="primary" @click="savePanelSettings()"><icon name="save" />{{ t('settings.SavePanelSettings') }}</btn>
        </div>
      </div>
    </section>

    <section class="card settings-section email">
      <div class="settings-section-intro">
        <h2 class="settings-section-title" v-text="t('settings.EmailSettings')" />
        <p class="settings-section-description" v-text="t('settings.EmailDescription')" />
      </div>
      <div class="settings-section-body">
        <dropdown v-model="emailProvider" :options="emailProviders" :label="t('settings.EmailProvider')" @change="emailProviderChanged" />
        <text-field v-for="elem in emailFields" :key="elem.key" v-model="email[elem.key]" :type="elem.type" :label="t('settings.email.' + elem.key)" />
        <div class="settings-actions">
          <btn color="primary" @click="saveEmailSettings()"><icon name="save" />{{ t('settings.SaveEmailSettings') }}</btn>
          <btn @click="testEmailSettings()"><icon name="test" />{{ t('settings.TestEmail' )}}</btn>
        </div>
      </div>
    </section>

    <section v-if="$api.auth.hasScope('beaconlabs.settings')" id="integrations" class="card settings-section integrations">
      <div class="settings-section-intro">
        <h2 class="settings-section-title" v-text="t('beaconlabs.settings.Title')" />
        <p class="settings-section-description" v-text="t('beaconlabs.settings.Description')" />
      </div>
      <div class="settings-section-body">
        <beacon-labs-settings />
      </div>
    </section>
  </div>
</template>
