<script setup>
import { ref, computed, inject, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { updateLocale, locales } from '@/plugins/i18n'
import Dropdown from '@/components/ui/Dropdown.vue'
import Segmented from '@/components/ui/Segmented.vue'
import { browserTimeZone, formatDateTimeWith, timeZoneList } from '@/utils/preferences'

// Language, time zone, date and time format and the sidebar style. Every
// change is saved right away; the header says whether it reached the
// account or only this browser.
const { t, locale } = useI18n()
const preferences = inject('preferences')

const selectedLocale = ref(locale.value)
const saved = ref('')
let savedTimer = null

// the multiselect treats '' as "nothing selected", so the browser default gets its own value
const BROWSER = '@browser'
const now = new Date()
const browserTz = browserTimeZone()
const timeZones = [
  { value: BROWSER, label: t('users.profile.TimeZoneBrowser', { tz: browserTz }) },
  ...timeZoneList().map(tz => ({ value: tz, label: tz.replace(/_/g, ' ') }))
]

const dateFormats = computed(() => ['auto', 'iso', 'dmy', 'mdy'].map(value => ({
  value,
  label: (value === 'auto' ? t('users.profile.DateAuto') + ' · ' : '') +
    formatDateTimeWith(now, locale.value, { ...prefsForPreview(), dateFormat: value })
})))

const timeFormats = computed(() => [
  { value: 'auto', label: t('users.profile.TimeAuto') },
  { value: '24h', label: t('users.profile.Time24') },
  { value: '12h', label: t('users.profile.Time12') }
])

const sidebarModes = computed(() => [
  { value: 'contextual', label: t('users.profile.SidebarContextual') },
  { value: 'classic', label: t('users.profile.SidebarClassic') }
])

function prefsForPreview() {
  return { timezone: preferences.state.timezone, timeFormat: preferences.state.timeFormat }
}

async function save(name, value) {
  const where = await preferences.set(name, value)
  saved.value = where
  clearTimeout(savedTimer)
  savedTimer = setTimeout(() => { saved.value = '' }, 4000)
}

watch(selectedLocale, async value => {
  if (!value || value === locale.value) return
  await updateLocale(value)
  save('locale', value)
})
</script>

<template>
  <section class="card self-section preferences">
    <header class="self-section-header self-section-header-row">
      <div>
        <h2 class="self-section-title" v-text="t('users.Preferences')" />
        <p class="self-section-description" v-text="t('users.profile.PreferencesDescription')" />
      </div>
      <span v-if="saved" class="self-saved" role="status" v-text="saved === 'remote' ? t('users.profile.Saved') : t('users.profile.SavedDevice')" />
    </header>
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
      <dropdown
        :model-value="preferences.state.timezone || BROWSER"
        :options="timeZones"
        :label="t('users.profile.TimeZone')"
        searchable
        @update:modelValue="save('timezone', $event === BROWSER ? '' : $event)"
      />
      <dropdown
        :model-value="preferences.state.dateFormat"
        :options="dateFormats"
        :label="t('users.profile.DateFormat')"
        @update:modelValue="save('dateFormat', $event)"
      />
      <segmented
        :label="t('users.profile.TimeFormat')"
        :options="timeFormats"
        :model-value="preferences.state.timeFormat"
        @update:modelValue="save('timeFormat', $event)"
      />
    </div>
    <div class="self-subsection">
      <segmented
        :label="t('users.profile.SidebarStyle')"
        :hint="t(preferences.state.sidebarMode === 'classic' ? 'users.profile.SidebarClassicHint' : 'users.profile.SidebarContextualHint')"
        :options="sidebarModes"
        :model-value="preferences.state.sidebarMode"
        @update:modelValue="save('sidebarMode', $event)"
      />
    </div>
  </section>
</template>
