// Reactive store for the user's personal preferences (see utils/preferences.js
// for the keys, defaults and storage rules). Values come from the upstream
// user settings store and fall back to localStorage for device level
// preferences. Inject with `inject('preferences')`.

import { reactive, readonly } from 'vue'
import { DEFAULTS, LOCAL_PREFIX, LOCAL_PREFS, PREF_KEYS, normalizePref, resolvePrefs, serializePref } from '@/utils/preferences'
import { setDateTimePrefs } from '@/utils/format'
import { updateLocale } from '@/plugins/i18n'

const state = reactive({ ...DEFAULTS })

let api = null
let userSettings = null
let i18nLocale = null

function storage() {
  try {
    return window.localStorage
  } catch {
    return null
  }
}

function apply() {
  setDateTimePrefs({ timezone: state.timezone, dateFormat: state.dateFormat, timeFormat: state.timeFormat })
  // a language picked on another device follows the account
  if (state.locale && i18nLocale && i18nLocale() !== state.locale) {
    updateLocale(state.locale).catch(() => {})
  }
}

function load() {
  const resolved = resolvePrefs(userSettings ? userSettings.getAll() : {}, storage())
  Object.assign(state, resolved)
  apply()
}

const preferencesApi = {
  state: readonly(state),
  get: name => state[name],
  // Saves one preference. Returns 'remote' when the backend stored it,
  // 'local' when only this browser has it (logged out or the request failed).
  async set(name, value) {
    if (!(name in PREF_KEYS)) throw new Error(`unknown preference '${name}'`)
    const normalized = normalizePref(name, value)
    const serialized = serializePref(name, normalized)
    state[name] = normalized
    apply()

    const local = storage()
    if (local && LOCAL_PREFS.indexOf(name) !== -1) {
      try {
        local.setItem(LOCAL_PREFIX + name, serialized)
      } catch {
        // storage full or disabled
      }
    }

    if (!api || !api.auth.isLoggedIn()) return 'local'
    try {
      await userSettings.set(PREF_KEYS[name], serialized)
      return 'remote'
    } catch {
      return 'local'
    }
  },
  reload: load
}

export default {
  install: (app) => {
    api = app.config.globalProperties.$api
    userSettings = app.config.globalProperties.$userSettings
    // updateLocale keeps <html lang> in sync with the active locale
    i18nLocale = () => document.documentElement.getAttribute('lang')
    app.config.globalProperties.$preferences = preferencesApi
    app.provide('preferences', preferencesApi)

    load()
    const events = app.config.globalProperties.$events
    events.on('userSettingsReloaded', load)
  }
}
