<script setup>
import { ref, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'
import ThemeSetting from '@/components/ui/ThemeSetting.vue'
import { applyPalettePreset, personalOverrides } from '@/utils/panelAppearance'

// Theme and its settings (mode, colour, server type display, ...). Moved
// here unchanged from the old preferences card.
const { t } = useI18n()
const toast = inject('toast')
const themeApi = inject('theme')

const loading = ref(false)
const theme = ref(themeApi.getActiveTheme())
const themeSettings = ref({})
const personal = ref(false)

onMounted(async () => {
  loading.value = true
  themeSettings.value = await themeApi.getThemeSettings()
  personal.value = themeApi.hasPersonalTheme()
  loading.value = false
})

async function themeChanged() {
  themeSettings.value = await themeApi.getThemeSettings(theme.value)
}

async function save() {
  const settings = {}
  Object.keys(themeSettings.value).map(key => {
    settings[key] = themeSettings.value[key].current
  })

  // store only what differs from the panel defaults, so the rest keeps
  // following the admin's choices
  const defaults = await themeApi.getThemeSettings(theme.value, false)
  const overrides = personalOverrides(settings, defaults, themeApi.getPanelDefaults(theme.value))
  await themeApi.setTheme(theme.value, settings, true, overrides)
  personal.value = themeApi.hasPersonalTheme()
  toast.success(t('users.PreferencesUpdated'))
}

// back to the panel theme the admin set, dropping everything personal
async function reset() {
  await themeApi.resetToPanelTheme()
  theme.value = themeApi.getActiveTheme()
  themeSettings.value = await themeApi.getThemeSettings()
  personal.value = false
  toast.success(t('users.profile.ThemeReset'))
}

function updateThemeSetting(name, value) {
  themeSettings.value = applyPalettePreset(themeSettings.value, name, value)
}
</script>

<template>
  <section class="card self-section appearance">
    <header class="self-section-header">
      <h2 class="self-section-title" v-text="t('users.profile.Appearance')" />
      <p class="self-section-description" v-text="t('users.profile.AppearanceDescription')" />
    </header>
    <div v-if="loading" class="self-section-loading"><loader small /></div>
    <template v-else>
      <div class="self-form-grid">
        <dropdown v-if="$theme.getThemeOptions().length > 1" v-model="theme" :options="$theme.getThemeOptions()" :label="t('common.theme.Theme')" @change="themeChanged()" />
        <theme-setting v-for="(setting, name) in themeSettings" :key="name" :model-value="setting" @update:modelValue="updateThemeSetting(name, $event)" />
      </div>
      <footer class="self-section-actions">
        <btn v-if="personal" variant="text" @click="reset()"><icon name="restore" />{{ t('users.profile.ResetTheme') }}</btn>
        <btn color="primary" @click="save()"><icon name="save" />{{ t('users.SavePreferences') }}</btn>
      </footer>
    </template>
  </section>
</template>
