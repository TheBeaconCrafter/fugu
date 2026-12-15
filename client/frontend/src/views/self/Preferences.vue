<script setup>
import { ref, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { updateLocale, locales } from '@/plugins/i18n'
import Btn from '@/components/ui/Btn.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'
import ThemeSetting from '@/components/ui/ThemeSetting.vue'

const { t, locale } = useI18n()
const toast = inject('toast')
const themeApi = inject('theme')

const loading = ref(false)
const theme = ref(themeApi.getActiveTheme())
const themeSettings = ref({})
const selectedLocale = ref(locale.value)

onMounted(async () => {
  loading.value = true
  themeSettings.value = await themeApi.getThemeSettings()
  loading.value = false
})

async function themeChanged() {
  themeSettings.value = await themeApi.getThemeSettings(theme.value)
}

function savePreferences() {
  if (locale.value !== selectedLocale.value) {
    updateLocale(selectedLocale.value)
  }

  const settings = {}
  Object.keys(themeSettings.value).map(key => {
    settings[key] = themeSettings.value[key].current
  })

  themeApi.setTheme(theme.value, settings)
  toast.success(t('users.PreferencesUpdated'))
}

function updateThemeSetting(name, newSetting) {
  themeSettings.value[name] = newSetting
}
</script>

<template>
  <section class="card self-section preferences">
    <header class="self-section-header">
      <h2 class="self-section-title" v-text="t('users.Preferences')" />
      <p class="self-section-description" v-text="t('users.PreferencesDescription')" />
    </header>
    <div v-if="loading" class="self-section-loading"><loader small /></div>
    <template v-else>
      <div class="self-form-grid">
        <dropdown v-model="selectedLocale" class="locale-select" :options="locales" :label="t('common.Language')" :hint="`[${t('common.HelpTranslate')}](https://translate.pufferpanel.com)`">
          <template #singlelabel="{ value }">
            <div class="multiselect-single-label">
              <span :data-locale="value.value" /> {{ value.label }}
            </div>
          </template>

          <template #option="{ option }">
            <span :data-locale="option.value" /> {{ option.label }}
          </template>
        </dropdown>
        <dropdown v-model="theme" :options="$theme.getThemeOptions()" :label="t('common.theme.Theme')" @change="themeChanged()" />
        <theme-setting v-for="(setting, name) in themeSettings" :key="name" :model-value="setting" @update:modelValue="updateThemeSetting(name, $event)" />
      </div>
      <footer class="self-section-actions">
        <btn color="primary" @click="savePreferences()"><icon name="save" />{{ t('users.SavePreferences') }}</btn>
      </footer>
    </template>
  </section>
</template>
